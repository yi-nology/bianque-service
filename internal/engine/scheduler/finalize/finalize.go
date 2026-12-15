// 会话收尾族（自 scheduler.go 拆出）：失败路径四分（接管/取消/超时/停机）与成功路径
// （排队续跑/目标驻留/终态事件/needs_review 复核）——Cause 复查与 detached 写契约见各方法。
package finalize

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/publish"
	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
	kfinalize "github.com/yi-nology/goagent-kernel/finalize"
	"github.com/yi-nology/goagent-kernel/protocol"
	ksteer "github.com/yi-nology/goagent-kernel/steer"
)

// 收尾面（god object 分解 · 第 8 簇：finalize 8 方法）。
//
// 簇外依赖实测全集 = 4 个子结构访问器 + Deps/Logf：Compactor（折叠与流式下发）、
// Verifier（目标复核续跑）、Queue（排队结算）、Publisher（事件出口）。
//
// Core 是**消费者侧窄接口**（宿主适配器实现）：本簇只认契约，不认宿主的具体类型。
type Core interface {
	contract.PublisherAware // Deps() + Logf/LogWarn + Publisher()
	// Compactor 上下文打包面（收尾前折叠旧结论 + 报告增量流）。
	Compactor() contract.Compactor
	// Queue 输入队列面（排队续跑判定 + 预算闸 + 排队清算）。
	Queue() contract.Queue
	// Verifier 后验校验面（目标达成复核与续跑）。
	Verifier() contract.Verifier
}

// Finalizer 收尾面实现（宿主只经 contract.Finalizer 窄接口消费）。
type Finalizer struct{ Core }

// New 构造收尾面（宿主适配器接线点）。
func New(c Core) *Finalizer { return &Finalizer{Core: c} }

