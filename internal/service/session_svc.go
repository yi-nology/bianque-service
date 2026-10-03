package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	mw "git.enjoye.top/enjoydream/ekit/middleware/contrib"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"github.com/golang-jwt/jwt/v4"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/agentkit/textutil"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/policy"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// SessionSvc 会话管理：创建（dispatcher 认领拉起编排）、查询、取消、注入输入（多轮续跑）。
type SessionSvc struct {
	db        *gorm.DB
	sched     *scheduler.Scheduler
	approvals *ApprovalSvc // 取消待批审批单用
	// defaultMode 请求未带 policy_mode 时的缺省执行策略模式（conf approval.default_mode；空=confirm）
	defaultMode string
	// enforceHumanConfirm 审批分离钳制：人为创建的会话强制 confirm（approval.require_
	// separate_approver 开启时由 main 注入；机器身份会话不受钳制）。
	enforceHumanConfirm bool
	// credAudit 凭证 per-use 归因回调（凭证平面 P2；SetCredentialAudit 注入，可 nil）
	credAudit func(sessionID, caseID, host string)
	// isolation 会话数据隔离（spec 2026-09-21-identity-isolation-accesslog；conf auth.
	// isolation，缺省 true）：true=非属主不可见/不可操作（admin 与分享豁免）；false=旧全员全见。
	isolation bool
	// teams 团队域（批次九十四；SetTeams 注入，可 nil=未启用）。
	teams *TeamSvc
	// quotaGate 提问扣额闸门（Create/InjectInput/Fork 入口；run.go 注入 UserSvc.CheckQuestionQuota
	// 闭包，可 nil=不限）。
	quotaGate func(Viewer) error
	// anonForceFast 匿名会话强制快档（conf auth.anon_force_fast，缺省 false=不钳，
	// run.go 显式注入 cfg.AnonForceFastOn()）。
	anonForceFast bool
	// atts 会话附件面（批次八十三；SetAttachments 注入，可 nil=附件面未装配——
	// 直构服务保持旧行为，携带 file_ids 的请求 400 明示）。
	atts *AttachmentSvc
}

// WithDefaultMode 注入缺省执行策略模式（conf approval.default_mode；链式）。
func (s *SessionSvc) WithDefaultMode(m string) *SessionSvc { s.defaultMode = m; return s }

// SetEnforceHumanConfirm 注入审批分离的 policy_mode 钳制开关。
func (s *SessionSvc) SetEnforceHumanConfirm(v bool) { s.enforceHumanConfirm = v }

// 机器身份会话判定收敛至 model.IsMachineCreator（批次二十七：与 scheduler 侧双份
// 合一，前缀字面量单源 model.CreatorAlerts / CreatorAutomation）。

// NewSessionSvc 构造。
func NewSessionSvc(db *gorm.DB, sched *scheduler.Scheduler, approvals *ApprovalSvc) *SessionSvc {
	return &SessionSvc{db: db, sched: sched, approvals: approvals}
}

// SetCredentialAudit 注入凭证使用归因回调：会话创建后按 host 命中凭证实例时留痕（可 nil）。
func (s *SessionSvc) SetCredentialAudit(fn func(sessionID, caseID, host string)) { s.credAudit = fn }

// SetTeams 注入团队域（批次九十四，G2b；可 nil=团队面未启用——可见性退回既有归属语义）。
func (s *SessionSvc) SetTeams(t *TeamSvc) { s.teams = t }

// SetIsolation 注入会话隔离开关（conf auth.isolation；缺省 false=旧全见行为，run.go 显式注入）。
func (s *SessionSvc) SetIsolation(v bool) { s.isolation = v }

// SetQuotaGate 注入提问扣额闸门（可 nil=不限；机器路径 Viewer 零值由闸门自行豁免）。
func (s *SessionSvc) SetQuotaGate(fn func(Viewer) error) { s.quotaGate = fn }

// SetAnonForceFast 注入匿名强制快档开关（conf auth.anon_force_fast，缺省 true）。
func (s *SessionSvc) SetAnonForceFast(v bool) { s.anonForceFast = v }

