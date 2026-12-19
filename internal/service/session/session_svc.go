// Package session 会话域服务。
//
// # 团队共享面逃生（2026-12-12，43 实弹根因；各导出数据方法首行）
//
// bq_session 带 creator 列 ⇒ 受批733 creator 行级谓词强制（gormx/tenant：
// creator = tenant.FromContext(ctx) 无条件进 Query/Update/Delete）。但会话是
// 团队共享资源（批94 读 / 共驾一期写）——谓词**无团队子句**，同队成员的 by-ID
// 读写被拦成 404「不存在」/ 静默 0 行（实弹：列表经 ListSummaries 的
// WithoutScope 豁免可见、详情却 404，共驾形同虚设；service 级测试因夹具不挂
// EnableCreatorScope 而假绿）。
//
// 处置：本包全部导出数据方法入口统一 `ctx = tenant.WithoutScope(ctx)` 逃生
// （与 ListSummaries/ListSessionSummariesPage 既有豁免同款单源纪律）。真判定
// 在包内守卫族（canView/canDrive/canManage：属主/admin/同队/分享四档）与
// handler 层守卫（sessGuard/driveGuard/manageGuard）；防枚举 404 由守卫失败
// 承担（批735 口径不变——只是判定层从「谓词拦」上移到「守卫判」）。
// 新增导出数据方法必须带该行（漏带=共享面 404 回归，方向是多拦不是少拦，
// 不构成安全洞）；配置 setter（Set*/With*）与纯校验（ValidateExpert*）不碰
// 会话行，不逃逸。
package session

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/oagentkit/textx/textutil"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// SessionSvc 会话管理：创建（dispatcher 认领拉起编排）、查询、取消、注入输入（多轮续跑）。
// 同域拆分件：输入面 session_input.go（注入/队列）、属性治理面 session_meta.go
// （挂团/档位/记忆/删除/分享）——本文件留生命周期主干与准入守卫。
type SessionSvc struct {
	db *gorm.DB
	// store 域仓储组合根（LoopForge 对齐渐进域化）：新读面/新代码只经域 Repo；
	// 未迁移面继续用包级函数（同一实现，零行为分叉）。nil 时按需由 db 组装。
	store     *repo.Store
	sched     *scheduler.Scheduler
	approvals *approval.ApprovalSvc // 取消待批审批单用
	// defaultMode 请求未带 policy_mode 时的缺省执行策略模式（conf approval.default_mode；空=confirm）
	defaultMode string
	// enforceHumanConfirm 审批分离钳制：人为创建的会话强制 confirm（approval.require_
	// separate_approver 开启时由 main 注入；机器身份会话不受钳制）。
	enforceHumanConfirm bool
	// modelProbe 选模档案存在性/可见性校验（批次二百五十二；组合根注入路由器快照
	// HasProfile+凭证可见性分支〔批次二百五十七 cred: 前缀〕，nil=校验放行——直构
	// 测试/未接路由器环境不炸）。
	modelProbe func(ctx context.Context, name string, v identity.Viewer) bool
	// credAudit 凭证 per-use 归因回调（凭证平面 P2；SetCredentialAudit 注入，可 nil）
	credAudit func(sessionID, caseID, host string)
	// isolation 会话数据隔离（spec 2026-09-21-identity-isolation-accesslog；conf auth.
	// isolation，缺省 true）：true=非属主不可见/不可操作（admin 与分享豁免）；false=旧全员全见。
	isolation bool
	// teams 团队域（批次九十四；SetTeams 注入，可 nil=未启用）。
	teams *identity.TeamSvc
	// quotaGate 提问扣额闸门（Create/InjectInput/Fork 入口；run.go 注入 UserSvc.CheckQuestionQuota
	// 闭包，可 nil=不限）。
	quotaGate func(identity.Viewer) error
	// anonForceFast 匿名会话强制快档（conf auth.anon_force_fast，缺省 false=不钳，
	// run.go 显式注入 cfg.AnonForceFastOn()）。
	anonForceFast bool
	// atts 会话附件面（批次八十三；SetAttachments 注入，可 nil=附件面未装配——
	// 直构服务保持旧行为，携带 file_ids 的请求 400 明示）。
	atts *content.AttachmentSvc
	// assetScope 用户可用面解析缝（批次六百二十六；SetAssetScopeProvider 注入，可 nil）：
	// 绑定专家时若被本人插件开关关闭则 400 指路（运行期闸门仍会兜底，这里只是把错误
	// 前移到操作时点、给出可执行的下一步）。解析失败 fail-open（不阻断绑定）。
	assetScope func(ctx context.Context, username string) (*agents.AssetScope, error)

	teamSessionQuota int // 团队每日挂团配额（批次一百二十；0=不限）
}

// WithDefaultMode 注入缺省执行策略模式（conf approval.default_mode；链式）。
func (s *SessionSvc) WithDefaultMode(m string) *SessionSvc { s.defaultMode = m; return s }

// SetEnforceHumanConfirm 注入审批分离的 policy_mode 钳制开关。
func (s *SessionSvc) SetEnforceHumanConfirm(v bool) { s.enforceHumanConfirm = v }

// 机器身份会话判定收敛至 model.IsMachineCreator（批次二十七：与 scheduler 侧双份
// 合一，前缀字面量单源 model.CreatorAlerts / CreatorAutomation）。

// NewSessionSvc 构造。
func NewSessionSvc(db *gorm.DB, sched *scheduler.Scheduler, approvals *approval.ApprovalSvc) *SessionSvc {
	return &SessionSvc{db: db, store: repo.NewStore(db), sched: sched, approvals: approvals}
}

// repos 取域仓储组合根（直构测试未装配 store 时按 db 临时组装，不缓存、不并发写）。
func (s *SessionSvc) repos() *repo.Store {
	if s.store != nil {
		return s.store
	}
	return repo.NewStore(s.db)
}

// SetCredentialAudit 注入凭证使用归因回调：会话创建后按 host 命中凭证实例时留痕（可 nil）。
func (s *SessionSvc) SetCredentialAudit(fn func(sessionID, caseID, host string)) { s.credAudit = fn }