// finalizeTaskError 编排失败收尾（HandleTask 错误路径拆出）：按 Cause 四分——接管
// （不落终态回 created）/ 用户取消（cancelled 终态）/ 会话超时（timed_out 终态，先于
// 停机分支）/ 进程停机（不落终态留给恢复循环）；其余走失败终态 + P1-2 排队重试裁决。
func (f *Finalizer) FinalizeTaskError(ctx context.Context, db *gorm.DB, sess *model.Session, err error) (string, error) {
	act := kfinalize.Route(ctx)
	// 单轮 token 预算耗尽（ErrTurnTokenBudget）是「本轮失败」，不是进程停机：
	// kernel deadline.Route 只认接管/用户取消/墙钟/停机四类，自定义 cause 会落
	// OutcomeShutdown（不落终态、留给恢复循环）——预算截断的会话因此永久 running
	// （2026-12-04 43 实弹：取消后 4 分钟仍 running）。此处显式改判 ActionFailed；
	// 路由表仍单源，只新增「宿主自有 cause 的分类」一层。
	if ekiterrors.Is(context.Cause(ctx), contract.ErrTurnTokenBudget) {
		act = kfinalize.ActionFailed
	}
	switch act {
	case kfinalize.ActionTakeover:
		// 接管臂：队列感知归 steer.Decide（有排队才回 created；队列已空按失败收敛不开空轮）。
		//
		// ⭐ 队列读必须走 detached ctx（2026-12-05 生产实弹）：接管到达时编排 ctx 已被
		// CancelCause 取消，用 ctx 读库 GORM 直接中止 ⇒ QueuedInputs 降级返回空 ⇒
		// 误判「接管条目已被消费」⇒ 会话 failed + 队列条目 abandoned。用户看到的是
		// 「引导后会话反而失败」，而接管消息其实还在队列里。成功收尾路径早已改用
		// dctx（见 FinalizeTaskSuccess 注释），错误收尾路径漏改。
		dctx, dcancel := contract.DetachedCtx()
		defer dcancel()
		if ksteer.Decide(len(f.Queue().QueuedInputs(dctx, sess.SessionID)) > 0) == ksteer.DecisionRequeue {
			// 接管：不落终态——写环节摘要后回 created，contract.Dispatcher 认领即以接管消息开新一轮
			//（与自动续跑同一管线；迁移只由本协程执行，无双跑窗口）。迁移零行 = 他路已接手：不再写任何东西。
			f.Compactor().FoldHistoryOnOverwrite(db, sess) // 接管摘要覆写 FinalReport 前折叠旧结论（批次三十六）
			return f.FinalizeSteered(dctx, db, sess)
		}
		// 接管信号但队列已空：接管条目已被本轮消费（消息已处理过），本轮中断不再回
		// created 开空轮——按失败收敛。收尾写走 detached ctx（编排 ctx 已取消）。
		f.Compactor().FoldHistoryOnOverwrite(db, sess) // 失败说明覆写 FinalReport 前折叠旧结论
		_ = repo.SetSessionFinal(dctx, db, sess.SessionID, "## 会话被接管后中断\n\n接管消息已在本轮消费，但编排随后中断（无排队条目续跑）。可注入新输入重新触发。"+f.Queue().InterruptedStepsNote(dctx, db, sess.SessionID, false), nil)
		f.convergeTerminalEvent(dctx, db, sess, model.SessionFailed, "error",
			map[string]any{"error": err.Error(), "steered": true})
		f.Queue().AbandonQueue(dctx, db, sess, repo.InputReasonSessionFailed)
		f.flushFinalizeOutbox(dctx, db)
		return model.SessionFailed, err
	case kfinalize.ActionCancelled:
		// 用户取消：落 cancelled 终态（取消 API 已先行条件迁移，这里 0 行则尊重现终态）+ 取消报告。
		// 终态写入必须用脱离 ctx——编排 ctx 已取消，GORM 会直接中止查询，终态写不进去。
		f.Compactor().FoldHistoryOnOverwrite(db, sess) // 取消报告覆写 FinalReport 前折叠旧结论
		f.FinalizeCancelled(db, sess, map[string]any{"error": err.Error()})
		return model.SessionCancelled, ctx.Err()
	case kfinalize.ActionTimedOut:
		// 会话级超时：timed_out 终态。kernel Route 已保证本条先于停机臂判定。
		dctx, dcancel := contract.DetachedCtx()
		defer dcancel()
		return f.FinalizeTimedOut(dctx, db, sess, nil)
	case kfinalize.ActionShutdown:
		// 进程停机：不落终态、不写"失败"报告——running/waiting_approval 留给
		// RecoverInterrupted / RecoverApproved 按恢复语义收敛（恢复循环以心跳租约/
		// 事件静默判死，批次一百三十三）。
		return "", ctx.Err()
	}
	// ActionFailed：其余臂，落 failed 终态 + 排队重试裁决（以下为失败路径）。
	f.Compactor().FoldHistoryOnOverwrite(db, sess) // 失败说明覆写 FinalReport 前折叠旧结论（重试轮保持连续性）
	// 单轮 token 预算耗尽（ErrTurnTokenBudget）经 ctx 取消传播上来时，agentrun 冒泡的
	// 常是笼统的 context canceled——把 Cause 的可读原因提到报告，否则用户只看到
	// 「上下文已取消」，不知道是本轮预算截断（2026-12-04 43 实弹立项语义）。
	failMsg := err.Error()
	if cause := context.Cause(ctx); ekiterrors.Is(cause, contract.ErrTurnTokenBudget) {
		failMsg = cause.Error()
	}
	// 终态写必须脱离编排 ctx：本轮可能就是**因取消**才走到这里（单轮 token 预算、
	// 上游 ctx 中止）——用已取消的 ctx 写库，GORM 直接中止查询且错误被丢弃，
	// 会话就滞留 running、事件也发不出去（2026-12-04 43 实弹：预算截断后 4 分钟
	// 仍 running，正是本臂直用 ctx 所致）。成功/超时/取消三臂均已同款脱钩。
	dctx, dcancel := contract.DetachedFinalizeCtx()
	defer dcancel()
	// 诊断留存（r6 实弹：执行失败把整轮终报覆成 40 字节「## 会话失败」壳，诊断/
	// 方案产出全丢）：失败终态与「## 会话失败」前缀照旧，但环节表里有成功产出的
	// 顶层报告时，把其主体附在失败说明之后并双写 JSON（置信度降 low + 失败原因入
	// 结论/待跟进/证据）——不掩败，也不抹掉已跑完的诊断结论。
	failMD, failJSON := failedDiagnosisFallback(dctx, db, sess.SessionID, failMsg)
	if failMD == "" {
		failMD = "## 会话失败\n\n" + failMsg
	}
	_ = repo.SetSessionFinal(dctx, db, sess.SessionID, failMD, failJSON)
	// P1-2 失败路径排队语义收口：RetryQueuedOnFailure 开启且预算未尽时自动以排队
	// 输入重开一轮；缺省关=保守取向，排队明示结算（queue_abandoned 事件）不悬挂。
	if f.Deps().RetryQueuedOnFailure {
		if rows := f.Queue().QueuedInputs(dctx, sess.SessionID); len(rows) > 0 {
			if reason, okB := f.Queue().BudgetState(sess); okB {
				if ok2, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); ok2 {
					_ = repo.AddSessionAutoContinues(dctx, db, sess.SessionID, 1)
					f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
						map[string]any{"status": model.SessionFailed, "continued": true, "after_failure": true,
							"continuation_round": sess.AutoContinues + 1, "max_auto_continues": f.Deps().MaxAutoContinues})
					return model.SessionCreated, err
				}
			} else {
				f.convergeTerminal(dctx, db, sess, model.SessionFailed)
				return f.Queue().FinalizeBudgetExhausted(dctx, db, sess, nil, reason)
			}
		}
	}
	f.convergeTerminalEvent(dctx, db, sess, model.SessionFailed, "error", map[string]any{"error": err.Error()})
	f.Queue().AbandonQueue(dctx, db, sess, repo.InputReasonSessionFailed)
	f.flushFinalizeOutbox(dctx, db)
	return model.SessionFailed, err
}

