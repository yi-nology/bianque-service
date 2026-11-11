// Package service 业务逻辑层：审批闸门（PHASE1_PLAN §5）与会话管理。
package approval

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ApprovalSvc 审批闸门（实现 scheduler.ApprovalGate）。
// 安全语义（§5.2）：token 明文只在 approve 内部生成与引擎内存中传递；库存 sha256 哈希；
// ConsumeToken 一次性核销；超时 deny by default。
type ApprovalSvc struct {
	db       *gorm.DB
	bus      *eventbus.Bus
	timeout  time.Duration
	secret   []byte           // HMAC 密钥（执行凭据签发/校验）
	notifier *common.Notifier // IM 推送（WP-N1；可 nil=不推送）
	fast     *fastTrack       // 快速通道（可 nil=关闭，Phase② 语义）

	mu      sync.Mutex
	waiters map[string][]chan struct{} // 决策唤醒
	timers  map[string]*time.Timer     // 超时撤销任务（决策后 Stop，不再空转到期）

	// requireSeparate 审批人≠提审人强制分离（approval.require_separate_approver，默认关）：
	// 开启后 approve 决策的 operator 不得等于提审人（会话创建者）；reject 恒允许。
	requireSeparate bool

	// askTimeout ask_user 提问卡挂起窗口（批次二百五十一，conf approval.ask_user_timeout；
	// 缺省 5m）。比审批窗短是硬约束：轮内等待受单轮预算钳制，超窗专家按声明假设继续，
	// 预算不挂。
	askTimeout time.Duration

	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=no-op）。审批决策留痕
	// 此前只进 bq_event（会被保留清扫）——长期审计面要求决策记录不可清扫。
	audit *audit.AuditSvc
}

// SetAudit 注入审计面（run.go 装配）。
func (s *ApprovalSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// fastTrack 快速通道（WP-N1）：风险 ≤ maxRisk 的审批单改走短超时档。
// 只改超时档，不改决策语义——超时仍 deny by default（红线不回退）。
type fastTrack struct {
	timeout time.Duration
	maxRisk int
}

// l4Phrase L4 双确认短语格式（签名校验语义）：确认执行 <request_type>。
func l4Phrase(requestType string) string { return "确认执行 " + requestType }

// SetRequireSeparateApprover 注入审批人≠提审人开关（conf approval.require_separate_approver；
// setter 而非构造参数——NewApprovalSvc 已有多处装配/测试调用点）。
func (s *ApprovalSvc) SetRequireSeparateApprover(v bool) { s.requireSeparate = v }

// RequireSeparateApprover 读审批分离闸当前状态（只读快照）。给 handler 用：
// 分离闸开启且提审人本人尝试决策时，决策面会拒（提审人不得自批），而普通操作者
// 又无权决策他人提审的审批单 ⇒ 该单在本档位下无人可批；错误文案需要据此指出
// 「须由管理员决策」这条出路，而不是含糊的「请由其他操作者决策」。
func (s *ApprovalSvc) RequireSeparateApprover() bool { return s.requireSeparate }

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
		s.timeout = d
	}
}

// Timeout 读回缝（与 SetTimeout 对偶）：治理热更断言与诊断面读生效值。
func (s *ApprovalSvc) Timeout() time.Duration { return s.timeout }

// FastTrackParams 读回缝（与 SetFastTrack 对偶）：快速档关闭时返回 0,0。
func (s *ApprovalSvc) FastTrackParams() (timeout time.Duration, maxRisk int) {
	if s.fast == nil {
		return 0, 0
	}
	return s.fast.timeout, s.fast.maxRisk
}

// SetAskTimeout 配 ask_user 提问卡窗口（批次二百五十一；conf approval.ask_user_timeout；
// ≤0 视为未配置，落缺省 5m——与 SetTimeout 同纪律，逐单创建时读）。
func (s *ApprovalSvc) SetAskTimeout(d time.Duration) {
	if d > 0 {
		s.askTimeout = d
	}
}

