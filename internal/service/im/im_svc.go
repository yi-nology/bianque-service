// im_svc.go — IM 入站平面服务层（批次八十二）：SessionAPI 适配（SessionSvc 的
// 进程内桥——不走 HTTP，IM 轮次与控制台共享同一调度/审批/观测面）+ 管理面
// （通道状态/绑定列表/回环注入与回执）。批次八十五群聊平面：适配器增附件变体
// （先存后绑复用附件面），回环注入增群态（chat_type/chat_id/sender/附件名）。
package im

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync/atomic"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"
)

// sessionAPIAdapter SessionSvc → im.SessionAPI 适配（机器身份 Viewer{} 零值，
// alerts:webhook 同款；状态直查 repo 避免绕经详情视图）。atts 附件面（批次八十
// 五群附件入站；可 nil=降级为纯文本——附件下载失败整轮报错回投，不静默吞）。
type sessionAPIAdapter struct {
	sessions *session.SessionSvc
	db       *gorm.DB
	atts     *content.AttachmentSvc
	// reqSvc 需求自动建档（M1b 来源三通道；可 nil=关闭）。
	reqSvc *requirement.RequirementSvc
}

// OnSessionFromIM implements im.RequirementHook (M1b): idempotent requirement
// registration keyed on channel+message identity; best-effort by contract of
// the hook (Manager logs nothing here -- errors surface via EnsureFromSource's
// own logging path only on link failure; creation errors are returned and
// logged by the caller pattern).
func (a *sessionAPIAdapter) OnSessionFromIM(ctx context.Context, channel, msgID, teamID, sessionID string) {
	if a.reqSvc == nil {
		return
	}
	// 触发文本不可达（SessionAPI 面无正文透传）——标题用消息身份占位，需求详情经
	// 关联会话可见首问。creator 取会话行 creator（机器身份 im:<kind> 同源）。
	creator := ""
	if sess, err := repo.GetSession(ctx, a.db, sessionID); err == nil {
		creator = sess.Creator
	}
	if creator == "" {
		creator = model.CreatorIM + channel
	}
	_, _, _ = a.reqSvc.EnsureFromSource(ctx, requirement.EnsureInput{
		SourceType: model.ReqSourceIM,
		SourceRef:  fmt.Sprintf("im:%s:%s", channel, msgID),
		Title:      fmt.Sprintf("IM 会话 %s（%s/%s）", sessionID, channel, msgID),
		TeamID:     teamID,
		SessionID:  sessionID,
		Creator:    creator,
	})
}

func (a *sessionAPIAdapter) CreateSession(entry, input, host, expert, creator, teamSlug string) (string, error) {
	sess, err := a.sessions.Create(context.Background(), entry, input, host, "", expert, "", "", creator, identity.Viewer{})
	if err != nil {
		return "", err
	}
	a.stampTeam(sess.SessionID, teamSlug)
	return sess.SessionID, nil
}

// stampTeam 产出会话落团队（批次一百零四入口平面团队化）：best-effort——会话已建
// 成功，stamp 失败（团队行被删/瞬时 DB 错）不炸本轮诊断，错误留痕 stderr 语义。
func (a *sessionAPIAdapter) stampTeam(sessionID, teamSlug string) {
	if teamSlug == "" {
		return
	}
	if err := repo.SetSessionTeamID(context.Background(), a.db, sessionID, teamSlug); err != nil {
		fmt.Printf("[im] 会话 %s 落团队 %s 失败: %v\n", sessionID, teamSlug, err)
	}
}

func (a *sessionAPIAdapter) InjectInput(sessionID, text string) error {
	_, _, err := a.sessions.InjectInput(context.Background(), sessionID, text, false, identity.Viewer{})
	return err
}

func (a *sessionAPIAdapter) SessionState(sessionID string) (string, string, error) {
	sess, err := repo.GetSession(context.Background(), a.db, sessionID)
	if err != nil {
		return "", "", err
	}
	return sess.Status, sess.FinalReport, nil
}

// saveFiles 附件先存（未绑定态），返回 file_ids 供建会话/注入绑定。
func (a *sessionAPIAdapter) saveFiles(creator string, files []im.InboundFile) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if a.atts == nil {
		return nil, ekiterrors.New("附件面未装配，无法带入 IM 附件")
	}
	ids := make([]string, 0, len(files))
	for _, f := range files {
		rc, err := f.Open()
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "附件 %s 拉取失败", f.Name)
		}
		att, serr := a.atts.Save(context.Background(), f.Name, f.MimeType, creator, rc)
		_ = rc.Close()
		if serr != nil {
			return nil, ekiterrors.Wrapf(serr, "附件 %s 保存失败", f.Name)
		}
		ids = append(ids, att.FileID)
	}
	return ids, nil
}