// finalizeTaskSuccess 成功收尾（HandleTask 成功段拆出）：接管/取消信号可能在上文检查
// 之后、写库之前落地（窗口含多次 DB RTT）——收尾写统一走 detached ctx（编排 ctx 已
// 取消时 GORM 直接中止查询，静默 0 行会让 DB 滞留 running 而事件谎报 succeeded），终局
// 以「受影响行数 + Cause 复查」裁决；随后依次：排队续跑（P1-4 预算闸）→ 目标驻留续跑
// （P3-1）→ succeeded 终态 + needs_review 复核 + SSE 打字机分片。
func (f *Finalizer) FinalizeTaskSuccess(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error) {
	// 终态落库用**宽裕的独立 ctx**（30s，contract.DetachedFinalizeCtx）：
	// 本函数的写序列（终报 → 续跑判定 → 终态 UPDATE → 回读）共数次 DB RTT，
	// 且终态 UPDATE 必须与「展示面」彻底解耦（SSE 报告分片下发是其中最慢的一环）。
	// 详见 contract.DetachedFinalizeCtx 的注释（2026-10-22 生产环境实弹：
	// 5 秒预算被分片下发吃光 ⇒ 终态 UPDATE 静默 0 行 ⇒ 会话永久滞留 running）。
	dctx, dcancel := contract.DetachedFinalizeCtx()
	defer dcancel()
	// 终报双源一次成形（批次一百三十七）：Markdown 用户面 + 协议 JSON 机器面（final_report_json，
	// 下游自动化/工单回写消费）同源落库；序列化失败降级纯 Markdown 不阻塞收尾。
	finalMD := protocol.Render(final)
	finalJSON := ""
	if raw, merr := json.Marshal(final); merr == nil {
		finalJSON = string(raw)
	} else {
		f.Logf("session=%s 终报协议 JSON 序列化失败（本轮回退纯 Markdown）: %v", sess.SessionID, merr)
	}
	// 跟进信号观测（批次一百八十九 R5 第一步）：终报携带 followups=「本轮结论未闭环」
	// 端到端率信号——链级条件回边（R5 二步）拍板的数据源；成功收尾路径单点计数。
	metrics.ObserveSessionFollowup(len(final.Followups) > 0)
	// 接管收尾优先于排队续跑：contract.ErrSteered 已命中且仍有 admitted 条目（接管行待消费）时
	// 接管消息才是下一轮主语（环节摘要作本轮报告、事件 cancelled+steered+continued），
	// 不得走下方排队续跑分支。队列已空 = 条目已被本轮消费（消息已处理），按常规成功
	// 收尾——不再回 created 开空轮。队列读走 dctx（编排 ctx 已取消时读库会失败误判空）。
	if context.Cause(ctx) == contract.ErrSteered && len(f.Queue().QueuedInputs(dctx, sess.SessionID)) > 0 {
		f.Compactor().FoldHistoryOnOverwrite(db, sess) // 接管摘要覆写 FinalReport 前折叠旧结论
		return f.FinalizeSteered(dctx, db, sess)
	}
	f.Compactor().FoldHistoryOnOverwrite(db, sess) // 本轮报告覆写上一轮结论前折叠（批次三十六折叠主入口）
	// 覆写版本尾迹（批次一百三十七）：与折叠同源读 sess.FinalReport（同快照语义），
	// 旧报告非空且不同时发 report_superseded 事件留痕——全文折叠进压缩面，事件只做版本链锚点。
	f.pubReportSuperseded(sess, sess.FinalReport, finalMD)
	_ = repo.SetSessionFinal(dctx, db, sess.SessionID, finalMD, &finalJSON)
	// 会话级超时先于排队续跑判定：降级路径（LLM/工具失败吃掉 ctx 错误产出降级占位报告）
	// 会把超时伪装成「成功」，这里在续跑/终态写之前复查 Cause——超时不自动续跑、不落
	// succeeded，统一走 timed_out 收敛（流程产物保留在报告中，结果存疑显性化）。
	if ekiterrors.Is(context.Cause(ctx), contract.ErrSessionDeadline) {
		return f.FinalizeTimedOut(dctx, db, sess, final)
	}
	// 编排期间有新注入（排队条目）：本轮报告落库后不落终态，回到 created 让 contract.Dispatcher
	// 认领续跑下一轮（历史经 dialogueHistory 进入下一轮 LLM 面）。仅成功路径自动续跑——
	// 失败路径按 RetryQueuedOnFailure 配置裁决（缺省关：落 failed + 排队明示结算，避免
	// 坏场景无限重跑）。接管注入若恰在本读取之前落地（接管不迁移状态，只入队 + 取消
	// 编排 ctx），同样在此命中——自然降级为「排队续跑」，与 InjectInput degraded 语义一致。
	// 续跑受 P1-4 预算闸约束：达限/禁用改落 needs_review 收敛并明示结算排队。
	if rows := f.Queue().QueuedInputs(dctx, sess.SessionID); len(rows) > 0 {
		if reason, ok := f.Queue().BudgetState(sess); ok {
			if ok2, _ := repo.UpdateSessionStatus(dctx, db, sess.SessionID, model.SessionRunning, model.SessionCreated); ok2 {
				_ = repo.AddSessionAutoContinues(dctx, db, sess.SessionID, 1)
				f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
					map[string]any{"status": model.SessionSucceeded, "continued": true,
						"continuation_round": sess.AutoContinues + 1, "max_auto_continues": f.Deps().MaxAutoContinues})
				return model.SessionCreated, nil
			}
		} else {
			return f.Queue().FinalizeBudgetExhausted(dctx, db, sess, final, reason)
		}
	}
	// P3-1 目标驻留：队列空且会话绑定 active 目标 → judge 完成验证器裁决，未达成且预算
	// 未尽则注入合成续跑消息开新轮（handled=true 已自行收敛/续跑）。
	if status, handled, gerr := f.Verifier().TryGoalContinuation(dctx, db, sess, ctx, protocol.Render(final), 1); handled {
		return status, gerr
	}
	// queuedInput 未命中但接管信号恰在读取之后落地：终态写前复查一次（仍有 admitted
	// 条目才接管收尾），接管收尾优先于成功收尾。
	if context.Cause(ctx) == contract.ErrSteered && len(f.Queue().QueuedInputs(dctx, sess.SessionID)) > 0 {
		return f.FinalizeSteered(dctx, db, sess)
	}
	// 用户取消若发生在最后一个 LLM/工具调用之后：流程会"成功"返回（如降级占位报告）——
	// 语义上已取消，不写成功报告/成功事件（降级内容会覆盖取消报告，succeeded 事件误导审计）。
	if context.Cause(ctx) == contract.ErrUserCancelled {
		f.FinalizeCancelled(db, sess, nil)
		return model.SessionCancelled, nil
	}
	_ = repo.SetSessionFinal(dctx, db, sess.SessionID, finalMD, &finalJSON)
	// ⚠️ **终态落库必须在 SSE 分片下发之前**（2026-10-22 生产环境实弹修复）。
	//
	// 原顺序是「先分片下发 → 再落终态」，与本段注释宣称的「绝不阻塞收尾簿记」
	// **恰好相反**：`StreamReportDeltas` 按 40ms/片节拍逐片下发（报告越大越久），
	// 29490 字符 ≈ 169 片 ≈ **6.8 秒** ⇒ 而 `dctx` 是 `DetachedCtx()`（**5 秒超时**）
	// ⇒ 分片下发完 dctx 已过期 ⇒ 随后的 `UpdateSessionStatus` 被 ctx 取消
	// ⇒ **静默 0 行**（`context deadline exceeded`）⇒ 随后的回读同样失败
	// ⇒ 报「收尾窗口内会话状态已被他路收敛且回读失败」⇒
	// **会话永久滞留在 running**（DB 与事件不一致：终报已落、终态未落、
	// 无 `session_finished` 事件、turn_ended 的 status 谎报 failed）。
	//
	// 生产实弹证据（生产，sess-1022-4bxbnew2）：
	//   成功收尾终态落库失败 session=sess-1022-4bxbnew2: context deadline exceeded
	//   SELECT * FROM "bq_session" ... err=context deadline exceeded
	//
	// 教训：**展示面（分片下发）不得排在状态收敛面之前**——它可能慢、可能失败、
	// 可能拖过 ctx 预算；而状态收敛是**数据面的一致性承诺**，必须先落。
	// 分片下发放到终态落库之后：它走编排 ctx（取消/停机即停发），
	// 慢或中断都不影响已落的终态；REST 报告端点仍是兜底。
	// 双起点收敛写（running / waiting_approval）：挂起期迁移写丢失时会话会滞留在
	// waiting_approval，只认 running 起点的终态写会零行 ⇒ 会话永不入终态。
	// needs_review 复核判定先于终态写：它只读环节表 + 标 needs_review 列（不动 status），
	// 提前算好才能把**终态事件载荷**与终态写入装进同一事务（kernel #272 的收编面）。
	finished := f.needsReviewOutcome(dctx, db, sess.SessionID, final)
	_, ok := f.convergeTerminalEvent(dctx, db, sess, model.SessionSucceeded, "info", finished)
	// SSE 真打字机：定稿报告分片节奏化下发（走编排 ctx，取消/停机即停发——余量由
	// 上面的 FinalReport 落库与 REST 报告端点兜底，**不阻塞收尾簿记**：终态已落）。
	f.Compactor().StreamReportDeltas(ctx, sess.SessionID, sess.CaseID, finalMD)
	if !ok {
		// 0 行：收尾窗口内状态被他路收敛（用户取消 API 先行迁移 / cluster 他副本认领）——
		// 按库内现终态补发事件，不谎报 succeeded。
		if got, gerr := repo.GetSession(dctx, db, sess.SessionID); gerr == nil {
			f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
				map[string]any{"status": got.Status, "raced": true})
			return got.Status, nil
		}
		return "", ekiterrors.Newf("收尾窗口内会话状态已被他路收敛且回读失败: %s", sess.SessionID)
	}
	// succeeded 已落库，接管信号仍可能恰在终态写与本检查之间落地：仍有 admitted 条目
	// 才迁移回 created 续跑（避免「成功 + 待消费注入」僵尸）；队列空 = 接管条目已被
	// 本轮消费，保持 succeeded 不开空轮。
	if context.Cause(ctx) == contract.ErrSteered && len(f.Queue().QueuedInputs(dctx, sess.SessionID)) > 0 {
		// 接管回 created：终态 Outbox 行（succeeded 事件）**同事务撤回**——事件尚未投递，
		// 撤回零暴露；不撤会在恢复循环把「已续跑」的会话谎报成 succeeded。
		if reopened, _ := repo.ReopenSessionDroppingFinalize(dctx, db, sess.SessionID,
			finalizeOutboxEventID(sess.SessionID, model.SessionSucceeded)); reopened {
			f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
				map[string]any{"status": model.SessionCancelled, "steered": true, "continued": true})
			return model.SessionCreated, nil
		}
	}
	// 终态事件已随终态写落 Outbox：现场立即投递（失败留痕，恢复循环补做）。
	f.flushFinalizeOutbox(dctx, db)
	return model.SessionSucceeded, nil
}