// SetAttachments 注入会话附件面（批次八十三；可 nil=未装配，直构测试保持旧行为）。
func (s *SessionSvc) SetAttachments(a *AttachmentSvc) { s.atts = a }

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
func (s *SessionSvc) canView(ctx context.Context, sess *model.Session, v Viewer) bool {
	if !s.isolation || v.Admin() {
		return true
	}
	if sess.Creator != "" && !model.IsMachineCreator(sess.Creator) && sess.Creator == v.Identity {
		return true
	}
	// 团队共享（批次九十四，G2b）：team 非空的会话对同队成员开放（读；写仍限属主/admin
	// ——CanManage 不放开）。登录身份才谈成员关系，匿名锚点（anon:*）不命中。
	if sess.TeamID != "" && v.LoggedIn() && s.teams != nil && s.teams.IsMember(ctx, sess.TeamID, v.Identity) {
		return true
	}
	// 非属主兜底：活跃分享豁免（分享链接持有者与控制台同权读取，撤销即失效）；
	// 系统/存量会话无分享时对普通身份一律不可见。
	ok, err := repo.HasActiveSessionShare(ctx, s.db, sess.SessionID)
	return err == nil && ok
}

// CanView 会话归属守卫（handler 各会话端点调用）：不可见返回 false（handler 落 403）。
func (s *SessionSvc) CanView(ctx context.Context, sessionID string, v Viewer) (bool, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return false, err
	}
	return s.canView(ctx, sess, v), nil
}

// CanManage 会话写操作守卫（注入/取消/删除/目标/分享管理等）：属主或 admin（isolation
// 关=旧全权语义）。与 canView 的差异：活跃分享只豁免读——「分享可见≠可写」，与分享页
// 只读形态（dc45c51）对齐，堵住「知道 session_id 即可注入/删除」的写旁路。
func (s *SessionSvc) CanManage(ctx context.Context, sessionID string, v Viewer) (bool, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return false, err
	}
	if !s.isolation || v.Admin() {
		return true, nil
	}
	return sess.Creator != "" && !model.IsMachineCreator(sess.Creator) && sess.Creator == v.Identity, nil
}

// CanViewCase 案例报告可见守卫（/cases/:case_id/report）：按 case_id 定位会话后走
// canView——报告此前完全绕过会话隔离（IDOR），任何登录者/匿名者枚举 case_id 即可读
// 任意会话的终态报告。
func (s *SessionSvc) CanViewCase(ctx context.Context, caseID string, v Viewer) (bool, error) {
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, ekiterrors.NewNotFoundError(fmt.Sprintf("案例 %s 不存在", caseID))
	}
	if err != nil {
		return false, err
	}
	return s.canView(ctx, &sess, v), nil
}

// maxInputLen 会话输入上限（进 PendingInput 文本列并作为 LLM prompt 前缀——不设防会被
// 超大请求体打爆存储与 token 成本）。
const maxInputLen = 8000

// validEntry 入口白名单（IDL 契约：报障/巡检/查询/健康检查/诊断链）。
var validEntry = map[string]bool{"incident": true, "patrol": true, "query": true, "healthcheck": true, "chain": true}

// hostRe 主机名/IP 白名单：host 会作为 MCP 工具的目标参数下发，拒绝空白符/shell 元字符。
var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// validateSessionInput 创建/注入共用的入参校验。
func validateSessionInput(entry, input, host string) error {
	if input == "" {
		return ekiterrors.NewBadRequestError("input 必填")
	}
	if len(input) > maxInputLen {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("input 超长（>%d 字节），请精简后重试", maxInputLen))
	}
	if entry != "" && !validEntry[entry] {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("entry 非法: %q（incident|patrol|query|healthcheck|chain）", entry))
	}
	if host != "" && !hostRe.MatchString(host) {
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
	dp := s.sched.Deps()
	if (dp.Chains != nil && dp.Chains[slug] != nil) || agents.ValidCustomChainSlug(slug) {
		// 绑定对象是诊断链（custom 前缀或链视图成员——含包声明链，2026-10-01 与
		// classifyFor 直派判定同语义化）；不在视图=不存在/停用。
		if dp.Chains == nil || dp.Chains[slug] == nil {
			return ekiterrors.NewBadRequestError(fmt.Sprintf("chain slug %q 不存在或已停用", slug))
		}
		return nil
	}
	if dp.Reg == nil {
		return ekiterrors.NewBadRequestError("专家名册未装配，不可绑定专家")
	}
	def, ok := dp.Reg.Get(slug)
	if !ok {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug 未知: %q（未注册专家）", slug))
	}
	if def.Kind == agents.KindStub {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 是 stub 占位，不可绑定", slug))
	}
	if !dp.Plug.Enabled(slug) {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("expert_slug %q 已停用，请启用后再绑定", slug))
	}
	return nil
}