// SetTeams 注入团队域（批次九十四，G2b；可 nil=团队面未启用——可见性退回既有归属语义）。
func (s *SessionSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// SetTeamSessionQuota 注入团队每日挂团会话配额（批次一百二十；0=不限。只闸人工挂团
// 路径 SetSessionTeam——机创 stamp 不经该函数不闸，防 IM/工单静默丢单）。
func (s *SessionSvc) SetTeamSessionQuota(n int) { s.teamSessionQuota = n }

// SetIsolation 注入会话隔离开关（conf auth.isolation；缺省 false=旧全见行为，run.go 显式注入）。
func (s *SessionSvc) SetIsolation(v bool) { s.isolation = v }

// SetQuotaGate 注入提问扣额闸门（可 nil=不限；机器路径 Viewer 零值由闸门自行豁免）。
func (s *SessionSvc) SetQuotaGate(fn func(identity.Viewer) error) { s.quotaGate = fn }

// SetAnonForceFast 注入匿名强制快档开关（conf auth.anon_force_fast，缺省 true）。
func (s *SessionSvc) SetAnonForceFast(v bool) { s.anonForceFast = v }

// SetAssetScopeProvider 注入用户可用面解析缝（批次六百二十六；可 nil=未装配）。
// 绑定专家时用于提前拒绝"本人已关闭"的专家；解析失败 fail-open（不阻断绑定）。
func (s *SessionSvc) SetAssetScopeProvider(fn func(ctx context.Context, username string) (*agents.AssetScope, error)) {
	s.assetScope = fn
}

// ValidateExpertScopeFor 显式绑定面的本人可用面校验（空/机器身份=跳过）。
//
// 与 ValidateExpertSlugFor 分离的原因（批 680）：后者把「团队派发闸」与「本人可用面
// 闸」捆在同一个 creator 参数上——配置保存面（自动化/事件源）为了按人类语义过团队闸
// 传 creator=""，结果可用面闸一起被跳过。两件事必须各有入参。
func (s *SessionSvc) ValidateExpertScopeFor(slug, username string) error {
	return s.validateAssetScope(slug, username)
}

// validateAssetScope 绑定专家的用户可用面校验（机器/匿名/未装配缝一律放行）。
func (s *SessionSvc) validateAssetScope(slug, creator string) error {
	if s.assetScope == nil || strings.TrimSpace(slug) == "" {
		return nil
	}
	u := strings.TrimSpace(creator)
	if u == "" || model.IsMachineCreator(u) {
		return nil
	}
	sc, err := s.assetScope(context.Background(), u)
	if err != nil || sc == nil {
		return nil // fail-open：偏好存储抖动不阻断绑定；运行期闸门仍会拦
	}
	if sc.Disabled(slug) {
		kind := "专家"
		if sc.ChainDisabled(slug) {
			kind = "工作流" // 链随包派生的禁用（批 680）
		}
		return ekiterrors.NewBadRequestError(fmt.Sprintf(
			"%s %q 不在你的可用面（个人插件开关已关闭），请先在「我的插件」中启用", kind, slug))
	}
	return nil
}

// assetScopeDisabled slug 是否在 username 的可用面被禁用（专家 ∪ 链；未装配/机器/
// 解析失败一律 false）。Fork 继承粘性目标时用（批 680）。
func (s *SessionSvc) assetScopeDisabled(username, slug string) bool {
	if s.assetScope == nil || strings.TrimSpace(slug) == "" {
		return false
	}
	u := strings.TrimSpace(username)
	if u == "" || model.IsMachineCreator(u) {
		return false
	}
	sc, err := s.assetScope(context.Background(), u)
	return err == nil && sc != nil && sc.Disabled(slug)
}

// SetAttachments 注入会话附件面（批次八十三；可 nil=未装配，直构测试保持旧行为）。
func (s *SessionSvc) SetAttachments(a *content.AttachmentSvc) { s.atts = a }

// toInputAtts 附件行 → 事件元数据（scheduler 线缆类型；payload attachments 数组）。
func toInputAtts(rows []model.Attachment) []scheduler.InputAttachment {
	if len(rows) == 0 {
		return nil
	}
	out := make([]scheduler.InputAttachment, 0, len(rows))
	for _, r := range rows {
		out = append(out, scheduler.InputAttachment{
			FileID: r.FileID, Filename: r.Filename, Size: r.Size,
			MimeType: r.MimeType, Kind: r.Kind,
		})
	}
	return out
}

// canView 归属可见判定（isolation 关或 admin 恒真）：属主本人真；其余查活跃分享
// （分享链接持有者与控制台同权读取，撤销即失效）；系统/存量（creator 空或机器身份）
// 仅 admin。写操作不走此判定（见 CanManage）——分享只豁免读，避免「知道 session_id
// 即可注入/删除」的写旁路。
func (s *SessionSvc) canView(ctx context.Context, sess *model.Session, v identity.Viewer) bool {
	if !s.isolation || v.Admin() {
		return true
	}
	if sess.Creator != "" && !model.IsMachineCreator(sess.Creator) && sess.Creator == v.Identity {
		return true
	}
	// 团队共享（批次九十四 G2b；团队共驾一期就地扩面）：team 非空的会话对同队成员
	// 开放读，驾驶面（CanDrive）同步放开——写里仍留属主/admin 的只有破坏面（删除/
	// 分享管理/挂摘团队，CanManage）。登录身份才谈成员关系，匿名锚点（anon:*）不命中。
	if sess.TeamID != "" && v.LoggedIn() && s.teams != nil && s.teams.IsMember(ctx, sess.TeamID, v.Identity) {
		return true
	}
	// 非属主兜底：活跃分享豁免（分享链接持有者与控制台同权读取，撤销即失效）；
	// 系统/存量会话无分享时对普通身份一律不可见。批次一百六十收紧：带 share_session
	// claim 的分享 token 主体（role=anonymous JWT）只豁免 claim 绑定的那个会话——
	// 此前任意分享 token 可读任意有活跃分享的会话（跨会话越权）。普通登录用户/匿名
	// 锚点维持原语义（会话有活跃分享即可见，分享即对控制台可见）。
	if v.ShareSession != "" && v.ShareSession != sess.SessionID {
		return false
	}
	ok, err := repo.HasActiveSessionShare(ctx, s.db, sess.SessionID)
	return err == nil && ok
}

// CanView 会话归属守卫（handler 各会话端点调用）：不可见返回 false（handler 落 403）。
func (s *SessionSvc) CanView(ctx context.Context, sessionID string, v identity.Viewer) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return false, err
	}
	return s.canView(ctx, sess, v), nil
}