// convergeTerminal 终态收敛写（双起点：running / waiting_approval），批次五百四十四。
// 不带终态事件的形态：只服务「事件由后续路径另发」的预算尽分支（FinalizeBudgetExhausted
// 自带事件语义）；其余终态路径一律走 convergeTerminalEvent（终态写入 + 事件同事务）。
//
// 为什么是双起点：等待审批态是审批/提问挂起的**唯一停留点**，挂起期的会话状态迁移写
// （进入 waiting_approval / 回迁 running）一旦丢失（DB 抖动，或编排 ctx 已死导致 GORM
// 直接丢写），会话就永久滞留在该态 ⇒ 终态写只认 running 起点 ⇒ 零行 ⇒ **会话永不入
// 终态**（终报已落、状态不落、事件谎报），且恢复循环对它无能为力（RecoverInterrupted
// 只扫 running；RecoverApproved 对「已批准且 token 已核销」的审批单按设计跳过——不自动
// 重跑，可能已有副作用）。超时收尾早有双起点先例（waiting_approval → timed_out），
// 成功/失败/取消/超时收尾缺同款 = 同族两处一种纪律一种没有。
//
// 从 waiting_approval 收敛 = **修复路径**（正常路径恒不走）⇒ 留痕 + 计数：静默放行
// 不等于不留痕——不报警与不记账是两件事。
func (f *Finalizer) convergeTerminal(ctx context.Context, db *gorm.DB, sess *model.Session, to string) (from string, ok bool) {
	return f.convergeTerminalEvent(ctx, db, sess, to, "", nil)
}