func (a *sessionAPIAdapter) CreateSessionWithFiles(entry, input, host, expert, creator, teamSlug string, files []im.InboundFile) (string, error) {
	ids, err := a.saveFiles(creator, files)
	if err != nil {
		return "", err
	}
	sess, err := a.sessions.Create(context.Background(), entry, input, host, "", expert, "", "", creator, identity.Viewer{}, ids...)
	if err != nil {
		return "", err
	}
	a.stampTeam(sess.SessionID, teamSlug)
	return sess.SessionID, nil
}

func (a *sessionAPIAdapter) InjectInputWithFiles(sessionID, text string, files []im.InboundFile) error {
	// 附件归属取会话 creator（机器身份 im:<kind>）——控制台侧 IM 附件由 admin 查看
	//（机器会话本就 admin 可见），避免空 creator 行。
	creator := ""
	if sess, err := repo.GetSession(context.Background(), a.db, sessionID); err == nil {
		creator = sess.Creator
	}
	ids, err := a.saveFiles(creator, files)
	if err != nil {
		return err
	}
	_, _, err = a.sessions.InjectInput(context.Background(), sessionID, text, false, identity.Viewer{}, ids...)
	return err
}

// NewSessionAPI SessionSvc → im.SessionAPI 适配器构造（组合根装配 Manager 用；
// atts 附件面可 nil=IM 附件降级不可用）。
func NewSessionAPI(sessions *session.SessionSvc, db *gorm.DB, atts *content.AttachmentSvc, reqSvc *requirement.RequirementSvc) im.SessionAPI {
	a, _ := NewSessionAPIWithRequirements(sessions, db, atts, reqSvc)
	return a
}

// NewSessionAPIWithRequirements 构造适配器并同时返回需求钩子视图（M1b 组合根接线：
// Manager.SetRequirementHook 用第二返回值）。
func NewSessionAPIWithRequirements(sessions *session.SessionSvc, db *gorm.DB, atts *content.AttachmentSvc, reqSvc *requirement.RequirementSvc) (im.SessionAPI, im.RequirementHook) {
	a := &sessionAPIAdapter{sessions: sessions, db: db, atts: atts, reqSvc: reqSvc}
	return a, a
}

// ImSvc 管理面（handler 消费）：通道状态/绑定/回环 + 通道配置 CRUD（批次九十三
// DB 化，CRUD 在 im_channel_svc.go）。
type ImSvc struct {
	db      *gorm.DB
	manager *im.Manager
	loop    *im.LoopbackChannel
	creds   *credentials.Store // 通道凭证引用解密（批次九十三）
	bus     *eventbus.Bus      // 审计事件
	// teams 团队域（批次一百零四入口平面团队化；SetTeams 注入，可 nil=全退化为
	// global 语义——与 credential_svc 同款降级）。
	teams *identity.TeamSvc
	// resync 期望态对账闭包（组合根注入——DesiredSpecs+Manager.Resync 缝合在
	// run.go，闭包持 rootCtx；写路径每次调用，动态生效）。
	resync func() error
	// expertValidator 钉住专家引用校验缝（组合根注入 SessionSvc.ValidateExpertSlug
	// 单源；nil=未装配放行——存量部署零感知）。
	expertValidator func(string) error
}