// CanManage 会话管理守卫（删除/分享管理/挂摘团队等破坏面与归属面）：属主或 admin
// （isolation 关=旧全权语义）。与 canView 的差异：活跃分享只豁免读——「分享可见≠可写」，
// 与分享页只读形态（dc45c51）对齐，堵住「知道 session_id 即可注入/删除」的写旁路。
// 驾驶面（注入/暂停/目标/审批回答等共驾操作）走 CanDrive——同队成员放开（团队共驾
// 一期，就地翻案批次九十四 G2b「写不放开」；破坏面仍收在本守卫：共驾≠拆船）。
func (s *SessionSvc) CanManage(ctx context.Context, sessionID string, v identity.Viewer) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return false, err
	}
	if !s.isolation || v.Admin() {
		return true, nil
	}
	return sess.Creator != "" && !model.IsMachineCreator(sess.Creator) && sess.Creator == v.Identity, nil
}

// CanDrive 会话驾驶守卫（注入/暂停/续跑/目标/队列/改名/审批回答等共驾端点）：属主、
// admin 或**同队成员**（team 非空且 IsMember——镜像 canView 的团队分支；登录身份才谈
// 成员关系，匿名与分享读者不命中，分享仍只读）。isolation 关=旧全权语义。
// 破坏面（删除/分享管理/挂摘团队）不走此闸，仍限 CanManage 属主/admin。
func (s *SessionSvc) CanDrive(ctx context.Context, sessionID string, v identity.Viewer) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return false, err
	}
	if !s.isolation || v.Admin() {
		return true, nil
	}
	if sess.Creator != "" && !model.IsMachineCreator(sess.Creator) && sess.Creator == v.Identity {
		return true, nil
	}
	if sess.TeamID != "" && v.LoggedIn() && s.teams != nil && s.teams.IsMember(ctx, sess.TeamID, v.Identity) {
		return true, nil
	}
	return false, nil
}

// CanViewCase 案例报告可见守卫（/cases/:case_id/report）：按 case_id 定位会话后走
// canView——报告此前完全绕过会话隔离（IDOR），任何登录者/匿名者枚举 case_id 即可读
// 任意会话的终态报告。
func (s *SessionSvc) CanViewCase(ctx context.Context, caseID string, v identity.Viewer) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if ekiterrors.Is(err, gorm.ErrRecordNotFound) {
		return false, ekiterrors.NewNotFoundError(fmt.Sprintf("案例 %s 不存在", caseID))
	}
	if err != nil {
		return false, err
	}
	return s.canView(ctx, &sess, v), nil
}

// MaxInputLen 会话输入上限（进 bq_session_input 队列并作为 LLM prompt 前缀——不设防
// 会被超大请求体打爆存储与 token 成本）。
const MaxInputLen = 8000

// validEntry 入口白名单（IDL 契约：报障/巡检/查询/健康检查/诊断链）。
var validEntry = map[string]bool{"incident": true, "patrol": true, "query": true, "healthcheck": true, "chain": true}

// HostRe 主机名/IP 白名单：host 会作为 MCP 工具的目标参数下发，拒绝空白符/shell 元字符。
var HostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// ValidateSessionInput 创建/注入共用的入参校验。
func ValidateSessionInput(entry, input, host string) error {
	if input == "" {
		return ekiterrors.NewBadRequestError("input 必填")
	}
	if len(input) > MaxInputLen {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("input 超长（>%d 字节），请精简后重试", MaxInputLen))
	}
	if entry != "" && !validEntry[entry] {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("entry 非法: %q（incident|patrol|query|healthcheck|chain）", entry))
	}
	if host != "" && !HostRe.MatchString(host) {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("host 含非法字符（仅允许主机名/IP 字符集）: %q", textutil.TruncEllipsis(host, 40)))
	}
	return nil
}

// ValidateExpertSlug 显式绑定校验：slug 须在名册（registry 已注册）且未被四闸门停用；
// stub 不可绑定（与路由表「不路由 stub」同款红线——stub 无真实现，绑定即产出失败会话）。
// 装配不完整（sched 未注入/名册未加载）一律拒绝，宁错杀不绕过。
// 例外：自定义诊断链 slug（spec 2026-09-18-chain-v2-workflow §8）——可派发不可路由，
// 不在 Reg 名册；校验对象=引擎视图 Chains（启用即在视图，停用即摘除）。
func (s *SessionSvc) ValidateExpertSlug(slug string) error {
	if slug == "" {
		return nil
	}
	if s.sched == nil {
		return ekiterrors.NewBadRequestError("调度器未装配，不可绑定专家")
	}
	// 批720 B 面：校验下沉引擎（原直接读 sched.Deps().Reg/Plug/Chains=穿透
	// engine 内脏——名册/插拔/链视图归引擎所有）。plain error 文案逐字保留，
	// 这里翻译成 4xx（契约测试按文案断言）。
	if err := s.sched.ValidateExpertSlug(slug); err != nil {
		return ekiterrors.NewBadRequestError(err.Error())
	}
	return nil
}

// ValidateExpertSlugFor 人为绑定面的团队派发闸（批次二百四十一，评估拍板 P1 结构
// 缺口收口）：链档模板 team 非空时须 admin 或本队成员——补「管理面过滤、派发面
// 裸奔」（异队知道 slug 即可绑定团队链）。包声明链不落 bq_chain_template（按 slug
// 查 notfound）恒平台内容放行；机器 creator（IsMachineCreator 单源：告警/自动化/
// IM/webhook 运行时）豁免——入口资产自身已挂团队（104/106/112），运行面设闸会打
// 断存量编排；专家 slug（平台单源治理面）不设团队闸。
func (s *SessionSvc) ValidateExpertSlugFor(slug string, v identity.Viewer, creator string) error {
	if err := s.ValidateExpertSlug(slug); err != nil {
		return err
	}
	// 用户可用面（批次六百二十六）：本人关闭的专家不可绑定（与全局停用同语义，错误
	// 文案指路"我的插件"）。机器身份/匿名/未装配缝一律放行（存量行为不变）。
	if err := s.validateAssetScope(slug, creator); err != nil {
		return err
	}
	if slug == "" || v.Admin() || s.teams == nil || model.IsMachineCreator(creator) {
		return nil
	}
	// 批720 B 面：链视图成员判定下沉引擎（HasChainSlug），session 不再读 Deps 内脏。
	if !s.sched.HasChainSlug(slug) {
		return nil // 非链 slug 不设团队闸
	}
	tpl, err := repo.GetChainTemplateBySlug(context.Background(), s.db, slug)
	if err != nil || tpl == nil || tpl.TeamID == "" {
		return nil // 包声明链/全局链放行
	}
	if s.teams.IsMember(context.Background(), tpl.TeamID, v.Identity) {
		return nil
	}
	return ekiterrors.NewForbiddenError(fmt.Sprintf("工作流 %s 为团队 %s 专属，非本队成员不可绑定", slug, tpl.TeamID))
}