// convergeTerminalEvent 终态收敛写 + 终态事件 Outbox 行**同一事务**（kernel
// `reconcile.FinalizeStore` #272 收编）。payload 非 nil 时构造稳定 EventID
// （finalize:<session>:<to>）写 Outbox；事件载荷入库前经 publish.RedactPayload 脱敏
// （Outbox 是持久留存面，不是绕过 bq_event 脱敏管道的第二条明文通道）。
//
// 返回与 convergeTerminal 相同的 (from, ok) 语义；err 路径（DB 故障）打日志 + 记指标。
func (f *Finalizer) convergeTerminalEvent(ctx context.Context, db *gorm.DB, sess *model.Session, to, level string, payload map[string]any) (from string, ok bool) {
	ev := model.FinalizeOutbox{Type: eventbus.EventSessionFinished}
	if payload != nil {
		ev = model.FinalizeOutbox{
			EventID:   finalizeOutboxEventID(sess.SessionID, to),
			SessionID: sess.SessionID,
			CaseID:    sess.CaseID,
			Type:      eventbus.EventSessionFinished,
			Level:     level,
			Payload:   repo.MustPayload(publish.RedactPayload(payload)),
			CreatedAt: time.Now(),
		}
	}
	from, ok, err := repo.FinalizeSessionStatus(ctx, db, sess.SessionID, to, ev,
		model.SessionRunning, model.SessionWaitingApproval, model.SessionPaused)
	if err != nil {
		f.Logf("终态落库失败 session=%s to=%s from=%s: %v", sess.SessionID, to, from, err)
		metrics.ObserveSessionStatusWriteFailure(from, to)
		return "", false
	}
	if from == model.SessionWaitingApproval {
		f.LogWarn("会话滞留等待审批态，经终态收敛修复路径落终态 session=%s to=%s（挂起期状态迁移写丢失）", sess.SessionID, to)
		metrics.ObserveSessionStalledWaitConverged(to)
	}
	if ok {
		// 自己落的终态 ⇒ 结算滞留环节行（未竟环节随终态收口）。
		f.settleOrphanSteps(ctx, db, sess.SessionID, to)
		return from, true
	}
	// 0 行 = 他方已收敛（取消 API 先行迁移 / cluster 他副本认领 / 预算尽收敛面先行）：
	// 库内现终态为终态时**同样要结算**——取消路径的会话迁移常先于收尾面落地，只在
	// 「自己写成功」时结算会让取消路径的残留无人收拾。回读到非终态（如已 reopened 回
	// created）则**不结算**：那是新一轮的环节，结算它等于提前宣判新一轮。
	if got, gerr := repo.GetSession(ctx, db, sess.SessionID); gerr == nil && model.IsSessionTerminal(got.Status) {
		f.settleOrphanSteps(ctx, db, sess.SessionID, got.Status)
	}
	return from, false
}

