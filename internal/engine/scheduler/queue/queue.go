package queue

// 排队输入真队列消费面 + 自动续跑预算（spec 2026-09-21-conversation-uplift P1-1/P1-2/P1-4）。
// 队列数据面在 repo（bq_session_input 逐条记账）；本文件是调度器侧的消费/结算/预算判定。
// 注入准入在 service 层（校验 + 事件出口）；HandleTask 认领消费、收尾结算、续跑预算在此。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 排队输入子结构（god object 分解 · 第 7 簇：queue 7 方法）。
//
// 簇外依赖实测全集 = 5：d() / logf() / logWarn() / pub() / CancelCause()（其余
// QueuedInputs / AbandonQueue / watchOnce / BudgetState 全是簇内边）。
// InterruptedStepsNote 被 recoveryCore 反向消费，故宿主保留一个接口实现壳；
// WatchCancelRequests 是对外 API，宿主保留薄包装。
type Core interface {
	contract.PublisherAware
	// CancelCause 协作式取消（取消原因沿生命周期传播；队列簇据此撤掉在途的取消监听）。
	//
	// 为什么就地声明而不进契约包：只有队列簇消费它（恢复簇有自己的取消句柄表）——
	// **单消费者的能力面不是跨簇边界**，就该待在自己的簇里。
	CancelCause(sessionID string, cause error) bool
}

type InputQueue struct{ Core }

func New(c Core) *InputQueue { return &InputQueue{Core: c} }

// ── 宿主对外面：recoveryCore 反向消费 + 对外 API ─────────────────────────

// QueuedInputs 编排期间新排队的输入条目（收尾自动续跑判定用）——取代旧 pending_input
// 列读取。读失败按「无排队」判定会把排队消息伪装成不存在（成功收尾漏续跑）——留痕告警；
// 成功收尾段已用 detached ctx 调用，此处仅防御瞬时 DB 抖动。
func (q *InputQueue) QueuedInputs(ctx context.Context, sessionID string) []model.SessionInput {
	rows, err := repo.ListAdmittedInputs(ctx, q.Deps().DB, sessionID)
	if err != nil {
		q.LogWarn("QueuedInputs 回读失败 session=%s: %v（按无排队判定）", sessionID, err)
		return nil
	}
	return rows
}

// queuePreviewText 排队条目的预览串（结算/事件载荷用，逐条截断）。
func queuePreviewText(rows []model.SessionInput, each int) string {
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, textutil.TruncEllipsis(strings.TrimSpace(r.Content), each))
	}
	return strings.Join(parts, " ｜ ")
}

// AbandonQueue 失败/预算路径的排队明示结算（P1-2）：结算 admitted 条目并发
// queue_abandoned 事件——「不跑」要显性化，不悬挂（对标 ZCode「中断后队列不自动续跑」
// 的保守取向，但 ZCode 是静默保留，这里结算+事件，语义更强）。
func (q *InputQueue) AbandonQueue(ctx context.Context, db *gorm.DB, sess *model.Session, reason string) {
	rows := q.QueuedInputs(ctx, sess.SessionID)
	if len(rows) == 0 {
		return
	}
	n, err := repo.SettleSessionInputs(ctx, db, sess.SessionID, repo.InputDiscarded, reason)
	if err != nil {
		q.Logf("session=%s 排队结算失败 reason=%s: %v", sess.SessionID, reason, err)
		return
	}
	q.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventQueueAbandoned, "warn", map[string]any{
		"reason": reason, "count": n, "previews": queuePreviewText(rows, 80),
	})
}

// BudgetState 自动续跑预算判定（P1-4，无副作用——计数由调用方在迁移成功后累加）：
//   - MaxAutoContinues  < 0：禁用自动续跑（auto_continue_disabled）；
//   - MaxAutoContinues == 0：不限（零值=存量行为，tests 直构 Deps 免配）；
//   - MaxAutoContinues  > 0：已达上限（continuation_budget_exhausted）；
//   - SessionTokenBudget > 0：会话累计 token 达预算（token_budget_exhausted）。
func (q *InputQueue) BudgetState(sess *model.Session) (string, bool) {
	d := q.Deps()
	if d.MaxAutoContinues < 0 {
		return "auto_continue_disabled", false
	}
	if d.MaxAutoContinues > 0 && sess.AutoContinues >= d.MaxAutoContinues {
		return "continuation_budget_exhausted", false
	}
	if tok := d.SessionTokenBudget; tok > 0 && sess.PromptTokens+sess.CompletionTokens >= tok {
		return "token_budget_exhausted", false
	}
	return "", true
}