// Create 创建会话（HTTP 立即返回，进度走 SSE/轮询）。编排由 dispatcher 周期认领拉起——
// 不在此处直起 goroutine：那会与 dispatcher 的 created 认领构成双跑竞态（同一会话
// 并发产出两套环节/审批单）。expertSlug 非空=显式绑定执行专家（专家粘性会话，
// 首轮跳过选路直派；校验失败 400）。policyMode 执行策略模式（spec 2026-09-14）：
// confirm|auto|plan|full，空=conf 缺省档；运行中可切换（SetPolicyMode，批次二百五十；
// 与本处创建准入同一套分离钳制）。
// fileIDs 可变参（批次八十三，先传后绑）：会话行落库前完成归属/条数校验与绑定——
// 绑定失败即创建失败，不留半建会话；元数据随 user_input 事件下发（时间线芯片），
// 文本内容由 HandleTask 每轮消费注入。机器路径（告警/自动化/链）不传附件，存量零感知。
// k8sDefaultExpert K8s 集群目标会话的缺省绑定专家（k8sgpt 诊断面；os-basics K8s 域，原 k8s-pack 并入）。
const k8sDefaultExpert = "specialists/k8s-health"

// admitSessionPolicy 会话准入单源（Create/Fork 共用，2026-10-03 会话平面审计）：提问
// 配额扣减 + 审批分离钳制 + 策略模式归一校验。此前 Fork 原样复制源会话 PolicyMode 且
// 不扣配额——分享只读持有者可零配额分叉并继承 auto/full 模式，审批分离与匿名限额从
// fork 侧双回归；本函数把「人为会话进入系统的两道闸」收成单一入口，后续新增创建路径
// 必须经此（与 model.SessionTransitions 同纪律：不变式进代码不进注释）。
func (s *SessionSvc) admitSessionPolicy(v identity.Viewer, creator, policyMode string) (string, error) {
	// 提问扣额（匿名 5/天+IP 层、user 配额开时按名扣；admin/机器路径豁免）。
	if s.quotaGate != nil && v.Role != "" {
		if err := s.quotaGate(v); err != nil {
			return "", err
		}
	}
	policyMode = strings.TrimSpace(policyMode)
	if policyMode == "" {
		policyMode = s.defaultMode // conf approval.default_mode（直构服务未注入时仍空，下行归一 confirm）
	}
	// 审批分离钳制（实弹审计 Critical）：require_separate_approver 开启时，**人为创建**
	// 的会话一律收敛 confirm——否则提审人自选 auto/full，L≤3 的方案由 system_policy 代批
	// 直接执行，「自提自批」从决策面绕到策略面，分离开关形同虚设。机器身份
	//（automation:/alerts:）不受钳制：其代批语义由 DecideSystem 设计承担。
	if s.enforceHumanConfirm && !model.IsMachineCreator(creator) {
		policyMode = string(policy.ModeConfirm)
	}
	if policyMode == "" {
		policyMode = string(policy.ModeConfirm)
	}
	if !policy.ValidMode(policyMode) {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", policyMode))
	}
	return policyMode, nil
}

// MaxCustomInstruction 会话级自定义设定限长（rune）：设定整轮注入每个 LLM 环节的系统
// 提示，限长防上下文被单会话设定撑爆（assemble 侧另有同值防御截断，双层不互信）。
// LoopForge「AI 助手设置 · 自定义规则」上限 4000 对齐（个人偏好预填进会话设定，两限同值）。
const MaxCustomInstruction = 4000

// normalizeCustomInstruction 会话设定归一：TrimSpace、空串放行（=清除）、限长校验。
// Create 与 SetSessionInstruction 共用（同一口径两入口）。
func normalizeCustomInstruction(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > MaxCustomInstruction {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("会话设定过长（≤%d 字）", MaxCustomInstruction))
	}
	return s, nil
}

// Create 创建会话（参数面与准入纪律见上方 k8sDefaultExpert 段的说明）。
//
// tenant:iso 新建**自有行**（TeamID 缺省空；挂团走 SetSessionTeam 的成员闸）——
// 本函数不读他租户数据，故服务层不做跨租户判定；团队派发闸见 ValidateExpertSlugFor。
func (s *SessionSvc) Create(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, customInstruction, creator string, v identity.Viewer, fileIDs ...string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return s.create(ctx, entry, input, host, cluster, expertSlug, policyMode, customInstruction, "", "", creator, v, fileIDs...)
}

// CreateWithThinking 建会话并显式指定思考档/项目归属（0.22/0.23，工作台 composer 对齐）：
// 显式值 > 个人偏好 > 平台缺省；匿名在 anon_force_fast 下仍强制 off；projectID 非空
// 须当前用户可见（不可见=400，不泄露存在性口径与需求域 404 策略一致处取 400）。
//
// tenant:iso 与 Create 同源：新建**自有行**，不读他租户数据（团队派发闸同 Create）。
func (s *SessionSvc) CreateWithThinking(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, customInstruction, thinking, projectID, creator string, v identity.Viewer, fileIDs ...string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return s.create(ctx, entry, input, host, cluster, expertSlug, policyMode, customInstruction, thinking, projectID, creator, v, fileIDs...)
}

