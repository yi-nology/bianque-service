// Package service 业务逻辑层：审批闸门（Phase① §5）与会话管理。
package approval

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/gormx/tenant"
	"github.com/oekit/pkg/contextx"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/timex"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	gapproval "github.com/yi-nology/gopkg/approval"
)

// ApprovalSvc 审批闸门（实现 scheduler.ApprovalGate）。
// 安全语义（§5.2）：token 明文只在 approve 内部生成与引擎内存中传递；库存 sha256 哈希；
// ConsumeToken 一次性核销；超时 deny by default。
//
// ⭐ 状态机内核 = github.com/yi-nology/gopkg/approval（gopkg#13 下沉自本文件，批次五百
// 七十七收编）：Submit/AskUserSubmit/Decide/DecideSystem/Cancel/AwaitDecision/
// ConsumeToken/HasSamePlanHash/SweepExpired、deny-by-default 谓词、审批分离、L4 双确认
// 与永不代批、执行凭据（tokenx 载荷绑定 approval_id/case_id/plan_hash/expires_at）全在
// 上游。本包只留**宿主适配与产品面**：
//   - approvalStore：bq_approval 的 CAS 迁移（repo 单源）；
//   - approvalPublisher：决策/过期/取消事件 → 本仓事件面 + IM 结果卡 + 审计留痕；
//   - 产品面方法：提审人候选面（separationDeciders/AdminDeciderCount）、未决催办扫描
//     （SweepUnnotifiedRequests）、会话同类/全部授权（GrantSession*）、Get/List；
//   - 错误信封：上游哨兵 → 本仓 ekierrors（状态码/文案与历史一致）。
//
// ⚠️ 执行凭据形态随上游升级为 tokenx v2（claims 绑定四字段）。凭据**不落库明文**、只在
// 决策与执行之间的内存/审批行哈希里流转：跨版本升级窗口内「已批准未核销」的单据会因
// 哈希形态不同而核销失败（fail-closed，需重新发起）——部署脚本的 drain_running 静默窗
// 已把该窗口压到近零。
type ApprovalSvc struct {
	db       *gorm.DB
	store    *repo.Store // 域组合根（审批域迁移面；nil 时按 db 临时组装）
	bus      *eventbus.Bus
	secret   []byte           // 审批密钥（状态机内核与执行凭据共用同一 conf approval.secret）
	notifier *common.Notifier // IM 推送（WP-N1；可 nil=不推送）
	audit    *audit.AuditSvc  // 管理操作审计（批次二百六十六；nil=no-op）

	// svc 状态机内核（上游）。
	svc *gapproval.Service

	// clock 时间源+计时器（批732）：进程内到期撤销的 timer 与上游内核的到期判定
	// **共用同一只钟**——上游 Config.Now 取本钟的 Now 方法值（方法值即
	// func() time.Time，两种注入惯例在此咬合）。只假一边=假时钟推进了 timer 而
	// 内核仍按真实时间判未到期，测试照样得真睡（原版 Sleep 300ms/400ms）。
	clock timex.Clock

	// 读回镜像：上游 Service 不导出 getter，而这些值在治理热更断言/诊断面要读。
	// 唯一写入口是本文件的 Set*（同时写镜像与上游），不存在第二事实源。
	mu              sync.Mutex
	timeout         time.Duration
	askTimeout      time.Duration
	fast            *fastTrack
	requireSeparate bool

	// rework 审批退回重跑回调（#26，chain_gate）：装配在组合根（run.go 注入
	// SessionSvc.ReworkApproval）——避免 approval→session 包环；未装配时明确拒绝。
	rework func(ctx context.Context, approvalID, targetNode, note, by string) (bool, error)
}

// SetAudit 注入审计面（run.go 装配）。
func (s *ApprovalSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// fastTrack 快速通道（WP-N1）：风险 ≤ maxRisk 的审批单改走短超时档。
// 只改超时档，不改决策语义——超时仍 deny by default（红线不回退）。
type fastTrack struct {
	timeout time.Duration
	maxRisk int
}

// l4Phrase L4 双确认短语格式（= 上游 L4Phrase；签名校验语义）：确认执行 <request_type>。
func l4Phrase(requestType string) string { return gapproval.L4Phrase(requestType) }

// SetRequireSeparateApprover 注入审批人≠提审人开关（conf approval.require_separate_approver）。
func (s *ApprovalSvc) SetRequireSeparateApprover(v bool) {
	s.mu.Lock()
	s.requireSeparate = v
	s.mu.Unlock()
	s.svc.SetRequireSeparateApprover(v)
}

// RequireSeparateApprover 读审批分离闸当前状态（只读快照）。给 handler 用：
// 分离闸开启且提审人本人尝试决策时，决策面会拒（提审人不得自批），而普通操作者
// 又无权决策他人提审的审批单 ⇒ 该单在本档位下无人可批；错误文案需要据此指出
// 「须由管理员决策」这条出路，而不是含糊的「请由其他操作者决策」。
func (s *ApprovalSvc) RequireSeparateApprover() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requireSeparate
}

// separationDeciders 列出「审批分离闸下能决策某审批单」的候选人。
//
// 口径（与 handler 面的属主闸同源推导，见 biz/handler/bianque.Decide）：
// 非 admin 登录用户**仅可决策本人提审的审批单**（属主预检）⇒ 别人提审的单，
// 普通操作者没有决策权；而 admin 可决策任意审批单。⇒ 分离闸开启后，一单的
// 候选决策人 = **admin 角色且未停用的用户，排除提审人本人**。
//
// 停用账号（DisabledAt 非空）不算候选——登不进来也批不了。
func (s *ApprovalSvc) separationDeciders(ctx context.Context, proposer string) ([]string, error) {
	var names []string
	q := s.db.WithContext(ctx).Model(&model.User{}).
		Where("role = ?", auth.RoleAdmin).
		Where("disabled_at IS NULL")
	if proposer != "" {
		q = q.Where("username <> ?", proposer)
	}
	if err := q.Pluck("username", &names).Error; err != nil {
		return nil, err
	}
	return names, nil
}