// Create 创建会话（HTTP 立即返回，进度走 SSE/轮询）。编排由 dispatcher 周期认领拉起——
// 不在此处直起 goroutine：那会与 dispatcher 的 created 认领构成双跑竞态（同一会话
// 并发产出两套环节/审批单）。expertSlug 非空=显式绑定执行专家（专家粘性会话，
// 首轮跳过选路直派；校验失败 400）。policyMode 执行策略模式（spec 2026-09-14）：
// confirm|auto|plan|full，空=conf 缺省档；创建后不可变更（一期不做运行中切换）。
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
func (s *SessionSvc) admitSessionPolicy(v Viewer, creator, policyMode string) (string, error) {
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

func (s *SessionSvc) Create(ctx context.Context, entry, input, host, cluster, expertSlug, policyMode, creator string, v Viewer, fileIDs ...string) (*model.Session, error) {
	if err := validateSessionInput(entry, input, host); err != nil {
		return nil, err
	}
	policyMode, err := s.admitSessionPolicy(v, creator, policyMode)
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
	if err := s.ValidateExpertSlug(expertSlug); err != nil {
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
	now := time.Now()
	sess := &model.Session{
		// 8 字符随机段（31^8≈8.5e11）：随机段是全库唯一键，6 字符段（31^6≈8.9e8）
		// 在常年运行下碰撞即创建失败；CaseID 先行升 8 的同一碰撞数学用到会话主键上。
		SessionID: fmt.Sprintf("sess-%s-%s", now.Format("0102"), randChars(8)),
		// 8 字符随机段（31^8≈2.8e12）：CaseID 是报告查询/防重提判据/知识飞轮文件名的
		// 关联键且无唯一索引，4 字符段（92 万/日）在常年运行下碰撞即跨会话串案。
		CaseID:        fmt.Sprintf("%s-%s", now.Format("0102"), randChars(8)),
		Entry:         entry,
		Host:          host,
		Status:        model.SessionCreated,
		Title:         textutil.TruncEllipsis(input, 80),
		PinnedExpert:  expertSlug,
		Cluster:       cluster,
		TargetPending: targetPending,
		PolicyMode:    policyMode,
		Creator:       creator, // 提审分离链路起点（空=鉴权关闭期无身份，分离不生效）
		// 匿名会话强制快档（spec 决策 6，auth.anon_force_fast 可关）：控 token 消耗的
		// 第二杠杆——匿名不允许烧深度档长链。
		Thinking: thinkingFor(v, s.anonForceFast),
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
	s.sched.PublishUserInput(sess.SessionID, sess.CaseID, input, false, false, atts) // 用户侧留痕（时间线 + 下一轮历史）
	if s.credAudit != nil {
		s.credAudit(sess.SessionID, sess.CaseID, host) // 凭证 per-use 归因（凭证平面 P2）
	}
	return sess, nil
}

// thinkingFor 创建时的思考档位：匿名且钳制开时强制快档（off），其余空=auto（会话级设置可后改）。
func thinkingFor(v Viewer, forceFast bool) string {
	if forceFast && v.Anonymous() {
		return "off"
	}
	return ""
}

// Cancel 取消会话：created/waiting_approval 直接落 cancelled 终态；running/waiting_approval
// 同时向本副本编排协程发协作信号（编排 ctx 以 ErrUserCancelled 原因中止，进行中的
// LLM/MCP 调用随即收敛）。信号先于落库：先改库再信号会留下"状态已 cancelled 但流程
// 仍在执行"的窗口（ waiting_approval 恰逢审批刚被批准时尤其危险——执行段会照常跑完）。
func (s *SessionSvc) Cancel(ctx context.Context, sessionID, operator string) (*model.Session, bool, error) {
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
			return nil, false, ekiterrors.NewConflictError("会话状态已变化，请刷新后重试")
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
		a, aerr := repo.LatestApprovalForSession(ctx, s.db, sessionID)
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
			return nil, false, ekiterrors.NewConflictError("审批已决策且会话不在本副本编排，无法取消；请刷新后重试")
		}
		if ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionWaitingApproval, model.SessionCancelled); err != nil {
			return nil, false, err
		} else if !ok {
			// 恰逢批准：流程已转 running——信号已发，调用方按 running 语义重试即可。
			return nil, false, ekiterrors.NewConflictError("会话状态已变化（审批刚被决策），请重试取消")
		}
		_, _ = repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	case model.SessionRunning:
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
		ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionRunning, model.SessionCancelled)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, ekiterrors.NewConflictError("会话状态已变化，请刷新后重试")
		}
		_, _ = repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	default:
		return nil, false, ekiterrors.NewConflictError(fmt.Sprintf("会话已终态（status=%s），无可取消对象", sess.Status))
	}
	got, err := repo.GetSession(ctx, s.db, sessionID)
	return got, false, err
}