// create 建会话主体（Create/CreateWithThinking 共用）。
//
// tenant:iso 新建自有行；不读他租户数据——团队派发闸 ValidateExpertSlugFor 与
// 偏好读取均按 creator 本人收敛，隔离判定点与 Create 同源。
func (s *SessionSvc) create(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, customInstruction, thinking, projectID, creator string, v identity.Viewer, fileIDs ...string) (*model.Session, error) {
	if err := ValidateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	// 助手个人偏好（0.20）：仅对**登录人类**创建者生效；显式请求压过偏好。
	// 读失败按零值回落（偏好是可选缺省面，不阻断建会话）。
	var pref *model.UserPref
	if creator != "" && !v.Anonymous() && !model.IsMachineCreator(creator) {
		pref, _ = repo.GetUserPref(ctx, s.db, creator)
	}
	if pref != nil {
		if strings.TrimSpace(customInstruction) == "" {
			customInstruction = pref.CustomRules
		}
		if strings.TrimSpace(policyMode) == "" {
			policyMode = pref.PolicyMode
		}
		if strings.TrimSpace(thinking) == "" {
			thinking = pref.Thinking
		}
	}
	// 思考档显式值（0.22）：auto|on|off；空=偏好/平台缺省。非法值在创建前拒绝。
	thinking = strings.ToLower(strings.TrimSpace(thinking))
	switch thinking {
	case "", "auto", "on", "off":
	default:
		return nil, ekiterrors.NewBadRequestError("thinking 非法（auto|on|off）")
	}
	customInstruction, err := normalizeCustomInstruction(customInstruction)
	if err != nil {
		return nil, err
	}
	policyMode, err = s.admitSessionPolicy(v, creator, policyMode)
	if err != nil {
		return nil, err
	}
	expertSlug = strings.TrimSpace(expertSlug)
	// K8s 集群目标缺省绑定 K8s 健康分析专家（2026-09-21 用户实测：集群会话的
	// 「捞 pod 日志」诉求被派到本地日志域，在服务本机空转）。集群会话的日志/事件/
	// 资源诉求全部应走 k8sgpt 面；显式指定专家时不覆盖；专家未注册（包未加载）则
	// 回落自动路由。
	if cluster != "" && expertSlug == "" && s.ValidateExpertSlug(k8sDefaultExpert) == nil {
		expertSlug = k8sDefaultExpert
	}
	// 团队派发闸（批次二百四十一）：人为绑定面校验团队链归属；机器 creator
	// （告警/自动化运行时）豁免防打断存量编排——资源自身已挂团队（104/106/112）。
	if err := s.ValidateExpertSlugFor(expertSlug, v, creator); err != nil {
		return nil, err
	}
	noExplicitTarget := host == "" && cluster == ""
	if noExplicitTarget {
		host = "localhost" // 目标机规则：未指定默认本机（§5.4）；K8s 集群目标保留空 host（二态互斥）
	}
	cluster = strings.TrimSpace(cluster)
	if entry == "" {
		entry = "incident"
	}
	// 目标待确认（意图驱动创建，scheduler/target.go）：人工路径未显式给目标时置位——
	// 编排首轮按文本目标信号（本机词面/IP/集群凭证名）消解，仍无信号则主动反问
	// 「本机/远程主机/K8s 集群」。机器身份（告警/自动化/链）与 healthcheck/chain 入口
	// 不置位：机器编排行为不变；host 缺省 localhost 照旧，下游对空值零感知。
	targetPending := noExplicitTarget && !model.IsMachineCreator(creator) &&
		(entry == "incident" || entry == "patrol" || entry == "query")
	// 思考档：匿名强制快档（anon_force_fast）对显式值与偏好都不豁免；其余保留
	// 显式 > 偏好 > 平台缺省（空=auto）的裁决链。
	if s.anonForceFast && v.Anonymous() {
		thinking = "off"
	}
	// 项目归属（0.23）：非空须当前用户可见；不可见按「项目不存在」拒绝，不泄露存在性。
	projectID = strings.TrimSpace(projectID)
	if err := s.validateProjectUse(ctx, projectID, creator, v); err != nil {
		return nil, err
	}
	now := time.Now()
	sess := &model.Session{
		// 8 字符随机段（31^8≈8.5e11）：随机段是全库唯一键，6 字符段（31^6≈8.9e8）
		// 在常年运行下碰撞即创建失败；CaseID 先行升 8 的同一碰撞数学用到会话主键上。
		SessionID: fmt.Sprintf("sess-%s-%s", now.Format("0102"), common.RandChars(8)),
		// 8 字符随机段（31^8≈2.8e12）：CaseID 是报告查询/防重提判据/知识飞轮文件名的
		// 关联键且无唯一索引，4 字符段（92 万/日）在常年运行下碰撞即跨会话串案。
		CaseID:        fmt.Sprintf("%s-%s", now.Format("0102"), common.RandChars(8)),
		Entry:         entry,
		Host:          host,
		Status:        model.SessionCreated,
		Title:         textutil.TruncEllipsis(input, 80),
		PinnedExpert:  expertSlug,
		Cluster:       cluster,
		TargetPending: targetPending,
		PolicyMode:    policyMode,
		Creator:       creator,                           // 提审分离链路起点（空=鉴权关闭期无身份，分离不生效）
		Priority:      model.SessionPriorityFor(creator), // 派发优先级（批次一百九十三 R12）
		// 匿名会话强制快档（spec 决策 6，auth.anon_force_fast 可关）：控 token 消耗的
		// 第二杠杆——匿名不允许烧深度档长链。
		Thinking: thinking,
		// 会话级自定义设定（批次二百三十五「灵魂设定」）：空串=未设置，assemble 零注入。
		CustomInstruction: customInstruction,
		// 项目空间归属（0.23）：空=未归属；可见性已在建行前校验。
		ProjectID: projectID,
	}
	// 会话附件绑定（批次八十三）：会话行落库前完成——失败即创建失败，不留半建会话。
	var atts []scheduler.InputAttachment
	if len(fileIDs) > 0 {
		if s.atts == nil {
			return nil, ekiterrors.NewBadRequestError("附件面未装配")
		}
		rows, err := s.atts.Bind(ctx, fileIDs, sess.SessionID, creator, v.Admin())
		if err != nil {
			return nil, err
		}
		atts = toInputAtts(rows)
	}
	if err := repo.CreateSession(ctx, s.db, sess); err != nil {
		return nil, err
	}
	// 输入单源（worker 拉起语义）：首条输入走 bq_session_input 准入——dispatcher 认领
	// 条件含 EXISTS admitted，状态 created 即有工可领；pending_input 列已退役。
	if err := repo.AdmitSessionInput(ctx, s.db, &model.SessionInput{SessionID: sess.SessionID, Content: input}); err != nil {
		return nil, err
	}
	s.sched.PublishUserInput(sess.SessionID, sess.CaseID, input, inputAuthorOfCreator(creator), false, false, atts) // 用户侧留痕（时间线 + 下一轮历史）
	if s.credAudit != nil {
		s.credAudit(sess.SessionID, sess.CaseID, host) // 凭证 per-use 归因（凭证平面 P2）
	}
	return sess, nil
}