// finalizeOutboxEventID 终态事件的稳定幂等键（kernel FinalizeEvent.ID 同构：
// 重放同键，订阅方按 ID 去重；同一会话同一终态恒一条）。
func finalizeOutboxEventID(sessionID, to string) string {
	return "finalize:" + sessionID + ":" + to
}

// flushFinalizeOutbox 终态事件现场投递（失败只留痕——Outbox 行保留，恢复循环每轮
// 开始幂等补做）。返回值刻意丢弃：现场投递是「尽快送达」的好事，不能让它把一次
// SSE 瞬时故障放大成收尾主链失败。
func (f *Finalizer) flushFinalizeOutbox(ctx context.Context, db *gorm.DB) {
	if _, err := publish.DeliverFinalizeOutbox(ctx, db, f.Publisher()); err != nil {
		f.Logf("终态事件 Outbox 现场投递失败（行保留，恢复循环补做）: %v", err)
	}
}

// settleOrphanSteps 终态落库成功后结算滞留环节行（created/running → failed）。
//
// 为什么每条终态路径都要做：环节行的状态迁移写散落在 plan/flow/experts/recovery 四簇
// 且**丢弃返回值**，写一旦丢失（DB 抖动或编排 ctx 已死）就留下永久 created/running 残留
// ⇒ 时间线永久「卡顿条」+ 环节统计面永久污染，且 failed 环节计数系统性偏低（资源图谱
// 与 needs_review 都按 failed 计数，残留的 running 环节两头不靠）。
//
// 取消路径早有同款兜底（批次二百一十五），成功/失败/超时三条终态路径缺同款 = 同族两处
// 一种纪律一种没有。**只在会话确已终态时结算**——仍在跑（或已 reopened 回 created）就
// 结算环节行等于提前宣判新一轮。
func (f *Finalizer) settleOrphanSteps(ctx context.Context, db *gorm.DB, sessionID, to string) {
	n, err := repo.SettleOrphanSteps(ctx, db, sessionID, "会话已按 "+to+" 收敛：未竟环节随会话终态收 failed")
	if err != nil {
		f.Logf("滞留环节结算失败 session=%s to=%s: %v（残留环节行仍在库里，见诊断面 sessions.orphan_steps）", sessionID, to, err)
		metrics.ObserveSessionOrphanStepsSettleFailed()
		return
	}
	if n > 0 {
		f.LogWarn("会话终态结算滞留环节 session=%s to=%s 收敛 %d 行（未竟环节随终态收口）", sessionID, to, n)
		metrics.ObserveSessionOrphanStepsSettled(to, n)
	}
}

// pubReportSuperseded 终报覆写版本尾迹（批次一百三十七 P2-3）：旧报告非空且与本轮不同
// 时发 report_superseded 事件（bq_event 持久化），控制台回放可拼终报历史版本链。载荷
// 头部摘录各 160 字符防大字段；旧全文已由 foldHistoryOnOverwrite 折叠进压缩面，本事件
// 只做版本链锚点。同文本幂静默（接管摘要/取消文案等覆写不经此路径，只有成功收尾调）。
func (f *Finalizer) pubReportSuperseded(sess *model.Session, prevReport, nextMD string) {
	prev := strings.TrimSpace(prevReport)
	if prev == "" || prev == strings.TrimSpace(nextMD) {
		return
	}
	f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventReportSuperseded, "info", map[string]any{
		"previous_head": textutil.TruncEllipsis(prev, 160),
		"next_head":     textutil.TruncEllipsis(strings.TrimSpace(nextMD), 160),
	})
}