// ListSummaries 会话列表摘要（API 列表页；此前 handler 直连 repo）。隔离开时按
// viewer 过滤：admin/关=全量，否则本人会话 + 所属团队共享会话（批次九十四；系统/
// 存量无主会话不出现）。
func (s *SessionSvc) ListSummaries(ctx context.Context, limit int, v Viewer) ([]repo.SessionSummary, error) {
	owner, teamSlugs := "", []string(nil)
	if s.isolation && !v.Admin() {
		owner = v.Identity
		if s.teams != nil && v.LoggedIn() {
			teamSlugs = s.teams.SlugsOf(ctx, v.Identity)
		}
	}
	return repo.ListSessionSummaries(ctx, s.db, limit, owner, teamSlugs)
}

// Fork 分叉会话（批次九十八，G7）：从既有会话复制出一条独立新会话——继承 entry/目标/
// 粘性专家/团队作用域/对话模式，parent 链接留痕，产出归属操作者。链断点锚点一并接管
//（bq_chain_resume 复制到新会话名下）：fork 后以「同链 + 同输入」注入续跑即命中锚点
// 不重跑只读节点，换输入由 loadChainResume 既有语义自动重置。承接上下文语义：原
// FinalReport 作为新会话的首条队列输入（用户可注入追问）；input 显式给定则覆写。
// 权限：源会话读权限即可分叉（CanView），写不改源——分享只读会话同样可 fork。
// 准入（2026-10-03 审计修复）：Fork 走 admitSessionPolicy 单源——配额照扣、审批分离
// 钳制对继承的 PolicyMode 照常生效（此前原样复制源模式可绕开分离开关）。
func (s *SessionSvc) Fork(ctx context.Context, sessionID, input string, v Viewer) (*model.Session, error) {
	src, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if ok := s.canView(ctx, src, v); !ok {
		return nil, ekiterrors.NewForbiddenError("无权访问该会话")
	}
	carry := input
	if strings.TrimSpace(carry) == "" {
		// 承接上下文：收敛会话承接原结论；在途/未跑会话回落其队列输入（输入单源；
		// PendingInput 为单源化前的遗留列，仅最后兜底兼容读）。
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
		if strings.TrimSpace(carry) == "" {
			carry = src.PendingInput
		}
	}
	policyMode, err := s.admitSessionPolicy(v, v.Identity, src.PolicyMode)
	if err != nil {
		return nil, err
	}
	forked := &model.Session{
		SessionID:       fmt.Sprintf("sess-%s-f%s", time.Now().Format("0102"), randChars(8)),
		CaseID:          fmt.Sprintf("case-%s-%s", time.Now().Format("0102"), randChars(8)),
		Entry:           src.Entry,
		Host:            src.Host,
		Cluster:         src.Cluster,
		PinnedExpert:    src.PinnedExpert,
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
	publishEvent(s.db, nil, forked.SessionID, forked.CaseID, nil, eventbus.EventSessionCreated, "info",
		map[string]any{"entry": forked.Entry, "host": forked.Host, "cluster": forked.Cluster,
			"case_id": forked.CaseID, "forked_from": src.SessionID}, nil)
	return forked, nil
}

// SetSessionTeam 会话挂团队（批次九十四）：属主或 admin 可挂；非 admin 须为团队成员；
// 团队须存在。空 teamSlug=摘除（回既有归属语义）。机创会话（告警/自动化/链）不挂团队
// ——团队语义只对人为创建的会话成立。
func (s *SessionSvc) SetSessionTeam(ctx context.Context, sessionID, teamSlug string, v Viewer) error {
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return err
	}
	if ok, _ := s.CanManage(ctx, sessionID, v); !ok {
		return ekiterrors.NewForbiddenError("仅属主或管理员可设置团队")
	}
	teamSlug = strings.TrimSpace(teamSlug)
	if teamSlug == "" {
		return repo.SetSessionTeamID(ctx, s.db, sessionID, "")
	}
	if _, err := repo.GetTeam(ctx, s.db, teamSlug); err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("团队不存在: %s", teamSlug))
	}
	if !v.Admin() && !s.teams.IsMember(ctx, teamSlug, v.Identity) {
		return ekiterrors.NewForbiddenError(fmt.Sprintf("非团队成员不可挂团队 %s", teamSlug))
	}
	return repo.SetSessionTeamID(ctx, s.db, sessionID, teamSlug)
}