// validateProjectUse 会话创建面的项目归属校验（0.23）：admin/创建者直通；团队共享
// 项目须 creator 在团队（成员行 ∪ 自建队）。不可见一律按「项目不存在」拒绝。
func (s *SessionSvc) validateProjectUse(ctx context.Context, projectID, creator string, v identity.Viewer) error {
	if projectID == "" {
		return nil
	}
	row, err := repo.GetProject(ctx, s.db, projectID)
	if err != nil {
		return err
	}
	if row == nil {
		return ekiterrors.NewBadRequestError("项目不存在或无权使用")
	}
	if v.Admin() || row.Creator == creator {
		return nil
	}
	if row.TeamID == "" || creator == "" {
		return ekiterrors.NewBadRequestError("项目不存在或无权使用")
	}
	slugs, err := repo.TeamSlugsUnion(ctx, s.db, creator)
	if err != nil {
		return err
	}
	for _, slug := range slugs {
		if slug == row.TeamID {
			return nil
		}
	}
	return ekiterrors.NewBadRequestError("项目不存在或无权使用")
}

// Cancel 取消会话：created/waiting_approval 直接落 cancelled 终态；running/waiting_approval
// 同时向本副本编排协程发协作信号（编排 ctx 以 ErrUserCancelled 原因中止，进行中的
// LLM/MCP 调用随即收敛）。信号先于落库：先改库再信号会留下"状态已 cancelled 但流程
// 仍在执行"的窗口（ waiting_approval 恰逢审批刚被批准时尤其危险——执行段会照常跑完）。
// cancelRaceOutcome 条件更新落空后的竞态裁决（A22 收口单源，2026-11-13）：Cancel 的
// 协作信号先于落库（既定设计）⇒ 信号可能让编排抢先迁 cancelled，随后 from→cancelled
// 条件更新落空。此时**已 cancelled = 取消目标已达成**，按成功返回（否则「取消成功却报
// 状态已变化」误导用户重试——A22 e2e 抖动实弹：审批单已取消、会话已 cancelled，响应
// 却是 ErrStaleState，断言恒红）；真变成其它状态才报 stale 让调用方重试。
// 三处分支（created/waiting_approval/running）共用本裁决——判定单源，不复制。
func cancelRaceOutcome(ctx context.Context, db *gorm.DB, sessionID, staleMsg string) (*model.Session, bool, error) {
	if cur, err := repo.GetSession(ctx, db, sessionID); err == nil && cur.Status == model.SessionCancelled {
		return cur, false, nil
	}
	return nil, false, common.ErrStaleState(staleMsg)
}

func (s *SessionSvc) Cancel(ctx context.Context, sessionID, operator string) (*model.Session, bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, false, err
	}
	// 协作信号先行（非运行态时 Cancel 返回 false，无副作用）。
	signalled := s.sched.Cancel(sessionID)
	switch sess.Status {
	case model.SessionCreated:
		ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionCreated, model.SessionCancelled)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return cancelRaceOutcome(ctx, s.db, sessionID, "会话状态已变化，请刷新后重试")
		}
		// 排队输入随取消作废：真队列逐条结算（P1-1），不残留 admitted 幽灵行
		//（取消后队列列表/气泡可溯源）。
		_, _ = repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
		// 随取消作废的排队附件同步消费掉（批次八十三）：作废文本不进下一轮编排，
		// 其附件也不得在后续轮被静默注入。
		if s.atts != nil {
			_ = s.atts.MarkAllConsumed(ctx, sessionID)
		}
		// 补发取消终局：created 态无编排协程，HandleTask 尾段不会发终态事件——
		// 不补则时间线对取消无痕，排队气泡的 dropped 判定永不成立。
		s.sched.PublishSessionCancelled(sessionID, sess.CaseID, "用户取消会话（尚未开始编排）")
	case model.SessionWaitingApproval:
		// 审批单置 cancelled（pending→cancelled 条件更新，超时/决策竞态安全；单已被批准
		// 时 CancelPending 零行，走下方会话条件迁移的冲突路径）。
		a, aerr := s.repos().Approvals.LatestForSession(ctx, sessionID)
		if aerr != nil {
			return nil, false, aerr
		}
		if a.Status == model.ApprovalPending {
			if _, err := s.approvals.CancelPending(ctx, a.ApprovalID, operator, "用户取消会话"); err != nil {
				return nil, false, err
			}
		} else if !signalled {
			// 审批已非 pending 且本副本无编排信号：恰逢「已批准、编排尚未迁移 running」
			// 窗口（cluster 下信号未命中）或编排进程已死。此时照样迁移 cancelled 会让
			// 已批准的方案（可能含高危变更）在被「取消」的会话里照常执行完——拒绝，
			// 存活副本路径按 running 语义重试，死编排路径由恢复循环收敛。
			return nil, false, common.ErrInFlight("审批已决策且会话不在本副本编排，无法取消；请刷新后重试")
		}
		if ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionWaitingApproval, model.SessionCancelled); err != nil {
			return nil, false, err
		} else if !ok {
			// 恰逢批准转 running 由 helper 报 stale；已 cancelled（信号抢先）按成功返回。
			return cancelRaceOutcome(ctx, s.db, sessionID, "会话状态已变化（审批刚被决策），请重试取消")
		}
		_, _ = repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	case model.SessionRunning, model.SessionPaused:
		// paused（#28）：与 running 同语义——信号取消 ctx 后波次让行即刻退出；
		// 条件迁移从**读到的当前态**出发（running/paused 都由执行副本收尾认）。
		if !signalled {
			// P2-1 跨副本取消：编排在他副本（或恢复重入副本）——发布取消控制事件，各
			// 副本 WatchCancelRequests 轮询命中执行副本句柄即协作中止；202 受理语义
			// 异步生效（终态由执行副本收尾迁移），最坏由恢复循环兜底收敛。不在此迁移
			// 状态：执行副本收尾段的条件迁移（running→cancelled）是唯一写方，双写会
			// 打赢收尾段「他路收敛不谎报」的竞态裁决。
			s.sched.PublishSessionCancelRequested(sessionID, sess.CaseID, operator)
			got, gerr := repo.GetSession(ctx, s.db, sessionID)
			if gerr != nil {
				return nil, false, gerr
			}
			return got, true, nil
		}
		ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, sess.Status, model.SessionCancelled)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return cancelRaceOutcome(ctx, s.db, sessionID, "会话状态已变化，请刷新后重试")
		}
		_, _ = repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	default:
		return nil, false, common.ErrNoPending(fmt.Sprintf("会话已终态（status=%s），无可取消对象", sess.Status))
	}
	got, err := repo.GetSession(ctx, s.db, sessionID)
	return got, false, err
}