// askWindow 提问卡实际窗口（未配置回落 5m）。
func (s *ApprovalSvc) askWindow() time.Duration {
	if s.askTimeout > 0 {
		return s.askTimeout
	}
	return 5 * time.Minute
}

// SetFastTrack 运行时改快速通道（settings 页热更新；enabled=false 摘除，逐单创建时读）。
func (s *ApprovalSvc) SetFastTrack(enabled bool, fastTimeout time.Duration, maxRisk int) {
	if !enabled {
		s.fast = nil
		return
	}
	if fastTimeout <= 0 {
		fastTimeout = 5 * time.Minute
	}
	if maxRisk <= 0 {
		maxRisk = 1
	}
	s.fast = &fastTrack{timeout: fastTimeout, maxRisk: maxRisk}
}

// NewApprovalSvc 构造。
func NewApprovalSvc(db *gorm.DB, bus *eventbus.Bus, timeout time.Duration, secret string) *ApprovalSvc {
	if secret == "" {
		// 未配置时每次启动随机——重启后未消费凭据校验必然失败（deny by default，安全默认）
		secret = common.RandToken()
	}
	return &ApprovalSvc{
		db: db, bus: bus, timeout: timeout, secret: []byte(secret),
		waiters: map[string][]chan struct{}{},
		timers:  map[string]*time.Timer{},
	}
}

// WithNotifier 挂 IM 推送（WP-N1）。
func (s *ApprovalSvc) WithNotifier(n *common.Notifier) *ApprovalSvc { s.notifier = n; return s }

// WithFastTrack 启用快速通道：risk≤maxRisk 走 fastTimeout 档（WP-N2；缺省 maxRisk=1 仅 LOW）。
func (s *ApprovalSvc) WithFastTrack(fastTimeout time.Duration, maxRisk int) *ApprovalSvc {
	if fastTimeout <= 0 {
		fastTimeout = 5 * time.Minute
	}
	if maxRisk <= 0 {
		maxRisk = 1
	}
	s.fast = &fastTrack{timeout: fastTimeout, maxRisk: maxRisk}
	return s
}

// sha256Hex 委托 oekit/pkg/encoding（本仓自写的那份与上游逐字同形）。
func sha256Hex(s string) string {
	return encoding.Sha256(s)
}