// Get 会话详情 + 环节列表。
func (s *SessionSvc) Get(ctx context.Context, sessionID string) (*model.Session, []model.CaseStep, error) {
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

// InjectInput 多轮注入（P1-1 真队列化）：终态会话重置为 created 续跑新一轮；运行中
// （created/waiting_approval）准入 bq_session_input 行排队，本轮成功收尾后由 HandleTask
// 预算闸放行自动续跑下一轮；takeover=true 且 running 时走接管：既有排队结算 taken_over +
// 新接管条目入队 + ErrSteered 协作中止当前轮，收尾回 created 后 dispatcher 立即以本消息
// 开新一轮。degraded=true = 取消句柄未命中（编排恰在收尾/他副本），已自动降级为排队续跑。
// fileIDs 可变参（批次八十三）：准入前完成归属校验与绑定——无论后续落终态续跑/接管/
// 排队哪条路，这批附件都由下一轮 HandleTask 消费注入。
func (s *SessionSvc) InjectInput(ctx context.Context, sessionID, text string, takeover bool, v Viewer, fileIDs ...string) (*model.Session, bool, error) {
	if text == "" {
		return nil, false, fmt.Errorf("text 必填")
	}
	if len(text) > maxInputLen {
		return nil, false, ekiterrors.NewBadRequestError(fmt.Sprintf("text 超长（>%d 字节），请精简后重试", maxInputLen))
	}
	// 会话附件绑定（批次八十三）：归属/条数/重复引用三道校验在准入前完成，元数据
	// 随本轮 user_input 事件下发（排队注入的芯片也即时可见）。
	var atts []scheduler.InputAttachment
	if len(fileIDs) > 0 {
		if s.atts == nil {
			return nil, false, ekiterrors.NewBadRequestError("附件面未装配")
		}
		rows, err := s.atts.Bind(ctx, fileIDs, sessionID, v.Identity, v.Admin())
		if err != nil {
			return nil, false, err
		}
		atts = toInputAtts(rows)
	}
	// 追问同计一次提问（排队/接管/终态续跑三路都计——配额在准入前结算）。
	if s.quotaGate != nil && v.Role != "" {
		if err := s.quotaGate(v); err != nil {
			return nil, false, err
		}
	}
	// 状态在读写间隙可能被编排收敛（running→succeeded 等），两个状态集合恰补全值域：
	// 一路零行就按新状态重判一次，两轮后仍落空再报冲突（正常调度节奏下不可达）。
	for i := 0; i < 2; i++ {
		sess, err := repo.GetSession(ctx, s.db, sessionID)
		if err != nil {
			return nil, false, err
		}
		switch {
		case sess.Status == model.SessionSucceeded || sess.Status == model.SessionFailed || sess.Status == model.SessionCancelled:
			// 终态续跑：直接以新输入开新一轮（遗留排队结算 superseded——文本仍在
			// user_input 事件流，下一轮历史不丢）。
			// title 不动——标题是会话的话题锚点（创建时定死），追问覆盖会把
			// 「检查本机内存」一路漂成「继续」「继续啊」，列表里无法辨认会话。
			// 准入先于状态回写：输入单源后认领条件含 EXISTS admitted，先有工再回
			// created，认领窗口不会领到无工会话。
			// 零行 = 状态在读写间隙被他路收敛（并发注入另一注方已置 created）：
			// 与函数头契约一致 continue 重判，否则消息不进队列永不被消费，
			// 调用方还拿到假成功响应。
			if _, err := repo.SettleSessionInputs(ctx, s.db, sessionID, repo.InputDiscarded, repo.InputReasonSuperseded); err != nil {
				return nil, false, err
			}
			if err := repo.AdmitSessionInput(ctx, s.db, &model.SessionInput{SessionID: sessionID, Content: text}); err != nil {
				return nil, false, err
			}
			ok, err := repo.ReopenTerminalSession(ctx, s.db, sessionID)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, false, false, atts)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			return got, false, err
		case takeover && sess.Status == model.SessionRunning:
			// 接管（P1-1）：既有排队结算 taken_over + 新条目入队，单事务原子；条件守卫
			// 0 行 = 恰好收敛出 running，重读重判回退排队 → 事件 → ErrSteered 协作中止。
			// CancelCause 未命中不报错——编排收尾的排队检查会自动续跑本消息，体验降级
			// 为「本轮结束后续跑」（degraded 供前端提示）。
			ok, err := repo.TakeoverSessionInput(ctx, s.db, sessionID, text)
			if err != nil {
				return nil, false, err
			}
			if !ok {
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, true, atts)
			hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			if err != nil {
				return nil, false, err
			}
			return got, !hit, nil
		default:
			// 排队（P1-1）：准入钳制（条数/总字节）→ 带状态守卫的队列准入（输入单源：
			// 行记账 + 未终态守卫单事务；旧 pending_input 追加载体已退役）。
			if err := s.queueClampCheck(ctx, sessionID, len(text)); err != nil {
				return nil, false, err
			}
			ok, err := repo.AdmitSessionInputGuarded(ctx, s.db, sessionID, text,
				[]string{model.SessionCreated, model.SessionRunning, model.SessionWaitingApproval})
			if err != nil {
				return nil, false, err
			}
			if !ok {
				// 恰好收敛进终态：重读后走终态续跑分支。
				continue
			}
			s.sched.PublishUserInput(sessionID, sess.CaseID, text, true, false, atts)
			got, err := repo.GetSession(ctx, s.db, sessionID)
			return got, false, err
		}
	}
	return nil, false, ekiterrors.NewConflictError("会话状态连续变化，请刷新后重试")
}