// AdminDeciderCount 当前可用的 admin 决策人数量（未停用）。启动期自检用：
// 分离闸开启时该值 ≤1 ⇒ 人为会话的审批单极可能无人可批（提审人本人被分离闸拒）。
func (s *ApprovalSvc) AdminDeciderCount(ctx context.Context) (int, error) {
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).
		Where("role = ?", auth.RoleAdmin).
		Where("disabled_at IS NULL").
		Count(&n).Error; err != nil {
		return 0, err
	}
	return int(n), nil
}

// SetTimeout 运行时改审批默认超时（settings 页热更新；逐单创建时读，进行中单据不受影响）。
func (s *ApprovalSvc) SetTimeout(d time.Duration) {
	if d > 0 {
		s.mu.Lock()
		s.timeout = d
		s.mu.Unlock()
		s.svc.SetTimeout(d)
	}
}

// Timeout 读回缝（与 SetTimeout 对偶）：治理热更断言与诊断面读生效值。
func (s *ApprovalSvc) Timeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timeout
}

// FastTrackParams 读回缝（与 SetFastTrack 对偶）：快速档关闭时返回 0,0。
func (s *ApprovalSvc) FastTrackParams() (timeout time.Duration, maxRisk int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fast == nil {
		return 0, 0
	}
	return s.fast.timeout, s.fast.maxRisk
}

// SetAskTimeout 配 ask_user 提问卡窗口（批次二百五十一；conf approval.ask_user_timeout；
// ≤0 视为未配置，落缺省 5m——与 SetTimeout 同纪律，逐单创建时读）。
func (s *ApprovalSvc) SetAskTimeout(d time.Duration) {
	if d > 0 {
		s.mu.Lock()
		s.askTimeout = d
		s.mu.Unlock()
		s.svc.SetAskTimeout(d)
	}
}

// askWindow 提问卡实际窗口（未配置回落 5m）。
func (s *ApprovalSvc) askWindow() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.askTimeout > 0 {
		return s.askTimeout
	}
	return gapproval.DefaultAskTimeout
}

// SetFastTrack 运行时改快速通道（settings 页热更新；enabled=false 摘除，逐单创建时读）。
func (s *ApprovalSvc) SetFastTrack(enabled bool, fastTimeout time.Duration, maxRisk int) {
	if !enabled {
		s.mu.Lock()
		s.fast = nil
		s.mu.Unlock()
		s.svc.SetFastTrack(false, 0, 0)
		return
	}
	if fastTimeout <= 0 {
		fastTimeout = gapproval.DefaultFastTrackTimeout
	}
	if maxRisk <= 0 {
		maxRisk = gapproval.DefaultFastTrackMaxRisk
	}
	s.mu.Lock()
	s.fast = &fastTrack{timeout: fastTimeout, maxRisk: maxRisk}
	s.mu.Unlock()
	s.svc.SetFastTrack(true, fastTimeout, maxRisk)
}

// NewApprovalSvc 构造（真实时钟）。
func NewApprovalSvc(db *gorm.DB, bus *eventbus.Bus, timeout time.Duration, secret string) *ApprovalSvc {
	return NewApprovalSvcWithClock(db, bus, timeout, secret, nil)
}

// NewApprovalSvcWithClock 构造并指定时钟（nil = timex.SystemClock）。时钟必须在构造期
// 给定：上游内核在 gapproval.New 时捕获 Now，事后 WithClock 换不掉它。
func NewApprovalSvcWithClock(db *gorm.DB, bus *eventbus.Bus, timeout time.Duration, secret string, clock timex.Clock) *ApprovalSvc {
	if secret == "" {
		// 未配置时每次启动随机——重启后未消费凭据校验必然失败（deny by default，安全默认）
		secret = common.RandToken()
	}
	if timeout <= 0 {
		timeout = gapproval.DefaultTimeout
	}
	if clock == nil {
		clock = timex.SystemClock{}
	}
	s := &ApprovalSvc{db: db, store: repo.NewStore(db), bus: bus, secret: []byte(secret), timeout: timeout, clock: clock}
	svc, err := gapproval.New(gapproval.Config{
		Store:     approvalStore{db: db, store: s.store},
		Publisher: approvalPublisher{s: s},
		Secret:    secret,
		Timeout:   timeout,
		Now:       clock.Now,
	})
	if err != nil { // Store 恒非 nil：装配期编程错误，fail-fast
		panic("approval: 状态机装配失败: " + err.Error())
	}
	s.svc = svc
	return s
}

// repos 取域组合根：直构测试未装配时按 db 临时组装（与 SessionSvc.repos 同款）。
func (s *ApprovalSvc) repos() *repo.Store {
	if s.store != nil {
		return s.store
	}
	return repo.NewStore(s.db)
}

// WithNotifier 挂 IM 推送（WP-N1）。
func (s *ApprovalSvc) WithNotifier(n *common.Notifier) *ApprovalSvc { s.notifier = n; return s }

// WithFastTrack 启用快速通道：risk≤maxRisk 走 fastTimeout 档（WP-N2；缺省 maxRisk=1 仅 LOW）。
func (s *ApprovalSvc) WithFastTrack(fastTimeout time.Duration, maxRisk int) *ApprovalSvc {
	s.SetFastTrack(true, fastTimeout, maxRisk)
	return s
}