// needsReviewOutcome 成功终态的复核判定（HandleTask 分段提取，批次二十九）：
// 验证低置信与 failed 环节两支判据——链路 succeeded 但结果存疑，终态事件带
// needs_review 且持久化到会话行（通知扫描兜底读列而非重算；事件层判据两支中
// failed-steps 重算只是子集，仅命中前者的会话在丢帧后会被 sweep 漏推，实弹审计发现）。
func (f *Finalizer) needsReviewOutcome(ctx context.Context, db *gorm.DB, sessionID string, final *protocol.Report) map[string]any {
	finished := map[string]any{"status": model.SessionSucceeded}
	// 处置验证未通过：链路完成但结果存疑——标"待人工复核"。
	if final.Domain == "验证" && final.Confidence == protocol.ConfidenceLow {
		finished["needs_review"] = true
	}
	// 环节失败但链路降级走完（bottom gate 占位续行）：结果由降级内容拼合——同样置
	// needs_review 显性化（host 交互审查附带发现「step failed 会话仍标 succeeded」的
	// 收口；终态语义不引入新状态，只加复核标志）。
	// 判据在**结算前**读环节表（终态事件载荷须先于原子终态写成形，kernel #272）：
	// 成功收尾时点，非 succeeded 的环节 = 滞留孤儿 = 必将被 settleOrphanSteps 结算为
	// failed——「非 succeeded 即存疑」与旧口径「结算后读到 failed」在此时点集合恒等
	//（滞留环节在此收口，无第三种归宿）。
	if steps, serr := repo.ListStepsBySession(ctx, db, sessionID); serr == nil {
		for _, st := range steps {
			if st.Status != contract.StepSucceeded {
				finished["needs_review"] = true
				break
			}
		}
	}
	if _, review := finished["needs_review"]; review {
		_ = repo.MarkSessionNeedsReview(ctx, db, sessionID)
	}
	return finished
}

// keepOrAppendFinal 取消/超时说明的写策略（批次二百追加三）：会话此前轮已产出有效报告
// 时，说明**追加**到既有报告尾部而非覆写——35 字取消 stub 曾把 3500 字评估报告冲掉
// （生产实弹 sess-1007-gfmyq9fj：多轮第 5 轮取消后报告卡只剩「会话已取消」）。
// 首轮无报告=维持原 stub 语义。读库取最新（sess 结构体上的 FinalReport 可能是认领时快照）。
func (f *Finalizer) keepOrAppendFinal(ctx context.Context, db *gorm.DB, sessionID, stub string) string {
	if got, err := repo.GetSession(ctx, db, sessionID); err == nil && strings.TrimSpace(got.FinalReport) != "" {
		return strings.TrimSpace(got.FinalReport) + "\n\n---\n\n" + stub
	}
	return stub
}

// finalizeCancelled 用户取消收敛（HandleTask 错误路径/成功收尾复查/recovery 恢复段三处
// 共用，批次二十七收敛）：detached ctx 条件迁移 running→cancelled + 取消报告 + cancelled
// 事件。取消 API 已先行迁移时这里 0 行——尊重现终态，报告仍覆写为取消说明。extra 并入
// 事件载荷（error 等诊断字段）。
func (f *Finalizer) FinalizeCancelled(db *gorm.DB, sess *model.Session, extra map[string]any) {
	dctx, dcancel := contract.DetachedCtx()
	defer dcancel()
	// 终态事件载荷先成形：与终态写入同一事务落 Outbox（kernel #272）。
	payload := map[string]any{"status": model.SessionCancelled}
	maps.Copy(payload, extra)
	f.convergeTerminalEvent(dctx, db, sess, model.SessionCancelled, "warn", payload)
	// 取消说明追加不覆写（批次二百追加三）：多轮会话此前轮的有效报告保留在报告卡。
	stub := "## 会话已取消\n\n用户在编排过程中取消了会话。可注入新输入重新触发。"
	_ = repo.SetSessionFinal(dctx, db, sess.SessionID,
		f.keepOrAppendFinal(dctx, db, sess.SessionID, stub)+f.Queue().InterruptedStepsNote(dctx, db, sess.SessionID, false), nil)
	// 取消即排队作废（文本仍在 user_input 事件流，下一轮历史上下文不丢）；逐条结算让
	// 队列管理面/气泡状态可溯源（P1-1）。
	_, _ = repo.SettleSessionInputs(dctx, db, sess.SessionID, repo.InputCancelled, repo.InputReasonCancelledByUser)
	// 环节行防残留兜底（批次二百一十五）：会话已终态后仍 created/running 的环节行只能是
	// 孤儿（恢复循环只收敛会话行不回头修环节行），滞留会永久污染环节统计面——现由
	// convergeTerminal 的 settleOrphanSteps 统一结算（取消/成功/失败/超时四条终态路径同款）。
	// 终态事件已随终态写落 Outbox：现场立即投递（失败留痕，恢复循环补做）。
	f.flushFinalizeOutbox(dctx, db)
}