// budgetExhaustReasonText 预算收敛报告里的人话原因。
func budgetExhaustReasonText(reason string) string {
	switch reason {
	case "auto_continue_disabled":
		return "自动续跑已被配置禁用（scheduler.max_auto_continues 负值）"
	case "token_budget_exhausted":
		return "会话累计 token 已达预算（scheduler.session_token_budget）"
	default:
		return "自动续跑已达轮数上限（scheduler.max_auto_continues）"
	}
}

// settleReasonForBudget 预算尽时的排队结算原因。
func settleReasonForBudget(reason string) string {
	if reason == "auto_continue_disabled" {
		return repo.InputReasonBudgetDisabled
	}
	return repo.InputReasonSessionFailed
}

// FinalizeBudgetExhausted 预算尽的收敛（P1-4）：本轮产物保留落报告 + succeeded 终态 +
// needs_review 标记（结果可信但用户排队输入未被消费，须人工跟进）+ 排队明示结算。
func (q *InputQueue) FinalizeBudgetExhausted(ctx context.Context, db *gorm.DB, sess *model.Session,
	final *protocol.Report, reason string) (string, error) {
	rows := q.QueuedInputs(ctx, sess.SessionID)
	report := "## 会话已收敛（自动续跑预算尽）\n\n" + budgetExhaustReasonText(reason) +
		"。本轮产物如下；排队输入未继续消费（" + queuePreviewText(rows, 80) + "），请人工复核后续跑或重新发起。\n\n---\n\n"
	if final != nil {
		report += protocol.Render(final)
	}
	// 协议投影（批次一百四十一，巧合变契约）：final 在手时终态是 succeeded，机器面
	// 应拿到本轮产物报告——文案头只属于 Markdown 用户面；final 为空（降级占位）按
	// 文案轮清投影。
	var finalJSON *string
	if final != nil {
		if raw, merr := json.Marshal(final); merr == nil {
			s := string(raw)
			finalJSON = &s
		} else {
			q.Logf("session=%s 预算收敛协议 JSON 序列化失败（本轮回退纯 Markdown）: %v", sess.SessionID, merr)
		}
	}
	_ = repo.SetSessionFinal(ctx, db, sess.SessionID, report, finalJSON)
	// 双起点收敛写（running / waiting_approval，批次五百四十四）：挂起期迁移写丢失
	// 时会话会滞留在 waiting_approval，只认 running 起点的终态写会零行 ⇒ 会话永不入终态。
	from, ok, ferr := repo.ConvergeSessionStatus(ctx, db, sess.SessionID, model.SessionSucceeded,
		model.SessionRunning, model.SessionWaitingApproval, model.SessionPaused)
	if ferr != nil {
		q.Logf("session=%s 预算收敛终态落库失败: %v", sess.SessionID, ferr)
		metrics.ObserveSessionStatusWriteFailure(from, model.SessionSucceeded)
	}
	if from == model.SessionWaitingApproval {
		q.LogWarn("session=%s 预算收敛经修复路径从滞留等待审批态落终态（挂起期状态迁移写丢失）", sess.SessionID)
		metrics.ObserveSessionStalledWaitConverged(model.SessionSucceeded)
	}
	if ok {
		// 终态落库成功 ⇒ 结算滞留环节行（与 finalize 面同款纪律，批次五百四十五）：
		// 预算尽的收敛也是一条真终态路径，未竟环节不能因「预算尽」而永久滞留。
		if n, serr := repo.SettleOrphanSteps(ctx, db, sess.SessionID, "会话已按 succeeded 收敛（预算尽）：未竟环节随会话终态收 failed"); serr != nil {
			q.Logf("session=%s 预算收敛滞留环节结算失败: %v", sess.SessionID, serr)
			metrics.ObserveSessionOrphanStepsSettleFailed()
		} else if n > 0 {
			q.LogWarn("session=%s 预算收敛结算滞留环节 %d 行（未竟环节随终态收口）", sess.SessionID, n)
			metrics.ObserveSessionOrphanStepsSettled(model.SessionSucceeded, n)
		}
		_ = repo.MarkSessionNeedsReview(ctx, db, sess.SessionID)
		q.AbandonQueue(ctx, db, sess, settleReasonForBudget(reason))
		q.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn", map[string]any{
			"status": model.SessionSucceeded, "needs_review": true,
			"budget_exhausted": reason, "queued": len(rows),
		})
		return model.SessionSucceeded, nil
	}
	// 0 行 = 收尾窗口内被他路收敛：按库内现终态补发事件，不谎报。
	if got, gerr := repo.GetSession(ctx, db, sess.SessionID); gerr == nil {
		q.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
			map[string]any{"status": got.Status, "raced": true})
		return got.Status, nil
	}
	return "", ekiterrors.Newf("预算收敛窗口内会话状态已被他路收敛且回读失败: %s", sess.SessionID)
}