// emit 审批侧事件出口：委托 PublishEvent 唯一出口（脱敏→落库拿游标 ID→广播；落库
// 失败静默降级——审批闸门的主语义不受审计广播失败影响）。
func (s *ApprovalSvc) emit(a *model.Approval, stepID uint64, typ, level string, payload map[string]any) {
	common.PublishEvent(s.db, s.bus, a.SessionID, a.CaseID, &stepID, typ, level, payload, nil)
}

// Submit 创建审批单（pending + expires_at）。riskLevel 由调度器传入（llm 评估与引擎
// 基准合成后的终值，只升不降）。
//
// 审批分离闸产品前置（上游不判「有没有第二个人可批」——那是宿主组织面）：分离闸开启且
// 提审人为真人时，候选决策人集合为空 ⇒ 这张单永远批不了 ⇒ **提审即早失败**，而不是让
// 会话在审批窗里空转到超时。机器身份会话不受本闸约束（其决策由 system_policy 代批）。
func (s *ApprovalSvc) Submit(ctx context.Context, sess *model.Session, step *model.CaseStep, plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (string, error) {
	if s.RequireSeparateApprover() && sess.Creator != "" && !model.IsMachineCreator(sess.Creator) {
		deciders, derr := s.separationDeciders(ctx, sess.Creator)
		if derr != nil {
			return "", derr
		}
		if len(deciders) == 0 {
			return "", ekiterrors.NewBadRequestError("审批分离已开启，但当前部署没有可用的第二审批人（需至少一名未停用的管理员，且不能是提审人本人）——该方案无人可批，请先补管理员或关闭 approval.require_separate_approver")
		}
	}
	planJSON := repo.MustPayload(plan)
	// 批F1 批724 案底兜底（sess-1120-vc2ezmxx / sess-1126-vdr34ukn）：上游对空
	// request_type 以「case_id/request_type 不能为空」400 打死整轮（会话 failed、
	// 审批环节永挂）。引擎侧归一（plan.normalizePlanRequestType）已覆盖两条提审
	// 路径，这里是**审批面唯一收口点的最后防线**：任何未来路径/回归把空值送进来，
	// 落缺省 plan（与引擎归一最终缺省同口径）而不是 400。类型语义单源=model.RequestTypePlan。
	reqType := strings.TrimSpace(plan.RequestType)
	if reqType == "" {
		reqType = model.RequestTypePlan
		logging.For("approval").Warnf("提审报告缺 request_type，审批面兜底缺省 %s（引擎归一缺位，排查提审路径）: session=%s case=%s",
			reqType, sess.SessionID, sess.CaseID)
	}
	id, err := s.svc.Submit(ctx, gapproval.SubmitInput{
		CaseID:            sess.CaseID,
		SessionID:         sess.SessionID,
		StepID:            step.ID,
		RequestType:       reqType,
		RiskLevel:         riskLevel,
		PlanReport:        planJSON,
		LLMRiskAssessment: llmAssessment,
		CreatedBy:         sess.Creator,
	})
	if err != nil {
		return "", translateApprovalErr(err)
	}
	// N-1：卡片推送（fire-and-forget）。上游只返回 id，卡片要整行（方案摘要/风险/链接），
	// 故重读一次（主键读，成本可忽略）。
	if a, gerr := s.repos().Approvals.Get(ctx, id); gerr == nil {
		s.notifier.ApprovalRequested(a)
		s.scheduleExpiry(a)
	}
	return id, nil
}

// AskUserSubmit 创建 ask_user 提问卡行（批次二百五十一）：与 Submit 同管道——sweep/
// AwaitDecision/deny-by-default/决策事件全复用，差异只有三点（均在上游同口径）：
// ① RequestType=ask_user 且 CreatedBy 恒空（提审=引擎自身，审批分离天然不触）；
// ② 窗口用 askWindow（5m 量级，短于审批窗）；③ 风险恒 1，不触 L4 双确认/代批红线。
func (s *ApprovalSvc) AskUserSubmit(ctx context.Context, sess *model.Session, stepID uint64, question string, options []string, assumption string) (string, error) {
	id, err := s.svc.AskUserSubmit(ctx, gapproval.AskUserInput{
		CaseID:     sess.CaseID,
		SessionID:  sess.SessionID,
		StepID:     stepID,
		Question:   question,
		Options:    options,
		Assumption: assumption,
	})
	if err != nil {
		return "", translateApprovalErr(err)
	}
	if a, gerr := s.repos().Approvals.Get(ctx, id); gerr == nil {
		s.notifier.ApprovalRequested(a) // 提问卡推送（批次二百五十六，Notifier 分族 ask_user 形态；url 空=空操作）
		s.scheduleExpiry(a)
	}
	return id, nil
}

// renderAskUserText text_render IM 预留纯文本形态（= 上游 RenderAskUserText）。
func renderAskUserText(question string, options []string) string {
	return gapproval.RenderAskUserText(question, options)
}

// ExpiredFor deny-by-default 红线判定（= 上游 ExpiredFor；对外保留旧签名）。
func ExpiredFor(a *model.Approval, decision string) bool {
	return gapproval.ExpiredFor(&gapproval.Request{ExpiresAt: a.ExpiresAt}, gapproval.Status(decision), time.Now())
}

// Decide 审批决策（API 入口）：仅 pending 可迁移（条件 UPDATE，§5.3）；
// approve 时签发一次性执行 token（明文仅入引擎内存）。上游执行全部守卫
// （分离/L4 双确认/过期），本函数只做错误信封翻译。
//
// execute 为可变参（批F1）：plan 档「批准并执行」意图。可变参形态保住 26 处存量
// 调用点零改动；deny-by-default——缺省（不传/false）=现状仅认可方案不执行。
// 仅 request_type=plan 的单受理：非 plan 单传 true → 400 + REQ_INVALID；校验在
// 上游 CAS 之前（拒绝不留半截状态）。意图落 bq_event 投影（与批C3 delegate 同款
// 零 DDL 纪律），引擎 plan.go 获批分支据此走 ExecuteAndVerify 或 FinalizePlanOnly。
func (s *ApprovalSvc) Decide(ctx context.Context, approvalID, decision, by, note, confirmPhrase string, approvedSteps []int, execute ...bool) (bool, error) {
	wantExec := len(execute) > 0 && execute[0]
	if wantExec {
		a, err := s.repos().Approvals.Get(ctx, approvalID)
		if err != nil {
			return false, err
		}
		if a.RequestType != model.RequestTypePlan {
			return false, errcode.New(errcode.ReqInvalid, 400,
				"execute 仅受理计划方案单（request_type=plan），本单类型 "+a.RequestType)
		}
	}
	ok, err := s.svc.Decide(ctx, approvalID, gapproval.Status(decision), by, note, confirmPhrase)
	if err != nil {
		return false, translateApprovalErr(err)
	}
	// 部分放行（批736）：决策成功且声明了步骤子集 ⇒ 落审批行（执行器凭据签发
	// 与 SKIPPED 跳过的判据单源）。空集=全量放行，行不落（现状语义零破坏）。
	if ok && decision == "approved" && len(approvedSteps) > 0 {
		if jerr := s.persistApprovedSteps(ctx, approvalID, approvedSteps); jerr != nil {
			return ok, jerr
		}
	}
	// 批F1「批准并执行」意图投影：CAS 成功且单据真到 approved 终态才落帧——
	// L4 首确认同样 ok=true 但单仍 pending（非终态），重读行判终态防意图帧抢跑；
	// 决策失败（他方已决/过期）不落帧。帧先于引擎唤醒返回落定为主路径，引擎侧
	// 读取另有有界重试兜窄窗竞态（plan.planExecuteRequested）。
	if ok && wantExec && decision == "approved" {
		if a, gerr := s.repos().Approvals.Get(ctx, approvalID); gerr == nil && a.Status == model.ApprovalApproved {
			s.emit(a, a.StepID, events.KindApprovalExecuteRequested, "info",
				map[string]any{"approval_id": approvalID, "by": by})
		}
	}
	return ok, nil
}

// SetReworkFunc 装配退回重跑回调（#26；run.go 注入 SessionSvc.ReworkApproval）。
func (s *ApprovalSvc) SetReworkFunc(fn func(ctx context.Context, approvalID, targetNode, note, by string) (bool, error)) {
	s.rework = fn
}

// Rework 审批节点级退回重跑（#26，decision="rework" 的服务入口）：驳回当前闸门并以
// target_node 为起点续跑（复用上游已完成节点产物）。具体编排在 session 服务（组合根
// 注入回调，避免 approval→session 包环）；未装配时明确拒绝而不是静默丢弃。
func (s *ApprovalSvc) Rework(ctx context.Context, approvalID, targetNode, note, by string) (bool, error) {
	if s.rework == nil {
		return false, errcode.New(errcode.ReqInvalid, 400, "退回重跑面未装配（组合根未注入 ReworkApproval）")
	}
	return s.rework(ctx, approvalID, targetNode, note, by)
}

// persistApprovedSteps 部分放行步骤集落审批行（ctx 无租户约束：admin/用户 decide
// 的 ctx 已由中间件注入；审批行 creator=提审人，decide 人可能是 admin——
// WithoutScope 保证跨主体写面，approve-what-you-execute 的命令原文不受影响）。
func (s *ApprovalSvc) persistApprovedSteps(ctx context.Context, approvalID string, steps []int) error {
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	if err := s.db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Approval{}).
		Where("approval_id = ?", approvalID).
		Update("approved_steps", string(raw)).Error; err != nil {
		return err
	}
	return nil
}