// sessionListLimitDefault / sessionListLimitMax 会话列表分页钳制（批B1）：limit 缺省
// 50、上限 200；出界回落缺省——口径对齐仓内既有惯例（identity.UserSvc.ListInvites
// 的 limit<=0||>200 回落 50），不回 400（超限属「要多了」不是「参数坏了」，与
// 游标畸形的 REQ_INVALID 分档）。
const (
	sessionListLimitDefault = 50
	sessionListLimitMax     = 200
)

// listScopeOf 列表归属范围（批次九十四）：隔离开启且非 admin ⇒ 限定本人+本队共享
// （owner 非空）；admin/关=全量（owner 空串，系统/存量无主会话不出现——同旧行为）。
func (s *SessionSvc) listScopeOf(ctx context.Context, v identity.Viewer) (owner string, teamSlugs []string) {
	if !s.isolation || v.Admin() {
		return "", nil
	}
	if s.teams != nil && v.LoggedIn() {
		return v.Identity, s.teams.SlugsOf(ctx, v.Identity)
	}
	return v.Identity, nil
}

// listViewerKeyOf 未读折算视角键（批六四八）：登录身份按身份键折算未读；匿名/鉴权关
// 传 "local"（单机模式也有未读，落库键与 MarkRead 同一常量）；admin 不看自己的读位
// 会漏本人未读 ⇒ admin 同样带键（子查询按 identity 走，不影响 owner 范围过滤）。
func listViewerKeyOf(v identity.Viewer) string {
	if v.Identity == "" {
		return readViewerLocal
	}
	return v.Identity
}

// ListSummaries 会话列表摘要（API 列表页；此前 handler 直连 repo）。隔离开时按
// viewer 过滤：admin/关=全量，否则本人会话 + 所属团队共享会话（批次九十四；系统/
// 存量无主会话不出现）。
//
// 批B1 起 GET /sessions 走 ListSummariesPage（keyset 分页）；本函数保留给非分页
// 消费方（MCP 工具等），行为不变。
func (s *SessionSvc) ListSummaries(ctx context.Context, limit int, v identity.Viewer) ([]repo.SessionSummary, error) {
	owner, teamSlugs := s.listScopeOf(ctx, v)
	// 批733 豁免：团队共享 OR 面等值谓词表达不了（creator=x OR team_id IN ...），
	// tenant 谓词会剔除团队行 ⇒ WithoutScope + 手挂 owner/team 过滤保留（owner/
	// teamSlugs 参数即隔离事实源）。
	return repo.ListSessionSummaries(tenant.WithoutScope(ctx), s.db, limit, owner, listViewerKeyOf(v), teamSlugs)
}

// ListSummariesPage 会话列表 keyset 分页（批B1，GET /api/v1/sessions 数据面）：
// cursor 空=首页；非空须为合法 base64url(rfc3339nano|id) 游标——畸形回 REQ_INVALID
// (400)（CodedError，handler failCoded 直通），不静默按首页处理。
// teamFilter 非空=团队切片（批次二百四十前端面；批B2 起随 SessionListOpts.TeamFilter
// 下沉 SQL，与隔离条件同层生效——分页在过滤后集合上翻页，页恒满 limit）。
// projectFilter 非空=项目切片（0.23："none"=未归属；其余=project_id）。
// 返回 items（≤limit 条）与 next_cursor（hasMore=false ⇒ 空串=已尽）。
func (s *SessionSvc) ListSummariesPage(ctx context.Context, cursor string, limit int, teamFilter, projectFilter string, v identity.Viewer) ([]repo.SessionSummary, string, error) {
	limit = pagination.Policy{DefaultPageSize: sessionListLimitDefault, MaxPageSize: sessionListLimitMax, OverMax: pagination.OverMaxFallback}.NormalizeLimit(limit)
	var cur *repo.SessionCursor
	if cursor != "" {
		c, err := repo.DecodeSessionCursor(cursor)
		if err != nil {
			return nil, "", errcode.New(errcode.ReqInvalid, consts.StatusBadRequest, "游标非法："+err.Error())
		}
		cur = &c
	}
	owner, teamSlugs := s.listScopeOf(ctx, v)
	// 批733 豁免（同 ListSummaries）：团队共享 OR 面 ⇒ WithoutScope + 手挂过滤。
	// 批B2：owner/teamSlugs 隔离与 teamFilter 切片同层进 SQL（repo SessionListOpts）。
	items, hasMore, err := repo.ListSessionSummariesPage(tenant.WithoutScope(ctx), s.db, repo.SessionListOpts{
		Cursor: cur, Limit: limit, Owner: owner, Viewer: listViewerKeyOf(v),
		TeamSlugs: teamSlugs, TeamFilter: teamFilter, ProjectFilter: projectFilter,
	})
	if err != nil {
		return nil, "", err
	}
	if !hasMore || len(items) == 0 {
		return items, "", nil
	}
	last := items[len(items)-1]
	return items, repo.EncodeSessionCursor(repo.SessionCursor{UpdatedAt: last.UpdatedAt, ID: last.ID}), nil
}

// readViewerLocal 鉴权关/匿名场景的未读视角键（与 MarkRead 落库键同常量）：单机
// 无身份模式也有未读语义；多用户模式下该键只被匿名请求共享（登录面各自持键）。
const readViewerLocal = "local"

// MarkRead 打开会话即落已读游标（批六四八）：读权限守卫（不可读的会话标记无意义，
// fetchDetail 也会先败）；幂等 upsert，重复打开无害。
func (s *SessionSvc) MarkRead(ctx context.Context, sessionID string, v identity.Viewer) error {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return err
	}
	if ok := s.canView(ctx, sess, v); !ok {
		// 防枚举 404（批735 口径）：不可见与不存在对外同形（入口逃生后判定在此，
		// 合成 notfound 与 repo.getOr404 同文案同 BizCode）。
		return repo.NotFoundf("会话 %s 不存在", sessionID)
	}
	key := v.Identity
	if key == "" {
		key = readViewerLocal
	}
	return repo.MarkSessionRead(ctx, s.db, key, sessionID)
}