// queueClampCheck 排队准入钳制（P1-1）：admitted 条数与累计字节上限，超限 400 带明确
// 原因（对齐 ZCode 队列 input_too_large 语义——「不跑」在准入时就明说，不静默吞）。
func (s *SessionSvc) queueClampCheck(ctx context.Context, sessionID string, incoming int) error {
	rows, err := repo.ListAdmittedInputs(ctx, s.db, sessionID)
	if err != nil {
		return err
	}
	if len(rows) >= repo.QueueMaxItems {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("排队已满（≥%d 条），请等待本轮结束后再补充输入", repo.QueueMaxItems))
	}
	total := incoming
	for _, r := range rows {
		total += len(r.Content)
	}
	if total > repo.QueueMaxBytes {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("排队总量超限（>%d 字节），请精简或稍后再试", repo.QueueMaxBytes))
	}
	return nil
}

// ReportByCase 案例最终报告（Markdown）。
func (s *SessionSvc) ReportByCase(ctx context.Context, caseID string) (string, error) {
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ekiterrors.NewNotFoundError(fmt.Sprintf("案例 %s 不存在", caseID))
	}
	if err != nil {
		return "", err
	}
	if sess.FinalReport == "" {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("报告尚未生成（status=%s）", sess.Status))
	}
	return sess.FinalReport, nil
}

// ── 队列管理面（P2-3）──

// QueueList 会话排队条目（admitted，准入序）。
func (s *SessionSvc) QueueList(ctx context.Context, sessionID string) ([]model.SessionInput, error) {
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	return repo.ListAdmittedInputs(ctx, s.db, sessionID)
}

// QueueDelete 单条移除：仅 admitted 可移除；移除留痕 queue_removed 事件（前端气泡
// 「已移除」判定与审计依据）。
func (s *SessionSvc) QueueDelete(ctx context.Context, sessionID string, inputID uint64) (bool, error) {
	content, ok, err := repo.DiscardSessionInput(ctx, s.db, sessionID, inputID)
	if err != nil || !ok {
		return ok, err
	}
	if sess, serr := repo.GetSession(ctx, s.db, sessionID); serr == nil {
		s.sched.Publish(sessionID, sess.CaseID, nil, eventbus.EventQueueRemoved, "info",
			map[string]any{"input_id": inputID, "reason": repo.InputReasonUserRemoved,
				"text": textutil.TruncEllipsis(content, 80)})
	}
	return true, nil
}