// DecideSystem 操作审计门的策略代批（spec 2026-09-14-policy-modes-audit-gate-design §5
// 插点一）：auto/full 模式矩阵放行的审批单由策略决策而非人——审批单/事件/token 与人工
// 决策同一语义，仅 decided_by=system_policy（审计完整性零降级）。L4 永不代批；过期单
// 不得批准（与 Decide 同一 deny-by-default 红线）。
func (s *ApprovalSvc) DecideSystem(ctx context.Context, approvalID, decision, reason string) (bool, error) {
	ok, err := s.svc.DecideSystem(ctx, approvalID, gapproval.Status(decision), reason)
	if err != nil {
		return false, translateApprovalErr(err)
	}
	return ok, nil
}

// ── 委派面（批C3：decision=delegate；零 DDL——委派事实只落 bq_event 投影 + 审计链）──

// L4RiskLevel L4 高危档阈值（= 上游 gapproval.RiskL4 的本仓出口）：svc.Delegate 的
// 禁委派校验链与 handler 403 data 的 can_delegate 判据共用同一常量，防两处字面量漂移
// （handler 不直依赖上游内核——经本包转发，与门面纪律同源）。
const L4RiskLevel = gapproval.RiskL4

// Delegate 审批权委派：把 pending 单的决策权从 from 转交给 to（单据状态不动）。
//
// 校验链（逐条 400/409 显式拒，deny by default）：to 非空 → to≠from（不可自委派）→
// 单据 pending（终态/过期不可委派）→ 非 L4（RiskLevel≥4 禁委派，高危单须合规审批人
// 双确认，委派会绕开双确认的人际链）→ to 存在且未停用且持 auth.PermApprovalDecide。
// 通过后发 approval_delegated 事件（前端时间线 + DelegatedTo 投影的事实源）+
// audit.Record("approval.delegate")（哈希链留痕）。零 DDL：不写 approval 行。
func (s *ApprovalSvc) Delegate(ctx context.Context, approvalID, from, to, note string) (*model.Approval, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil, errcode.New(errcode.ReqInvalid, 400, "delegate_to 不能为空")
	}
	if to == from {
		return nil, errcode.New(errcode.ReqInvalid, 400, "不可将审批权委派给自己")
	}
	a, err := s.repos().Approvals.Get(ctx, approvalID)
	if err != nil {
		return nil, err
	}
	if a.Status != model.ApprovalPending {
		return nil, errcode.New(errcode.ApprovalAlreadyDecided, 409, "审批单已非待决策状态，无法委派")
	}
	if a.RiskLevel >= L4RiskLevel {
		return nil, errcode.New(errcode.ReqInvalid, 400, "L4 高危审批单禁止委派，须由合规审批人双确认")
	}
	var target model.User
	if err := s.db.WithContext(ctx).Where("username = ? AND disabled_at IS NULL", to).First(&target).Error; err != nil || !auth.Can(target.Role, auth.PermApprovalDecide) {
		return nil, errcode.New(errcode.ReqInvalid, 400, "委派目标不存在、已停用或无审批决策权限")
	}
	s.emit(a, a.StepID, events.KindApprovalDelegated, "info", map[string]any{"approval_id": a.ApprovalID, "from": from, "delegate_to": to, "note": note})
	s.audit.Record(audit.AuditEntry{Actor: from, Action: "approval.delegate", ResourceType: "approval", ResourceID: a.ApprovalID, Detail: map[string]any{"delegate_to": to, "session_id": a.SessionID, "note": note}})
	return a, nil
}