// Fork 分叉会话（批次九十八，G7）：从既有会话复制出一条独立新会话——继承 entry/目标/
// 粘性专家/团队作用域/对话模式，parent 链接留痕，产出归属操作者。链断点锚点一并接管
// （bq_chain_resume 复制到新会话名下）：fork 后以「同链 + 同输入」注入续跑即命中锚点
// 不重跑只读节点，换输入由 loadChainResume 既有语义自动重置。承接上下文语义：原
// FinalReport 作为新会话的首条队列输入（用户可注入追问）；input 显式给定则覆写。
// 权限：源会话读权限即可分叉（CanView），写不改源。
// ⚠️ **分享 token 不配 fork**（批次一百六十一；守卫在 handler 侧 blockedShareReader）：
// 分享语义只读，而分叉是写面（新会话烧额度）⇒ handler 在调本函数**之前**就拒分享读者。
// 早期注释写的是「分享只读会话同样可 fork」，与 handler 口径相反，已按 handler 为准
// 更正（批次五百五十六 A 上线前端分叉入口时复核发现）。
//
// 准入（2026-10-03 审计修复）：Fork 走 admitSessionPolicy 单源——配额照扣、审批分离
// 钳制对继承的 PolicyMode 照常生效（此前原样复制源模式可绕开分离开关）。
func (s *SessionSvc) Fork(ctx context.Context, sessionID, input string, v identity.Viewer) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	src, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if ok := s.canView(ctx, src, v); !ok {
		// 防枚举 404（批735 口径，同 MarkRead）。
		return nil, repo.NotFoundf("会话 %s 不存在", sessionID)
	}
	carry := input
	if strings.TrimSpace(carry) == "" {
		// 承接上下文：收敛会话承接原结论；在途/未跑会话回落其队列输入（输入单源）。
		carry = src.FinalReport
		if strings.TrimSpace(carry) == "" {
			if rows, rerr := repo.ListAdmittedInputs(ctx, s.db, src.SessionID); rerr == nil && len(rows) > 0 {
				parts := make([]string, 0, len(rows))
				for _, r := range rows {
					parts = append(parts, r.Content)
				}
				carry = strings.Join(parts, "\n")
			}
		}
	}
	policyMode, err := s.admitSessionPolicy(v, v.Identity, src.PolicyMode)
	if err != nil {
		return nil, err
	}
	// 粘性目标继承 × 分叉者可用面（批 680）：源会话的 pin 可能建在别人/机器身份下，
	// 对 fork 者已禁用——继承它会让新会话首轮必撞专家闸。清空=回落自动路由（可见降级），
	// 不拒绝整个分叉。
	pinned := src.PinnedExpert
	if s.assetScopeDisabled(v.Identity, pinned) {
		pinned = ""
	}
	forked := &model.Session{
		Priority:        model.SessionPriorityFor(v.Identity), // fork 发起者身份计优先级（R12）
		SessionID:       fmt.Sprintf("sess-%s-f%s", time.Now().Format("0102"), common.RandChars(8)),
		CaseID:          fmt.Sprintf("case-%s-%s", time.Now().Format("0102"), common.RandChars(8)),
		Entry:           src.Entry,
		Host:            src.Host,
		Cluster:         src.Cluster,
		PinnedExpert:    pinned,
		PolicyMode:      policyMode,
		ConvMode:        src.ConvMode,
		TeamID:          src.TeamID,
		Creator:         v.Identity,
		ParentSessionID: src.SessionID,
		Status:          model.SessionCreated,
		Title:           textutil.TruncEllipsis("Fork · "+src.Title, 128),
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
	if err := repo.CreateSession(ctx, s.db, forked); err != nil {
		return nil, err
	}
	// 输入单源：承接文本走队列准入（空 carry=fork 一个纯骨架会话，由用户注入开轮）。
	if strings.TrimSpace(carry) != "" {
		if err := repo.AdmitSessionInput(ctx, s.db, &model.SessionInput{SessionID: forked.SessionID, Content: carry}); err != nil {
			return nil, err
		}
	}
	if err := repo.CopyChainResume(ctx, s.db, src.SessionID, forked.SessionID); err != nil {
		return nil, err
	}
	common.PublishEvent(s.db, nil, forked.SessionID, forked.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": forked.Entry, "host": forked.Host, "cluster": forked.Cluster,
			"case_id": forked.CaseID, "forked_from": src.SessionID}, nil)
	return forked, nil
}

// SnapshotBundle 会话首屏快照：一次装配前端渲染首屏所需的全部事实。
type SnapshotBundle struct {
	Session     model.Session
	Steps       []model.CaseStep
	Approvals   []model.Approval
	LastEventID uint64
}

// Snapshot 首屏事实一次给齐（session / steps / approvals / 事件游标）。
// 与 Get 的区别：Get 只给 session+steps，审批要前端另发请求——而且过去只能靠事件
// 回放里抓 approval_requested 再逐条补详情（长会话的审批事件可能已被保留窗口裁掉）。
// 快照把审批与游标一并给出：首屏请求数 3~4 → 1，且**零事件回放时审批卡仍可见**
// （设计稿 §10-P2 硬验收项）。
//
// 装配复用 Get，不复制 session/steps 的取数逻辑；会话不存在时返回与 Get 同款错误
// （前端 404 分支不变）。
func (s *SessionSvc) Snapshot(ctx context.Context, sessionID string) (*SnapshotBundle, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, steps, err := s.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	approvals, err := s.repos().Approvals.ListBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	lastID, err := repo.MaxSessionEventID(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	return &SnapshotBundle{Session: *sess, Steps: steps, Approvals: approvals, LastEventID: lastID}, nil
}

// Get 会话详情 + 环节列表。
func (s *SessionSvc) Get(ctx context.Context, sessionID string) (*model.Session, []model.CaseStep, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	steps, err := repo.ListStepsBySession(ctx, s.db, sessionID)
	if err != nil {
		return nil, nil, err
	}
	return sess, steps, nil
}