// QueuePromote 队列条目立即执行（对标 ZCode sendNow）：条目翻转为接管语义（既有排队
// 结算 taken_over + 本条接管入队）+ ErrSteered 协作中止当前轮。会话不在 running 时
// 返回冲突。degraded=true = 取消句柄未命中（编排恰在收尾/他副本），降级排队续跑。
func (s *SessionSvc) QueuePromote(ctx context.Context, sessionID string, inputID uint64) (*model.Session, bool, error) {
	content, ok, err := repo.PromoteSessionInput(ctx, s.db, sessionID, inputID)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, ekiterrors.NewConflictError("条目不可执行（已消费/已移除，或会话不在编排中）")
	}
	got, gerr := repo.GetSession(ctx, s.db, sessionID)
	if gerr != nil {
		return nil, false, gerr
	}
	// 附件元数据补发（批次八十三）：附件在排队时已绑定，Promote 只发布文本——
	// 待消费行即本批附件，补查元数据供时间线芯片渲染。
	var atts []scheduler.InputAttachment
	if s.atts != nil {
		if rows, qerr := s.atts.UnconsumedRows(ctx, sessionID); qerr == nil {
			atts = toInputAtts(rows)
		}
	}
	s.sched.PublishUserInput(sessionID, got.CaseID, content, true, true, atts)
	hit := s.sched.CancelCause(sessionID, scheduler.ErrSteered)
	return got, !hit, nil
}

// ── 会话目标驻留（P3-1）──

// SetGoal 绑定/替换会话目标：active 目标覆写 objective；终态目标重设=重新激活从零计轮。
func (s *SessionSvc) SetGoal(ctx context.Context, sessionID, objective string) (*model.SessionTarget, error) {
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return nil, ekiterrors.NewBadRequestError("objective 必填")
	}
	if len(objective) > maxInputLen {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("objective 超长（>%d 字节）", maxInputLen))
	}
	tgt, err := repo.SetSessionTarget(ctx, s.db, sessionID, objective)
	if err != nil {
		return nil, err
	}
	s.sched.Publish(sessionID, "", nil, eventbus.EventGoalSet, "info",
		map[string]any{"goal_id": tgt.ID, "iteration": tgt.Iteration, "objective": textutil.TruncEllipsis(objective, 200)})
	return tgt, nil
}

// CancelGoal 取消会话目标（active→cancelled 条件迁移；paused 目标亦可经此关闭）。
func (s *SessionSvc) CancelGoal(ctx context.Context, sessionID string) (bool, error) {
	tgt, err := repo.GetActiveTarget(ctx, s.db, sessionID)
	if err != nil || tgt == nil {
		return false, err
	}
	return repo.TransitionSessionTarget(ctx, s.db, tgt.ID, repo.TargetActive, repo.TargetCancelled, 0, "", "")
}

// GetGoal 会话当前 active 目标（无则 nil）。
func (s *SessionSvc) GetGoal(ctx context.Context, sessionID string) (*model.SessionTarget, error) {
	return repo.GetActiveTarget(ctx, s.db, sessionID)
}

// ── 会话级思考档位（P2-4）──