// DelegatedTo 委派投影读取：从 bq_event 取该单最新一条 approval_delegated 的
// delegate_to（零 DDL 的事件投影；未委派/读不到返回空串——委派事件落库本就是
// 「落库失败静默降级」语义，投影读取同口径，不给审批主链加错误分支）。
func (s *ApprovalSvc) DelegatedTo(ctx context.Context, approvalID string) string {
	a, err := s.repos().Approvals.Get(ctx, approvalID)
	if err != nil {
		return ""
	}
	evs, err := repo.ListEventsByType(ctx, s.db, a.SessionID, events.KindApprovalDelegated, 20)
	if err != nil {
		return ""
	}
	// ListEventsByType id 升序返回 ⇒ 从尾向头找最新一帧；approval_id 对齐防跨单串帧
	// （同会话多张单时 session+type 会捞到别人的委派帧）。
	for i := len(evs) - 1; i >= 0; i-- {
		var p struct {
			ApprovalID string `json:"approval_id"`
			DelegateTo string `json:"delegate_to"`
		}
		if json.Unmarshal(evs[i].Payload, &p) == nil && p.ApprovalID == approvalID && p.DelegateTo != "" {
			return p.DelegateTo
		}
	}
	return ""
}

// DelegateCandidates 委派候选审批人名单（批C4）：未停用用户（disabled_at IS NULL）中
// 持 auth.PermApprovalDecide（admin|user）者，排除 excludeUsers（调用方传
// viewer.Identity 与提审人 a.CreatedBy），username 升序确定序；空集回**空切片非 nil**
// （wire 面契约：candidates 序列化为 [] 而非 null）。
//
// 与 separationDeciders 的口径差异：后者只列 admin（分离闸「谁能**直接**决策」——
// 属主预检下普通操作者无权决策他人单据）；本方法列**能力面**——user 档虽无直接
// 决策权，但可经委派获得（handler 委派放行闸：DelegatedTo==本人 即放行，svc.Delegate
// 校验 to 持同款能力）。消费面唯一：decide 分离闸 403 的 data.candidates——候选名单
// 是信息暴露面，只回给已认证且确实撞 403 的请求方（handler 侧纪律），不进任何 GET 面。
func (s *ApprovalSvc) DelegateCandidates(ctx context.Context, excludeUsers ...string) ([]string, error) {
	q := s.db.WithContext(ctx).Model(&model.User{}).
		Where("disabled_at IS NULL").
		Order("username")
	if len(excludeUsers) > 0 {
		q = q.Where("username NOT IN ?", excludeUsers)
	}
	var users []model.User
	if err := q.Find(&users).Error; err != nil {
		return nil, err
	}
	names := make([]string, 0, len(users))
	for _, u := range users {
		if auth.Can(u.Role, auth.PermApprovalDecide) {
			names = append(names, u.Username)
		}
	}
	return names, nil
}

// CancelPending 用户取消待批审批单（会话取消 API 的 waiting_approval 分支）。
func (s *ApprovalSvc) CancelPending(ctx context.Context, approvalID, by, note string) (bool, error) {
	ok, err := s.svc.Cancel(ctx, approvalID, by, note)
	if err != nil {
		return false, translateApprovalErr(err)
	}
	return ok, nil
}

// AwaitDecision 阻塞等待决策（轮询 + 通知双通道；惰性超时撤销兜底）。
func (s *ApprovalSvc) AwaitDecision(ctx context.Context, approvalID string) (status, token, note string, err error) {
	d, err := s.svc.AwaitDecision(ctx, approvalID)
	if err != nil {
		return "", "", "", err
	}
	return string(d.Status), d.Token, d.Note, nil
}

// ConsumeToken 一次性核销执行凭据（上游：先验签再 CAS 核销）。
func (s *ApprovalSvc) ConsumeToken(ctx context.Context, approvalID, token string) (bool, error) {
	return s.svc.ConsumeToken(ctx, approvalID, token)
}

// HasSamePlanHash 防驳回后原样重提。
func (s *ApprovalSvc) HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return s.svc.HasSamePlanHash(ctx, caseID, planHash)
}