// signToken HMAC 确定性执行凭据：可由审批行字段无状态复验（Phase③ 多副本共享 secret 即跨副本有效）。
func (s *ApprovalSvc) signToken(a *model.Approval) string {
	payload := fmt.Sprintf("%s|%s|%s|%d", a.ApprovalID, a.CaseID, a.PlanHash, a.ExpiresAt.Unix())
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// emit 审批侧事件出口：委托 PublishEvent 唯一出口（脱敏→落库拿游标 ID→广播；落库
// 失败静默降级——审批闸门的主语义不受审计广播失败影响）。
func (s *ApprovalSvc) emit(a *model.Approval, stepID uint64, typ, level string, payload map[string]any) {
	common.PublishEvent(s.db, s.bus, a.SessionID, a.CaseID, &stepID, typ, level, payload, nil)
}

// Submit 创建审批单（pending + expires_at）并注册超时撤销任务。
// riskLevel 由调度器传入（llm 评估与引擎基准合成后的终值，只升不降）。
func (s *ApprovalSvc) Submit(ctx context.Context, sess *model.Session, step *model.CaseStep, plan *protocol.Report, riskLevel int, llmAssessment json.RawMessage) (string, error) {
	now := time.Now()
	// 审批分离闸（require_separate_approver）**提审即早失败**：候选决策人集合为空
	// ⇒ 这张单永远批不了（提审人本人被决策面拒、其余 admin 不存在）⇒ 在提审的
	// 这一刻就拒，而不是让会话在审批窗里空转到超时（deny by default）——
	// **沉默的失败最贵**：用户只会看到「一直转圈」，不会知道是自己这边没人可批。
	//
	// 机器身份会话（automation:/alerts:/im 等）不受本闸约束：其决策由 system_policy
	// 代批承担（决策面比对的是「决策者 vs 提审人」，机器代批两者不等）⇒ 不在此拒。
	if s.requireSeparate && sess.Creator != "" && !model.IsMachineCreator(sess.Creator) {
		deciders, derr := s.separationDeciders(ctx, sess.Creator)
		if derr != nil {
			return "", derr
		}
		if len(deciders) == 0 {
			return "", ekiterrors.NewBadRequestError("审批分离已开启，但当前部署没有可用的第二审批人（需至少一名未停用的管理员，且不能是提审人本人）——该方案无人可批，请先补管理员或关闭 approval.require_separate_approver")
		}
	}
	// 快速通道（N-2）：低风险走短超时档；关闭时全部用默认档（Phase② 语义）。
	timeout := s.timeout
	if s.fast != nil && riskLevel <= s.fast.maxRisk {
		timeout = s.fast.timeout
	}
	planJSON := repo.MustPayload(plan)
	// approval_id 含随机后缀：驳回重提是新审批单（同 id 会让状态更新串单）。
	a := &model.Approval{
		ApprovalID:  fmt.Sprintf("appr-%s-%s", sess.CaseID, common.RandHex(4)),
		CaseID:      sess.CaseID,
		SessionID:   sess.SessionID,
		StepID:      step.ID,
		PlanReport:  planJSON,
		PlanHash:    sha256Hex(string(planJSON)),
		RequestType: plan.RequestType,
		RiskLevel:   riskLevel, // 已合成终值（engine 基准 vs change-control LLM 评估取大）
		LLMRiskAssessment: func() json.RawMessage {
			if len(llmAssessment) > 0 {
				return llmAssessment
			}
			return json.RawMessage("{}")
		}(),
		Status:    model.ApprovalPending,
		ExpiresAt: now.Add(timeout),
		CreatedAt: now,
		CreatedBy: sess.Creator, // 提审人（审批分离比对基准；空=鉴权关闭期无身份，分离不生效）
	}
	if err := repo.CreateApproval(ctx, s.db, a); err != nil {
		return "", err
	}
	// 超时撤销任务：登记后可 Stop（决策后不再空转到期）；Phase① 单实例 AfterFunc + 惰性扫描
	// 双保险；Phase③ 换 timertask RedisBackend。
	timer := time.AfterFunc(timeout, func() { s.expireOne(context.Background(), a.ApprovalID) })
	s.mu.Lock()
	s.timers[a.ApprovalID] = timer
	s.mu.Unlock()
	s.notifier.ApprovalRequested(a) // N-1：卡片推送（fire-and-forget）
	return a.ApprovalID, nil
}

// AskUserSubmit 创建 ask_user 提问卡行（批次二百五十一，实现 scheduler.ApprovalGate
// 扩法）：与 Submit 同管道——sweep/AwaitDecision/deny-by-default/决策事件全复用，
// 三点分族差异：① RequestType=ask_user 且 CreatedBy 恒空（提审=引擎自身，无自提自批
// 面，审批分离天然不触；回答≠高危变更批准，决策权=会话属主或 admin，handler 分支收口）；
// ② 窗口用 askWindow（5m 量级，短于审批窗——轮内等待受单轮预算钳制）；③ 本期不推
// IM 卡（选项形态无通道适配，payload.text_render 纯文本预留后续批次消费）。
// PlanReport 存提问载荷 JSON（question/options/assumption/text_render），前端
// ApprovalView.plan_report 字符串直读渲染 QuestionCard。
func (s *ApprovalSvc) AskUserSubmit(ctx context.Context, sess *model.Session, stepID uint64, question string, options []string, assumption string) (string, error) {
	now := time.Now()
	window := s.askWindow()
	payload := map[string]any{
		"kind":        model.RequestTypeAskUser,
		"question":    question,
		"options":     options,
		"assumption":  assumption,
		"text_render": renderAskUserText(question, options),
	}
	planJSON := repo.MustPayload(payload)
	a := &model.Approval{
		ApprovalID:        fmt.Sprintf("ask-%s-%s", sess.CaseID, common.RandHex(4)),
		CaseID:            sess.CaseID,
		SessionID:         sess.SessionID,
		StepID:            stepID,
		PlanReport:        planJSON,
		PlanHash:          sha256Hex(string(planJSON)),
		RequestType:       model.RequestTypeAskUser,
		RiskLevel:         1, // 提问无变更风险；<4 恒不触 L4 双确认/代批红线
		LLMRiskAssessment: json.RawMessage("{}"),
		Status:            model.ApprovalPending,
		ExpiresAt:         now.Add(window),
		CreatedAt:         now,
	}
	if err := repo.CreateApproval(ctx, s.db, a); err != nil {
		return "", err
	}
	timer := time.AfterFunc(window, func() { s.expireOne(context.Background(), a.ApprovalID) })
	s.mu.Lock()
	s.timers[a.ApprovalID] = timer
	s.mu.Unlock()
	s.notifier.ApprovalRequested(a) // 提问卡推送（批次二百五十六，Notifier 分族 ask_user 形态；url 空=空操作）
	return a.ApprovalID, nil
}

// renderAskUserText text_render IM 预留纯文本形态（批次二百五十一）：问题+编号选项，
// 后续通道批消费时无需再解载荷结构。
func renderAskUserText(question string, options []string) string {
	var sb strings.Builder
	sb.WriteString(question)
	for i, o := range options {
		fmt.Fprintf(&sb, "\n%d. %s", i+1, o)
	}
	return sb.String()
}

// stopTimer 决策/过期后撤销超时任务。
func (s *ApprovalSvc) stopTimer(approvalID string) {
	s.mu.Lock()
	if t, ok := s.timers[approvalID]; ok {
		t.Stop()
		delete(s.timers, approvalID)
	}
	s.mu.Unlock()
}

// validateDecision 决策合法性（Decide/DecideSystem 共用）：仅 approved|rejected。
func validateDecision(decision string) error {
	if decision != model.ApprovalApproved && decision != model.ApprovalRejected {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("decision 非法: %q（approved|rejected）", decision))
	}
	return nil
}