// setSessionEnum 会话单列枚举档位设置的公共骨架：归一（TrimSpace+小写，空=auto）→
// 枚举校验 → 会话存在性 → 单列写 → 回读。思考档位/对话模式共用，第三个同类档位
// （如 effort）直接复用，不再复制 14 行。
func (s *SessionSvc) setSessionEnum(ctx context.Context, sessionID, mode, allowed string,
	apply func(ctx context.Context, sessionID, mode string) error) (*model.Session, error) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		mode = "auto"
	}
	if !strings.Contains(":"+allowed+":", ":"+mode+":") {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("mode 非法: %q（%s）", mode, strings.ReplaceAll(allowed, ":", "|")))
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	if err := apply(ctx, sessionID, mode); err != nil {
		return nil, err
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// SetThinking 设置会话思考档位：auto|on|off（空=auto）。下一轮编排生效（本轮进行中的
// 调用按已读取档位跑完）。
func (s *SessionSvc) SetThinking(ctx context.Context, sessionID, mode string) (*model.Session, error) {
	return s.setSessionEnum(ctx, sessionID, mode, "auto:on:off", func(c context.Context, sid, m string) error {
		return repo.SetSessionThinking(c, s.db, sid, m)
	})
}

// Rename 会话标题重命名（任意状态；标题列单写——首条 user_input 事件原文不动，历史不丢）。
func (s *SessionSvc) Rename(ctx context.Context, sessionID, title string) (*model.Session, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ekiterrors.NewBadRequestError("标题不能为空")
	}
	if len([]rune(title)) > 120 {
		return nil, ekiterrors.NewBadRequestError("标题过长（≤120 字）")
	}
	if err := repo.UpdateSessionTitle(ctx, s.db, sessionID, title); err != nil {
		return nil, err
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// ── 跨轮记忆面（批次三十六）──

// SessionMemory 会话压缩面行（详情页记忆面下发；无折叠行=nil）。
func (s *SessionSvc) SessionMemory(ctx context.Context, sessionID string) (*model.SessionCompact, error) {
	return repo.GetSessionCompact(ctx, s.db, sessionID)
}

// CompactSession 手动压缩（页面「立即压缩」，对标 ZCode /compact）：调度器 CompactNow
// 无视压力阈值强制折叠一轮；running/waiting_approval 由调度器拒绝。
func (s *SessionSvc) CompactSession(ctx context.Context, sessionID string) (bool, string, int, error) {
	if s.sched == nil {
		return false, "", 0, ekiterrors.NewBadRequestError("调度器未装配")
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return false, "", 0, err
	}
	return s.sched.CompactNow(ctx, s.db, sessionID)
}

// ── 会话对话模式（批次四十，对标 ZCode runtime_mode）──

// SetSessionMode 设置对话模式：auto|quick|deep（空=auto）。下一轮编排生效（进行中的
// 轮按已读模式跑完）。模式只改流程选择，审批闸门/执行策略不受影响。
func (s *SessionSvc) SetSessionMode(ctx context.Context, sessionID, mode string) (*model.Session, error) {
	return s.setSessionEnum(ctx, sessionID, mode, "auto:quick:deep", func(c context.Context, sid, m string) error {
		return repo.SetSessionConvMode(c, s.db, sid, m)
	})
}

// Delete 终态会话硬删（级联清事件/环节/审批）。运行中/等待审批/created 不可删——
// 先取消收敛到终态再删；列表清理语义，不做软删（会话非审计主体，审计事件在 audit 面）。
func (s *SessionSvc) Delete(ctx context.Context, sessionID string) error {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return err
	}
	switch sess.Status {
	case model.SessionSucceeded, model.SessionFailed, model.SessionCancelled, model.SessionTimedOut:
	default:
		return ekiterrors.NewConflictError("仅终态会话可删除（succeeded/failed/cancelled/timed_out）；运行中请先停止")
	}
	// 附件级联（批次八十三）：库行与盘上文件一并清（失败不阻断会话删除——清扫面兜底）。
	if s.atts != nil {
		_ = s.atts.DeleteForSession(ctx, sessionID)
	}
	return repo.DeleteSessionCascade(ctx, s.db, sessionID)
}

// ── 只读分享（token 制，可撤销）：链接 = /console#/share/<token>；查看走普通会话
// 详情/事件接口（查看者与控制台同权），撤销即失效。同一会话至多一条活跃分享，
// 重复分享复用同 token（链接稳定），撤销后再次分享换新 token。
func (s *SessionSvc) Share(ctx context.Context, sessionID, operator string) (*model.SessionShare, error) {
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	row, err := repo.UpsertActiveSessionShare(ctx, s.db, sess.SessionID, randChars(24), operator)
	if err != nil {
		return nil, err
	}
	return row, nil
}

// RevokeShare 撤销会话分享（幂等；撤销后旧链接 404）。
func (s *SessionSvc) RevokeShare(ctx context.Context, sessionID string) error {
	return repo.RevokeSessionShare(ctx, s.db, sessionID)
}

// ResolveShare 解析活跃分享 → 会话 ID + 只读分享 JWT（撤销/不存在返回 not found 语义错误）。
// share JWT（role=anonymous + share_session claim）：auth.enabled=true 后匿名持有者
// 无法通过 Bearer 中间件，resolve 放行了、会话详情/事件仍全 401——分享页永远转圈
// （2026-09-22 215 开鉴权首日实弹）。权限边界：该 token 仅在 canView 的活跃分享豁免
// 下可读对应会话，撤销分享即失效；role=anonymous 不得管理面，提问走匿名配额。
func (s *SessionSvc) ResolveShare(ctx context.Context, token string) (string, string, error) {
	row, err := repo.GetSessionShareByToken(ctx, s.db, token)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", "", ekiterrors.NewNotFoundError("分享不存在或已撤销")
		}
		return "", "", err
	}
	sid := row.SessionID
	shareJWT, err := mw.JWTGenerateToken(jwt.MapClaims{
		"sub": "share-reader", "role": "anonymous", "share_session": sid,
	})
	if err != nil {
		return "", "", err
	}
	return sid, shareJWT, nil
}