// SweepExpired 周期扫描到期待批单（与会话级惰性判定的双保险；可测试注入短周期）。
//
// ⚠️ 只静音 context.Canceled、**不换 contextx.IsCancellation**（批732 钉死；pkg#650
// 落地后 2026-12-11 收编即迁：窄变体 contextx.IsCanceled = errors.Is(err,
// context.Canceled) 逐字，语义零变）：
// 本方法的两个调用方传入的 ctx 都**没有 deadline**（scheduleExpiry 传 context.Background()，
// 周期循环传 App 根 ctx）⇒ DeadlineExceeded 在这里只可能来自内层 DB 操作自己的超时
// = 真故障，必须留日志；IsCancellation 连 DeadlineExceeded 一起静音 = 可观测性回退。
// 「取消不是失败」的矩阵口径针对的是**本操作被取消**，这里不适用。
func (s *ApprovalSvc) SweepExpired(ctx context.Context) {
	if _, err := s.svc.SweepExpired(ctx); err != nil {
		if !contextx.IsCanceled(err) {
			logging.For("approval").Warnf("到期审批扫描失败（本周期跳过）: %v", err)
		}
	}
}

// scheduleExpiry 进程内到期撤销（与周期 Sweep 双保险）：上游内核**不持 timer**（宿主
// 负责），这里按行到期时刻挂一次 AfterFunc——到点触发 SweepExpired（CAS 幂等：他方已
// 决策的行不会被改写）。没有它，到期状态要等下一轮周期扫描才收敛，deny-by-default 的
// 「到点即拒」在扫描间隙里会退化成「到点仍 pending」。
func (s *ApprovalSvc) scheduleExpiry(a *model.Approval) {
	if a == nil {
		return
	}
	d := a.ExpiresAt.Sub(s.clock.Now())
	if d < 0 {
		d = 0
	}
	// 与 time.AfterFunc 同语义（到点在自己的 goroutine 里跑一次）；走 clock.NewTimer
	// 而非裸 AfterFunc = 到期时点可被 clocktest.FakeClock.Advance 确定性推进。
	t := s.clock.NewTimer(d)
	async.GoSafeLabeled("approval.expiry", func() {
		<-t.C
		s.SweepExpired(context.Background())
	})
}

// approvalRemindAfter 审批单创建后仍未决策多久补推一次卡片：丢帧兜底与未决催办二合一
// （实时 fire-and-forget 推送在进程崩溃/webhook 抖动窗口会静默丢失，send 失败仅日志
// 不重试；审批人漏看则直到超时 deny 才有下一张卡）。缺省超时 30min 的 1/3 位点，每单
// 至多两卡（创建实时卡 + 本补推卡）。
const approvalRemindAfter = 10 * time.Minute

// SweepUnnotifiedRequests 审批创建卡片的扫描兜底+未决催办（批次二百一十四）：对「创建
// 事件未落推送标记」的审批单，pending 且已过 approvalRemindAfter 的补推一次；已决策/
// 过期/取消的不推（结果卡由策略/决策路径负责）只落标记收敛扫描集。标记在推送调用
// 之后落库——宁可崩溃窗口重推一次，不可标记先行漏推（与 notifyOutcome 同一取舍）。
func (s *ApprovalSvc) SweepUnnotifiedRequests(ctx context.Context, now time.Time) int {
	if s.notifier == nil || s.db == nil {
		return 0
	}
	evs, err := repo.ListUnnotifiedApprovalRequests(ctx, s.db, now.Add(-24*time.Hour), 20)
	if err != nil {
		return 0
	}
	n := 0
	for _, ev := range evs {
		var payload struct {
			ApprovalID string `json:"approval_id"`
		}
		_ = json.Unmarshal(ev.Payload, &payload)
		if payload.ApprovalID == "" {
			_ = repo.MarkEventNotified(ctx, s.db, ev.ID, now) // 无法归属的帧：落标记防反复空转
			continue
		}
		a, err := s.Get(ctx, payload.ApprovalID)
		if err != nil {
			// 两种「读不到」代价相反，必须分开（批次五百三十九）。
			//
			// 审批单**已经不在了**（404）是永久事实：重试到天荒地老也不会出现。而本函数
			// 每轮从按 id 升序的窗口里取至多 20 条，于是每条孤儿事件都**每轮**重新占到
			// 一席——攒够 20 条，整条催办扫描彻底停摆，真正待推的单一条也轮不到，且平台
			// 零痕迹（既没推、也没标记、也没有日志）。此前这里一律按瞬时处置。
			// 处置：落标记收敛扫描集 + 留痕。
			//
			// 反过来，读单**瞬时**故障（连接/超时/DB 抖动）绝不能标记：标记了就等于永久
			// 放弃一次本该补推的催办。留待下一轮。
			if repo.IsNotFound(err) {
				logging.For("approval").Warnf("审批创建事件指向的审批单已不存在（落标记收敛扫描集，不再催办）: approval=%s event=%d err=%v",
					payload.ApprovalID, ev.ID, err)
				_ = repo.MarkEventNotified(ctx, s.db, ev.ID, now)
				continue
			}
			continue // 读单瞬时失败：不标记，下轮重试
		}
		if a.Status == model.ApprovalPending {
			if now.Sub(a.CreatedAt) < approvalRemindAfter {
				continue // 未过阈值：不推不标记（留待下轮过阈值催办）
			}
			// 先送达再落标记（方案 §4.2 判据，批次五百三十一）：此前这里是异步
			// ApprovalRequested + 无条件 MarkEventNotified ⇒ webhook 抖动或进程崩溃窗口
			// 内那张卡会被标成「已通知」而永不重推——审批人等一张永远不来的卡，平台零痕迹。
			// 失败即**整轮止步**：连不上多半是 webhook 整体不可用，逐个硬等 20 次超时
			// 只会把 2min 的扫描周期占满，留给下一轮更快重试。
			if err := s.notifier.DeliverApprovalRequested(a); err != nil {
				logging.For("approval").Warnf("审批催办卡未送达（不落标记，下轮重试）: approval=%s err=%v", a.ApprovalID, err)
				break
			}
			n++
		}
		_ = repo.MarkEventNotified(ctx, s.db, ev.ID, now)
	}
	return n
}