// rejectExpired deny-by-default 红线（Decide/DecideSystem 共用）：过期单不得批准——
// 超时撤销定时器重启即丢、Sweep 周期有窗口，期间 pending 行仍在，若放行 approve 就是
// "策略上应被超时拒绝的变更照常执行"。顺手把行收敛成 expired（补事件/唤醒 waiter），
// reject 是安全方向恒允许。action 仅区分错误文案（批准/代批）。
func (s *ApprovalSvc) rejectExpired(ctx context.Context, approvalID, action string) error {
	s.expireOne(ctx, approvalID)
	return ekiterrors.NewConflictError("审批单已超时过期（deny by default），不可" + action)
}

// mintTokenHash approve 方向的一次性执行凭据哈希：HMAC 确定性签名后取 SHA-256（明文
// token 不落库，多副本凭审批行字段即可复验推导）。
func (s *ApprovalSvc) mintTokenHash(a *model.Approval) string {
	return sha256Hex(s.signToken(a))
}

// settle 决策落定收尾四连（Decide/DecideSystem/CancelPending/expireOne 共用）：
// 停超时定时器 → 重读审批行 → 决策事件 + N-1 推送 → 唤醒 waiter。重读用 detached
// 上下文：决策已落库，事件/推送不得因请求 ctx 取消而丢。
func (s *ApprovalSvc) settle(approvalID, typ, level string, payload map[string]any, status, by string) {
	s.stopTimer(approvalID)
	if a, err := repo.GetApproval(context.Background(), s.db, approvalID); err == nil {
		s.emit(a, a.StepID, typ, level, payload)
		if err := s.notifier.ApprovalDecided(a, status, by); err != nil {
			// 结果卡未进入可靠面（入队失败且回落直推也失败）：决策已生效，卡片无补推
			// 通道可走，只能留痕（批次五百三十四）。
			log.Printf("[WARN] 审批结果卡未送达: approval=%s status=%s err=%v", a.ApprovalID, status, err)
		}
		// 审计留痕（批次二百六十六）：settle 是决策/超时/取消的唯一收口点，一处
		// 埋点全覆盖。终态在 detail.status，决策人在 actor（超时=system/空）。
		s.audit.Record(audit.AuditEntry{
			Actor: by, Action: audit.AuditApprovalSettle,
			ResourceType: "approval", ResourceID: approvalID,
			Detail: map[string]any{
				"status": status, "event": typ, "session_id": a.SessionID,
				"case_id": a.CaseID, "risk_level": a.RiskLevel, "note": a.DecisionNote,
			},
		})
	}
	s.notify(approvalID)
}