// SetTeams 注入团队域（批次一百零四；组合根装配）。
func (s *ImSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// SetExpertValidator 注入专家引用校验缝（组合根装配）。
func (s *ImSvc) SetExpertValidator(fn func(string) error) { s.expertValidator = fn }

// NewImSvc 构造（manager/loop/creds 可为 nil=未装配，相应面回 503 语义错误）。
func NewImSvc(db *gorm.DB, manager *im.Manager, loop *im.LoopbackChannel, creds *credentials.Store, bus *eventbus.Bus) *ImSvc {
	return &ImSvc{db: db, manager: manager, loop: loop, creds: creds, bus: bus}
}

// SetResync 注入对账闭包（组合根装配：DesiredSpecs → Manager.Resync）。
func (s *ImSvc) SetResync(fn func() error) { s.resync = fn }

// ResyncNow 手动触发一次期望态对账（启动 seed 后首拉；写路径经 apply 自动触发）。
func (s *ImSvc) ResyncNow() error {
	if s.resync == nil {
		return nil
	}
	return s.resync()
}

// Bindings 绑定列表（批次一百零四接 Viewer 过滤：按可见通道 slug 集截取——
// bind_key 首段=通道 id；admin 全量，成员=global+本队+fixed 调试件）。
func (s *ImSvc) Bindings(ctx context.Context, limit int, v identity.Viewer) ([]model.ImBinding, error) {
	rows, err := repo.ListImBindings(ctx, s.db, limit)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	visible := map[string]bool{}
	if chans, err := s.Channels(ctx, v); err == nil {
		for _, ch := range chans {
			visible[ch.Slug] = true
		}
	}
	out := make([]model.ImBinding, 0, len(rows))
	for _, r := range rows {
		if ch, _, found := strings.Cut(r.BindKey, ":"); found && visible[ch] {
			out = append(out, r)
		}
	}
	return out, nil
}

// LoopbackInjectInput 回环注入入参（批次八十五群态：chat_type=group 时 subject 即
// 群 id，sender=成员 open_id；attachment_names 合成同名附件——内容为回环自证文本，
// 走真实附件管线验证先存后绑。Channel 选目标回环通道：空=缺省 loopback，
// loopback-m=member 路由档）。
type LoopbackInjectInput struct {
	Subject         string
	Text            string
	ChatType        string // p2p（缺省）| group
	Sender          string // group 时成员标识；空退 shared 路由
	AttachmentNames []string
	Channel         string
}

// LoopbackInject 回环注入（模拟 IM 用户发言；处理异步，回执经 Outbox 查询）。
func (s *ImSvc) LoopbackInject(in LoopbackInjectInput) error {
	lb := s.loop
	if in.Channel != "" {
		if s.manager == nil {
			return ekiterrors.NewBadRequestError("IM 平面未装配")
		}
		if lb = s.manager.LoopbackChannelByID(in.Channel); lb == nil {
			return ekiterrors.NewNotFoundError("回环通道不存在或非回环实现: " + in.Channel)
		}
	}
	if lb == nil {
		return ekiterrors.NewBadRequestError("回环通道未启用（im.loopback / BQ_IM_LOOPBACK=1）")
	}
	if in.Subject == "" || in.Text == "" {
		return ekiterrors.NewBadRequestError("subject/text 必填")
	}
	if len([]rune(in.Text)) > 4000 {
		return ekiterrors.NewBadRequestError("text 超长（≤4000 字）")
	}
	chatType := in.ChatType
	if chatType != "group" {
		chatType = "p2p"
	}
	msg := im.InboundMessage{
		Channel: lb.ID(), Kind: "loopback", Subject: in.Subject, ChatType: chatType,
		Text: in.Text, Sender: in.Sender, MsgID: fmt.Sprintf("lb-%d", nextLoopMsgID()),
	}
	if chatType == "p2p" {
		msg.Sender = in.Subject // 私聊发送者即锚点（存量语义）
	}
	for _, name := range in.AttachmentNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		msg.Files = append(msg.Files, im.InboundFile{
			Name: name,
			Open: func() (io.ReadCloser, error) {
				// 回环自证内容：确定性文本（e2e 断言可回读），走真实 Save/绑定/注入管线。
				return io.NopCloser(strings.NewReader(
					"loopback 附件内容（e2e 自证平面生成）：" + name + "\nBIANQUE-LOOPBACK-ATTACHMENT-CONTENT")), nil
			},
		})
	}
	lb.Inject(msg)
	return nil
}

// LoopbackOutbox 回环出站回执（subject 空=全部）。
func (s *ImSvc) LoopbackOutbox(subject string) ([]im.OutboundItem, error) {
	if s.loop == nil {
		return nil, ekiterrors.NewBadRequestError("回环通道未启用（im.loopback / BQ_IM_LOOPBACK=1）")
	}
	return s.loop.Outbox(subject), nil
}

// loopSeq 回环消息号（进程内去重键；atomic——惰性 channel 初始化有并发竞争，
// 双发会拿到重复号被平面 dedup 静默丢消息，审查 P1-2）。
var loopSeq atomic.Uint64

func nextLoopMsgID() uint64 { return loopSeq.Add(1) }