// Get 读取审批单（API 详情）。
func (s *ApprovalSvc) Get(ctx context.Context, approvalID string) (*model.Approval, error) {
	return s.repos().Approvals.Get(ctx, approvalID)
}

// List 审批单列表（审批中心页，新→旧）：status 空=全部；返回过滤后的总数供分页。
// creator 非空时仅返回该提审人的单据（普通用户只见自己的审批面，admin 传空看全量）。
func (s *ApprovalSvc) List(ctx context.Context, status, creator string, limit, offset int) ([]model.Approval, int64, error) {
	// 批733：creator 参数即隔离事实源（生产面 handler ctx 已由 auth 中间件注入同值
	// ——双写同值无害；测试/CLI 无中间件时由参数补注）。参数空=admin 全量视角，
	// ctx 维持原样（中间件已 WithoutScope）。
	if creator != "" {
		ctx = tenant.NewContext(ctx, creator)
	}
	rows, err := s.repos().Approvals.List(ctx, status, creator, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.repos().Approvals.Count(ctx, status, creator)
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// ── 会话同类授权（批次五十一，对标 ZCode sessionRuleset 的 PG 形态）──

// GrantSessionSame 写「本会话同类方案不再确认」授权：同会话同 request_type 唯一
// （重复授予幂等保留首任操作者）。L4（delete 级）拒绝授予——alwaysAsk 语义，高危
// 操作任何宽松授予都不豁免（对标 ZCode askOptions.allowAlways:false）。
func (s *ApprovalSvc) GrantSessionSame(ctx context.Context, sessionID, requestType, approver string, riskLevel int) error {
	if riskLevel >= gapproval.RiskL4 {
		return ekiterrors.NewForbiddenError("L4 高危操作不支持会话同类授权（每次都须人工确认）")
	}
	if sessionID == "" || requestType == "" {
		return ekiterrors.NewBadRequestError("会话/方案类型不能为空")
	}
	return repo.CreateSessionGrant(ctx, s.db, &model.SessionGrant{
		SessionID: sessionID, GrantKey: requestType, Approver: approver,
		RiskLevel: riskLevel, CreatedAt: time.Now(),
	})
}

// GrantSessionAll 写「本会话全部放行」授权（批次八十一，通配 grant_key=*）：操作者
// 明示信任本会话后续一切非 L4 方案。L4 拒写（与同类授权同一红线）；判定侧
// llmRisk<4 才查通配，双保险。
func (s *ApprovalSvc) GrantSessionAll(ctx context.Context, sessionID, approver string, riskLevel int) error {
	if riskLevel >= gapproval.RiskL4 {
		return ekiterrors.NewForbiddenError("L4 高危操作不支持会话放行授权（每次都须人工确认）")
	}
	if sessionID == "" {
		return ekiterrors.NewBadRequestError("会话不能为空")
	}
	return repo.CreateSessionGrant(ctx, s.db, &model.SessionGrant{
		SessionID: sessionID, GrantKey: model.SessionGrantKeyAll, Approver: approver,
		RiskLevel: riskLevel, CreatedAt: time.Now(),
	})
}

// ── 上游哨兵 → 本仓错误信封（状态码/文案与收编前一致）──

func translateApprovalErr(err error) error {
	switch {
	case err == nil:
		return nil
	case ekiterrors.Is(err, gapproval.ErrBadDecision):
		return ekiterrors.NewBadRequestError("decision 非法（approved|rejected）")
	case ekiterrors.Is(err, gapproval.ErrInvalidInput):
		return ekiterrors.NewBadRequestError(strings.TrimPrefix(err.Error(), "approval: "))
	case ekiterrors.Is(err, gapproval.ErrSeparateApprover):
		return ekiterrors.NewForbiddenError("审批分离：提审人不得批准自己的方案，请由其他操作者决策")
	case ekiterrors.Is(err, gapproval.ErrExpired):
		return ekiterrors.NewConflictError("审批单已超时过期（deny by default），不可批准；可重新发起方案")
	case ekiterrors.Is(err, gapproval.ErrL4Phrase):
		return ekiterrors.NewBadRequestError("L4 高危变更需二次确认：请携带确认短语（见审批详情）再次提交")
	case ekiterrors.Is(err, gapproval.ErrL4System):
		return ekiterrors.NewConflictError("L4 高危变更不允许策略代批（须人工双确认）")
	}
	return err
}

// ── 存储适配（bq_approval 的 CAS 迁移）──

type approvalStore struct {
	db    *gorm.DB
	store *repo.Store
}

func (st approvalStore) Create(ctx context.Context, r *gapproval.Request) error {
	return st.store.Approvals.Create(ctx, toModelApproval(r))
}

func (st approvalStore) Get(ctx context.Context, approvalID string) (*gapproval.Request, error) {
	row, err := st.store.Approvals.Get(ctx, approvalID) // 未命中=repo 的 404 业务错误（信封原样上抛）
	if err != nil {
		return nil, err
	}
	return fromModelApproval(row), nil
}

func (st approvalStore) Decide(ctx context.Context, approvalID string, decision gapproval.Status, by, note, tokenHash string, _ time.Time) (bool, error) {
	// now 参数不用：repo 用数据库侧 time.Now()（同一进程，时钟无差）。
	return st.store.Approvals.Decide(ctx, approvalID, string(decision), by, note, tokenHash)
}

func (st approvalStore) MarkL4First(ctx context.Context, approvalID string, at time.Time) (bool, error) {
	res := st.db.WithContext(ctx).Model(&model.Approval{}).
		Where("approval_id = ? AND status = ? AND l4_first_at IS NULL", approvalID, model.ApprovalPending).
		Update("l4_first_at", at)
	return res.RowsAffected > 0, res.Error
}

func (st approvalStore) Expire(ctx context.Context, approvalID string) (bool, error) {
	return st.store.Approvals.Expire(ctx, approvalID)
}

func (st approvalStore) ExpireDue(ctx context.Context, now time.Time) ([]string, error) {
	return st.store.Approvals.ExpireDue(ctx, now)
}

func (st approvalStore) Cancel(ctx context.Context, approvalID, by, note string, _ time.Time) (bool, error) {
	return st.store.Approvals.CancelPending(ctx, approvalID, by, note)
}

func (st approvalStore) ConsumeToken(ctx context.Context, approvalID, tokenHash string) (bool, error) {
	return st.store.Approvals.ConsumeToken(ctx, approvalID, tokenHash)
}

func (st approvalStore) ExistsPlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return st.store.Approvals.ExistsPlanHash(ctx, caseID, planHash)
}

func toModelApproval(r *gapproval.Request) *model.Approval {
	return &model.Approval{
		ApprovalID: r.ApprovalID, CaseID: r.CaseID, SessionID: r.SessionID, StepID: r.StepID,
		PlanReport: r.PlanReport, PlanHash: r.PlanHash, RequestType: r.RequestType,
		RiskLevel: r.RiskLevel, LLMRiskAssessment: r.LLMRiskAssessment,
		Status: string(r.Status), DecideTokenHash: r.DecideTokenHash,
		L4FirstAt: r.L4FirstAt, TokenUsedAt: r.TokenUsedAt,
		DecidedBy: r.DecidedBy, CreatedBy: r.CreatedBy, DecisionNote: r.DecisionNote,
		ExpiresAt: r.ExpiresAt, DecidedAt: r.DecidedAt, CreatedAt: r.CreatedAt,
	}
}

func fromModelApproval(r *model.Approval) *gapproval.Request {
	return &gapproval.Request{
		ApprovalID: r.ApprovalID, CaseID: r.CaseID, SessionID: r.SessionID, StepID: r.StepID,
		PlanReport: r.PlanReport, PlanHash: r.PlanHash, RequestType: r.RequestType,
		RiskLevel: r.RiskLevel, LLMRiskAssessment: r.LLMRiskAssessment,
		Status: gapproval.Status(r.Status), DecideTokenHash: r.DecideTokenHash,
		L4FirstAt: r.L4FirstAt, TokenUsedAt: r.TokenUsedAt,
		DecidedBy: r.DecidedBy, CreatedBy: r.CreatedBy, DecisionNote: r.DecisionNote,
		ExpiresAt: r.ExpiresAt, DecidedAt: r.DecidedAt, CreatedAt: r.CreatedAt,
	}
}

// ── 事件出口（决策/过期/取消 → 本仓事件面 + IM 结果卡 + 审计留痕）──

// approvalPublisher 上游 Publisher 实现：状态迁移落定后的宿主侧三连（settle 语义）。
//
// 上游 Event 只带最小事实，卡片与事件载荷要整行 ⇒ 按 approval_id 重读一次（主键读）。
// 事件等级/载荷键与收编前逐字一致：决策 info、取消/过期 warn；system_policy 代批的
// policy_reason 从 Note 前缀还原（上游约定 Note="策略代批: <reason>"）。
type approvalPublisher struct{ s *ApprovalSvc }

func (p approvalPublisher) Publish(ev gapproval.Event) {
	s := p.s
	a, err := s.repos().Approvals.Get(context.Background(), ev.ApprovalID)
	if err != nil {
		return
	}
	switch ev.Type {
	case gapproval.EventExpired:
		s.emit(a, a.StepID, eventbus.EventApprovalExpired, "warn",
			map[string]any{"approval_id": ev.ApprovalID, "policy": "超时未批一律不执行"})
	case gapproval.EventDecided:
		level := "info"
		payload := map[string]any{"approval_id": ev.ApprovalID, "status": string(ev.Status), "by": ev.DecidedBy}
		if ev.Status == gapproval.StatusCancelled {
			level = "warn"
		}
		if ev.DecidedBy == gapproval.SystemDecider {
			payload["policy_reason"] = strings.TrimPrefix(ev.Note, "策略代批: ")
		}
		s.emit(a, a.StepID, eventbus.EventApprovalDecided, level, payload)
	}
	// N-1 结果卡：决策/取消/过期统一推送（superseded 由 Notifier 内部按状态分支）。
	if err := s.notifier.ApprovalDecided(a, string(ev.Status), ev.DecidedBy); err != nil {
		logging.For("approval").Warnf("审批结果卡未送达: approval=%s status=%s err=%v", a.ApprovalID, ev.Status, err)
	}
	// 审计留痕（批次二百六十六）：决策/超时/取消的唯一收口点，一处埋点全覆盖。
	// 终态在 detail.status，决策人在 actor（超时=system/空）。
	s.audit.Record(audit.AuditEntry{
		Actor: ev.DecidedBy, Action: audit.AuditApprovalSettle,
		ResourceType: "approval", ResourceID: ev.ApprovalID,
		Detail: map[string]any{
			"status": string(ev.Status), "event": ev.Type, "session_id": a.SessionID,
			"case_id": a.CaseID, "risk_level": a.RiskLevel, "note": a.DecisionNote,
		},
	})
}