// ExpiredFor deny-by-default 红线判定（Decide/DecideSystem 同一谓词，此前两处各写一遍
// 同款条件）：仅约束 approve 方向——reject 是 deny 方向恒允许（红线论证见 rejectExpired）。
func ExpiredFor(a *model.Approval, decision string) bool {
	return decision == model.ApprovalApproved && !a.ExpiresAt.After(time.Now())
}

// commitDecision 守卫全通过后的落定尾（CAS 条件 UPDATE → settle 收尾，两决策入口共用）：
// !ok = 竞态失败（他方已决策/已过期）→ 调用方按 409/回退人工审批路径处理。守卫差异
// （审批分离/L4 双确认/L4 永不代批）留在各入口守卫段——L4 首次确认有「非终态提前
// 成功」路径，硬套责任链会把红线埋进调度器，故只收「落库+留痕+唤醒」不变式。
func (s *ApprovalSvc) commitDecision(ctx context.Context, approvalID, decision, by, note, tokenHash string, payload map[string]any) (bool, error) {
	ok, err := repo.DecideApproval(ctx, s.db, approvalID, decision, by, note, tokenHash)
	if err != nil || !ok {
		return ok, err
	}
	s.settle(approvalID, eventbus.EventApprovalDecided, "info", payload, decision, by)
	return true, nil
}

// Decide 审批决策（API 入口）：仅 pending 可迁移（条件 UPDATE，§5.3）；
// approve 时签发一次性执行 token（明文仅入引擎内存）。
func (s *ApprovalSvc) Decide(ctx context.Context, approvalID, decision, by, note, confirmPhrase string) (bool, error) {
	if err := validateDecision(decision); err != nil {
		return false, err
	}
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return false, err
	}
	// 审批人≠提审人分离（require_separate_approver）：只约束 approve 方向——提审人自己
	// 批准自己的高危变更正是要堵的洞；reject 是 deny 方向恒允许。提审人无身份（鉴权
	// 关闭期 CreatedBy 空）或决策者匿名时不生效。
	if decision == model.ApprovalApproved && s.requireSeparate && a.CreatedBy != "" && by == a.CreatedBy {
		return false, ekiterrors.NewForbiddenError("审批分离：提审人（" + a.CreatedBy + "）不得批准自己的方案，请由其他操作者决策")
	}
	// deny by default 红线见 rejectExpired（谓词单源 ExpiredFor）。
	if ExpiredFor(a, decision) {
		return false, s.rejectExpired(ctx, approvalID, "批准；可重新发起方案")
	}
	tokenHash := ""
	if decision == model.ApprovalApproved {
		// L4 双确认：首次批准只记 L4FirstAt 并保持 pending，等待携带正确短语的第二次批准。
		// 短语本身经审批详情公开（前端按 request_type 自拼），错误提示不得回显正确短语——
		// 否则自动重试读到答案回填，双确认对任何脚本退化为形同虚设。
		if a.RiskLevel >= 4 {
			if a.L4FirstAt == nil {
				if confirmPhrase != l4Phrase(a.RequestType) {
					return false, ekiterrors.NewBadRequestError("L4 高危变更需二次确认：请携带确认短语（见审批详情）再次提交")
				}
				if uerr := s.db.WithContext(ctx).Model(&model.Approval{}).
					Where("approval_id = ? AND status = ? AND l4_first_at IS NULL", approvalID, model.ApprovalPending).
					Update("l4_first_at", time.Now()).Error; uerr != nil {
					return false, uerr
				}
				s.notify(approvalID)
				return true, nil // 首次确认受理（非终态）
			}
			// 已有首次确认：第二次批准必须精确携带确认短语（错误短语一律拒绝）。
			if confirmPhrase != l4Phrase(a.RequestType) {
				return false, ekiterrors.NewBadRequestError("L4 高危变更二次确认短语不匹配")
			}
		}
		tokenHash = s.mintTokenHash(a)
	}
	return s.commitDecision(ctx, approvalID, decision, by, note, tokenHash,
		map[string]any{"approval_id": approvalID, "status": decision, "by": by})
}