// finalizeTimedOut 会话级超时收敛：timed_out 终态 + 超时说明报告。final 非空时保留
// 超时前已完成的降级产物（结果存疑显性化）；终态事件带 timed_out 供 FR-12/自动化链路
// 消费（notifier/automation_svc 既有分支直接复用）。等待审批亦计入时限——审批单自身
// 交给 SweepExpired 按既有 TTL 收敛。detached ctx 由调用方提供（收尾写不得依赖已死的
// 编排 ctx）。0 行 = 收尾窗口内被他路收敛（取消 API/恢复循环），按库内现终态补发事件。
func (f *Finalizer) FinalizeTimedOut(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error) {
	report := "## 会话已超时\n\n会话超过会话级时限（scheduler.session_timeout），引擎强制收敛为 timed_out。可注入新输入重新触发。"
	if final != nil {
		report = protocol.Render(final) + "\n\n---\n\n> 会话超过会话级时限被强制收敛：以上为超时前已完成的环节产物，结果存疑，请人工复核。"
	} else {
		// 无降级产物：超时说明追加不覆写（批次二百追加三，同取消说明语义）。
		report = f.keepOrAppendFinal(ctx, db, sess.SessionID, report)
	}
	report += f.Queue().InterruptedStepsNote(ctx, db, sess.SessionID, false)
	_ = repo.SetSessionFinal(ctx, db, sess.SessionID, report, nil)
	// 迁移起点双状态：超时可能打在编排段（running），也可能打在等待审批段
	//（waiting_approval——session_timeout 误配为小于审批 TTL 时）；后者不迁移会搁浅到
	// 审批过期后再由恢复循环收敛。悬空的 pending 审批单无害：会话终态后无人核销 token，
	// 命令不会执行，审批单按自身 TTL 过期。
	// 终态写经 convergeTerminal 单源（双起点 + 滞留环节结算同款纪律，批次五百四十四/
	// 五百四十五）：超时路径此前自带双起点，但缺同款结算 ⇒ 成功/失败/超时三条终态路径
	// 「终态写了、滞留环节没收」= 同族两处一种纪律一种没有。
	_, ok := f.convergeTerminalEvent(ctx, db, sess, model.SessionTimedOut, "warn",
		map[string]any{"status": model.SessionTimedOut, "error": contract.ErrSessionDeadline.Error()})
	if !ok {
		if got, gerr := repo.GetSession(ctx, db, sess.SessionID); gerr == nil {
			f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "warn",
				map[string]any{"status": got.Status, "raced": true})
			return got.Status, nil
		}
		return "", ekiterrors.Newf("超时收尾窗口内会话状态已被他路收敛且回读失败: %s", sess.SessionID)
	}
	// 超时即排队明示结算（P1-1/P1-2 同语义：不悬挂）。
	f.Queue().AbandonQueue(ctx, db, sess, repo.InputReasonSessionFailed)
	f.flushFinalizeOutbox(ctx, db)
	return model.SessionTimedOut, nil
}

// failedDiagnosisFallback 失败终态的诊断报告留存（r6 实弹根修）：会话因执行/流程
// 失败落 failed 时，此前的终报是「## 会话失败\n\n<err>」纯壳——诊断链已产出的
// 结论与证据全部被抹掉（r6 single-strong 实弹：heal-execute macOS osascript
// 失败，最终报告 40 字节，诊断/方案报告完整躺在环节表里没人看）。
//
// 取数：环节表按 seq 序，在**成功**的 depth==1 readonly 顶层报告里取信息量最大
// 的一份（结论+证据总长最大——诊断聚合报告 vs 变更管控评估报告，后者体量小）；
// 找不到则不生成（单步直派失败等场景保持旧文案零变化）。失败事实放进：
// 置信度降 low、结论尾注「【会话失败】」、needs_followup、证据末条，并双写
// final_report_json。
func failedDiagnosisFallback(ctx context.Context, db *gorm.DB, sessionID, failMsg string) (string, *string) {
	steps, err := repo.ListStepsBySession(ctx, db, sessionID)
	if err != nil || len(steps) == 0 {
		return "", nil
	}
	var best *model.CaseStep
	var bestRep protocol.Report
	bestScore := 0
	for i := range steps {
		st := &steps[i]
		if st.Status != contract.StepSucceeded || len(st.ReportJSON) == 0 ||
			st.Depth != 1 || st.StepType != "readonly" {
			continue
		}
		var rep protocol.Report
		if jerr := json.Unmarshal(st.ReportJSON, &rep); jerr != nil {
			continue
		}
		if strings.TrimSpace(rep.Conclusion) == "" && len(rep.Evidence) == 0 {
			continue
		}
		score := len([]rune(rep.Conclusion)) + len(rep.Evidence)*50
		if best == nil || score >= bestScore {
			best, bestRep, bestScore = st, rep, score
		}
	}
	if best == nil {
		return "", nil
	}
	note := strings.TrimSpace(failMsg)
	bestRep.Confidence = protocol.ConfidenceLow
	if note != "" {
		if !strings.Contains(bestRep.Conclusion, note) {
			bestRep.Conclusion = strings.TrimSpace(bestRep.Conclusion + "；【会话失败】" + note)
		}
		bestRep.NeedsFollowup = append(bestRep.NeedsFollowup,
			"本轮会话失败（"+note+"）——诊断结论如上，处置未完成，需人工复核后重新发起")
		bestRep.Evidence = append(bestRep.Evidence, protocol.Evidence{
			Tool:           "finalize",
			Snippet:        textutil.TruncEllipsis("会话失败："+note, 200),
			Interpretation: "失败原因（终态留存，不掩盖失败）",
		})
	}
	md := "## 会话失败\n\n" + failMsg + "\n\n---\n\n" + protocol.Render(&bestRep)
	var js *string
	if raw, jerr := json.Marshal(&bestRep); jerr == nil {
		s := string(raw)
		js = &s
	}
	return md, js
}