// InterruptedStepsNote 被中断环节清单（P1-3）：steered/cancelled/timed_out 收尾报告与
// 恢复收敛报告携带，下一轮对话历史（上一轮结论槽）随之进入 LLM 面——续跑轮自行决定
// 重做或跳过（对标 ZCode「[Tool execution was interrupted before resume]」占位语义）。
// includeRunning=true 供恢复收敛路径：孤儿 running 环节在清算前置为 running，只认
// interrupted 会漏列（清算后即 failed，清单反而永远抓不到）。
// 工具产出抢救（批次一百三十三追加）：tool_result 事件已按 step_id 落库（发布侧已按
// CapToolResult 截断），此处点名每环节中断前的调用次数与末次产出片段——续跑轮据此
// 判断证据已采到可跳过重采，不再一律当「无产出」；全文仍在 bq_event 时间线可回放。
func (q *InputQueue) InterruptedStepsNote(ctx context.Context, db *gorm.DB, sessionID string, includeRunning bool) string {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil {
		return ""
	}
	toolCalls, toolTrail := interruptedToolTrail(ctx, db, sessionID)
	var b strings.Builder
	n := 0
	for _, st := range steps {
		if st.Status != contract.StepInterrupted && (!includeRunning || st.Status != contract.StepRunning) {
			continue
		}
		if n == 0 {
			b.WriteString("\n\n【被中断环节】以下环节在执行中被中断（用户取消/会话超时/进程中断），产出不完整：")
		}
		n++
		detail := strings.TrimSpace(st.Error)
		if detail == "" {
			detail = "无产出"
		}
		fmt.Fprintf(&b, "\n- %s（环节 #%d）：%s", st.AgentSlug, st.Seq, textutil.TruncEllipsis(detail, contract.CapInterruptedDetail))
		if c := toolCalls[st.ID]; c > 0 {
			fmt.Fprintf(&b, "；中断前已完成 %d 次工具调用，末次产出：", c)
			for _, t := range toolTrail[st.ID] {
				fmt.Fprintf(&b, "\n  · %s", t)
			}
		}
	}
	if n == 0 {
		return ""
	}
	return b.String()
}

// interruptedToolTrail 从 bq_event 抢救被中断环节的已完成工具产出：step_id → (调用次数,
// 末尾至多 contract.MaxInterruptedTools 条「tool=结果片段」)。事件读取失败降级为空（清单退回
// 无产出文案，不阻塞收敛）。
func interruptedToolTrail(ctx context.Context, db *gorm.DB, sessionID string) (map[uint64]int, map[uint64][]string) {
	counts := map[uint64]int{}
	trail := map[uint64][]string{}
	evs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventToolResult, 400)
	if err != nil {
		return counts, trail
	}
	type toolPayload struct {
		Tool   string `json:"tool"`
		Result string `json:"result"`
	}
	for i := range evs {
		ev := &evs[i]
		if ev.StepID == nil {
			continue
		}
		id := *ev.StepID
		counts[id]++
		var p toolPayload
		if json.Unmarshal(ev.Payload, &p) == nil && p.Tool != "" {
			trail[id] = append(trail[id], p.Tool+"="+textutil.TruncEllipsis(p.Result, contract.CapInterruptedTool))
		}
	}
	for id, ts := range trail {
		if len(ts) > contract.MaxInterruptedTools {
			trail[id] = ts[len(ts)-contract.MaxInterruptedTools:]
		}
	}
	return counts, trail
}

// watchOnce 取消控制事件单次扫描（WatchCancelRequests 循环体）：命中本副本取消句柄即
// contract.ErrUserCancelled 协作中止；非执行副本/已终态会话 no-op（append-only 幂等）。
func (q *InputQueue) watchOnce(ctx context.Context, lastID *uint64) {
	evs, err := repo.ListEventsByTypeGt(ctx, q.Deps().DB, eventbus.EventSessionCancelRequested, *lastID, 200)
	if err != nil {
		return
	}
	for _, ev := range evs {
		if ev.ID > *lastID {
			*lastID = ev.ID
		}
		if ev.SessionID == "" {
			continue
		}
		q.CancelCause(ev.SessionID, contract.ErrUserCancelled)
	}
}

// WatchCancelRequests 跨副本取消监视（P2-1）：Cancel API 在执行副本信号未命中时发布
// session_cancel_requested 控制事件，各副本以 interval 轮询 bq_event 消费——跨副本取消
// 从「409 拒绝 + 最坏等恢复循环 30 分钟收敛」变为秒级异步生效。启动即从游标 0 回放：
// 旧事件对非运行会话是 no-op；他副本死亡窗口内落下的取消在本副本重启后也能补中
// （会话仍 running 且句柄已注册时）。
func (q *InputQueue) WatchCancelRequests(ctx context.Context, interval time.Duration) {
	var lastID uint64
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			q.watchOnce(ctx, &lastID)
		}
	}
}