// DecideSystem 操作审计门的策略代批（spec 2026-09-14-policy-modes-audit-gate-design §5
// 插点一）：auto/full 模式矩阵放行的审批单由策略决策而非人——审批单/事件/token 与人工
// 决策同一语义，仅 decided_by=system_policy（审计完整性零降级）。L4 永不代批（矩阵阈值
// 上限 3，此处防御性再拦一道）；过期单不得批准（与 Decide 同一 deny-by-default 红线）。
func (s *ApprovalSvc) DecideSystem(ctx context.Context, approvalID, decision, reason string) (bool, error) {
	if err := validateDecision(decision); err != nil {
		return false, err
	}
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return false, err
	}
	if a.RiskLevel >= 4 {
		return false, ekiterrors.NewConflictError("L4 高危变更不允许策略代批（须人工双确认）")
	}
	if ExpiredFor(a, decision) {
		return false, s.rejectExpired(ctx, approvalID, "代批")
	}
	tokenHash := ""
	if decision == model.ApprovalApproved {
		tokenHash = s.mintTokenHash(a)
	}
	return s.commitDecision(ctx, approvalID, decision, "system_policy", "策略代批: "+reason, tokenHash,
		map[string]any{"approval_id": approvalID, "status": decision, "by": "system_policy", "policy_reason": reason})
}

// CancelPending 用户取消待批审批单（会话取消 API 的 waiting_approval 分支）。
func (s *ApprovalSvc) CancelPending(ctx context.Context, approvalID, by, note string) (bool, error) {
	ok, err := repo.CancelPendingApproval(ctx, s.db, approvalID, by, note)
	if err != nil || !ok {
		return ok, err
	}
	s.settle(approvalID, eventbus.EventApprovalDecided, "warn",
		map[string]any{"approval_id": approvalID, "status": model.ApprovalCancelled, "by": by},
		model.ApprovalCancelled, by)
	return true, nil
}

// AwaitDecision 阻塞等待决策（轮询 + 通知双通道；惰性超时撤销兜底）。
func (s *ApprovalSvc) AwaitDecision(ctx context.Context, approvalID string) (status, token, note string, err error) {
	ch := s.subscribe(approvalID)
	defer s.unsubscribe(approvalID, ch)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		a, err := repo.GetApproval(ctx, s.db, approvalID)
		if err != nil {
			return "", "", "", err
		}
		if a.Status == model.ApprovalPending && !a.ExpiresAt.After(time.Now()) {
			s.expireOne(ctx, approvalID)
			continue
		}
		if a.Status != model.ApprovalPending {
			// token 由审批行字段 HMAC 确定性推导——跨副本可用（不依赖 Decide 所在副本内存）。
			token := ""
			if a.Status == model.ApprovalApproved {
				token = s.signToken(a)
			}
			return a.Status, token, a.DecisionNote, nil
		}
		select {
		case <-ctx.Done():
			return "", "", "", ctx.Err()
		case <-ticker.C:
		case <-ch:
		}
	}
}

// ConsumeToken 一次性核销执行凭据：先 HMAC 无状态复验，再 DB 一次性核销。
func (s *ApprovalSvc) ConsumeToken(ctx context.Context, approvalID, token string) (bool, error) {
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return false, err
	}
	if a.Status != model.ApprovalApproved || !hmac.Equal([]byte(token), []byte(s.signToken(a))) {
		return false, nil
	}
	return repo.ConsumeToken(ctx, s.db, approvalID, sha256Hex(token))
}

// HasSamePlanHash 防驳回后原样重提。
func (s *ApprovalSvc) HasSamePlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return repo.ExistsPlanHash(ctx, s.db, caseID, planHash)
}

// SweepExpired 周期扫描到期待批单（与会话级 AfterFunc 双保险；可测试注入短周期）。
func (s *ApprovalSvc) SweepExpired(ctx context.Context) {
	ids, err := repo.ExpireDueApprovals(ctx, s.db, time.Now())
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("[approval] 到期审批扫描失败（本周期跳过）: %v", err)
		}
		return
	}
	for _, id := range ids {
		s.expireOne(ctx, id)
	}
}

// approvalRemindAfter 审批单创建后仍未决策多久补推一次卡片：丢帧兜底与未决催办二合一
// （实时 fire-and-forget 推送在进程崩溃/webhook 抖动窗口会静默丢失，send 失败仅日志
// 不重试；审批人漏看则直到超时 deny 才有下一张卡）。缺省超时 30min 的 1/3 位点，每单
// 至多两卡（创建实时卡 + 本补推卡）。
const approvalRemindAfter = 10 * time.Minute

// SweepUnnotifiedRequests 审批创建卡片的扫描兜底+未决催办（批次二百一十四）：对「创建
// 事件未落推送标记」的审批单，pending 且已过 approvalRemindAfter 的补推一次；已决策/
// 过期/取消的不推（结果卡由 settle 实时路径负责）只落标记收敛扫描集。标记在推送调用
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
				log.Printf("[WARN] 审批创建事件指向的审批单已不存在（落标记收敛扫描集，不再催办）: approval=%s event=%d err=%v",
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
				log.Printf("[WARN] 审批催办卡未送达（不落标记，下轮重试）: approval=%s err=%v", a.ApprovalID, err)
				break
			}
			n++
		}
		_ = repo.MarkEventNotified(ctx, s.db, ev.ID, now)
	}
	return n
}

func (s *ApprovalSvc) expireOne(ctx context.Context, approvalID string) {
	ok, err := repo.ExpireApproval(ctx, s.db, approvalID)
	if err != nil || !ok {
		return
	}
	s.settle(approvalID, eventbus.EventApprovalExpired, "warn",
		map[string]any{"approval_id": approvalID, "policy": "超时未批一律不执行"},
		model.ApprovalExpired, "system") // N-1：超时结果推送
}

func (s *ApprovalSvc) subscribe(approvalID string) chan struct{} {
	ch := make(chan struct{})
	s.mu.Lock()
	s.waiters[approvalID] = append(s.waiters[approvalID], ch)
	s.mu.Unlock()
	return ch
}

func (s *ApprovalSvc) unsubscribe(approvalID string, ch chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.waiters[approvalID]
	for i, c := range list {
		if c == ch {
			s.waiters[approvalID] = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(s.waiters[approvalID]) == 0 {
		delete(s.waiters, approvalID)
	}
}

func (s *ApprovalSvc) notify(approvalID string) {
	s.mu.Lock()
	list := s.waiters[approvalID]
	delete(s.waiters, approvalID)
	s.mu.Unlock()
	for _, ch := range list {
		close(ch)
	}
}

// Get 读取审批单（API 详情）。
func (s *ApprovalSvc) Get(ctx context.Context, approvalID string) (*model.Approval, error) {
	return repo.GetApproval(ctx, s.db, approvalID)
}

// List 审批单列表（审批中心页，新→旧）：status 空=全部；返回过滤后的总数供分页。
// creator 非空时仅返回该提审人的单据（普通用户只见自己的审批面，admin 传空看全量）。
func (s *ApprovalSvc) List(ctx context.Context, status, creator string, limit, offset int) ([]model.Approval, int64, error) {
	rows, err := repo.ListApprovals(ctx, s.db, status, creator, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, err := repo.CountApprovals(ctx, s.db, status, creator)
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
	if riskLevel >= 4 {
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
	if riskLevel >= 4 {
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
