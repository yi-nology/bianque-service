package finalize

// 成功收尾面的**顺序契约**判据（2026-10-22 生产环境实弹补）。
//
// # 事故本体（生产实弹，不是推理）
//
// 生产环境上一个真实巡检会话（sess-1022-4bxbnew2）：7 个专家环节全部 succeeded、
// 终报 29490 字符**已落库**、SSE 分片下发 169 片全部发出，但会话
// **永久滞留在 running**（无 `session_finished` 事件、`turn_ended` 的 status 谎报
// failed、DB 与事件面不一致）。
//
// 根因（容器日志逐字）：
//
//	成功收尾终态落库失败 session=sess-1022-4bxbnew2: context deadline exceeded
//	SELECT * FROM "bq_session" ... err=context deadline exceeded
//
// 成功收尾的写序列里，**SSE 报告分片下发排在终态落库之前**（40ms/片 × 169 片
// ≈ 6.8 秒），而 `dctx` 是 `DetachedCtx()`（**5 秒超时**）⇒ 分片下发完预算已耗尽
// ⇒ 随后的 `UpdateSessionStatus(running→succeeded)` 被 ctx 取消
// ⇒ **静默 0 行**（GORM 在 ctx 取消时不一定带 error）⇒ 随后的回读同样失败
// ⇒ 报「收尾窗口内会话状态已被他路收敛且回读失败」⇒ 终态永落不下去。
//
// # 本用例钉的是什么
//
// **决策点**：分片下发发生的**那一刻**，库里 status 必须**已经是** `succeeded`。
// 钉在决策点（而不是辅助函数）⇒ 变异「把两段调换回来」立刻变红。
//
// 形态选择：不用「等 6.8 秒」复现生产耗时（慢且脆），而是让 fake Compactor
// 在分片时刻**读一次库**并记录当时 status —— 顺序对错**当场可判**。
//
// 附带钉住：终态落库用的 ctx 预算必须**宽于** SSE 分片的可能耗时
// （`contract.DetachedFinalizeCtx` 30s vs 分片 40ms/片）⇒ 否则慢库上仍会重现。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	akllm "github.com/oagentkit/llm"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ── fake 依赖 ──────────────────────────────────────────────────────────

// fakeCompactor 在 StreamReportDeltas 里读一次库，记录**分片时刻**的 status。
type fakeCompactor struct {
	contract.Compactor
	db             *gorm.DB
	statusAtStream string
	streamed       bool
}

func (c *fakeCompactor) FoldHistoryOnOverwrite(db *gorm.DB, sess *model.Session) {}

func (c *fakeCompactor) StreamReportDeltas(ctx context.Context, sessionID, caseID, markdown string) {
	c.streamed = true
	if c.db == nil {
		return
	}
	var st string
	_ = c.db.Model(&model.Session{}).Where("session_id = ?", sessionID).
		Pluck("status", &st).Error
	c.statusAtStream = st
}

func (c *fakeCompactor) PriceOf(model string, prompt, completion int) (float64, akllm.PriceStatus) {
	return 0, akllm.PriceUnpriced
}

// fakeQueue 缺省队列面恒空（无排队条目 ⇒ 走常规成功收尾路径）；rows 非空时供
// 接管臂用例注入排队条目。
type fakeQueue struct {
	contract.Queue
	rows []model.SessionInput
}

func (q *fakeQueue) QueuedInputs(ctx context.Context, sessionID string) []model.SessionInput {
	// 模拟真实 GORM：已取消 ctx 的查询直接中止返回空。错误收尾臂曾用取消后的
	// 编排 ctx 读队列 ⇒ 误判「接管条目已消费」⇒ failed + abandon（2026-12-05
	// 生产实弹）；本桩让该回归在单测可复现。
	if ctx.Err() != nil {
		return nil
	}
	return q.rows
}

func (q *fakeQueue) AbandonQueue(ctx context.Context, db *gorm.DB, sess *model.Session, reason string) {
}

func (q *fakeQueue) BudgetState(sess *model.Session) (string, bool) { return "", false }

func (q *fakeQueue) FinalizeBudgetExhausted(ctx context.Context, db *gorm.DB, sess *model.Session,
	final *protocol.Report, reason string) (string, error) {
	return model.SessionSucceeded, nil
}

func (q *fakeQueue) InterruptedStepsNote(ctx context.Context, db *gorm.DB, sessionID string, includeRunning bool) string {
	return ""
}

// fakeVerifier 目标核验面：未达成、也不续跑（交回收尾面正常落终态）。
type fakeVerifier struct{ contract.Verifier }

func (v *fakeVerifier) GoalContinuationPrompt(tgt *model.SessionTarget, sess *model.Session) string {
	return ""
}

func (v *fakeVerifier) TryGoalContinuation(ctx context.Context, db *gorm.DB, sess *model.Session,
	orchestraCtx context.Context, finalReport string, seq int) (string, bool, error) {
	return "", false, nil
}

// fakePublisher 只记事件，不落库。
type fakePublisher struct{ contract.Publisher }

func (p *fakePublisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
}

func (p *fakePublisher) StepFinished(sessionID, caseID string, stepID uint64, agent, status string) {}

func (p *fakePublisher) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
}

// fakeCore 组装 Core。
type fakeCore struct {
	comp  *fakeCompactor
	queue contract.Queue
	verif contract.Verifier
	pub   contract.Publisher
}

func (c *fakeCore) Deps() *contract.Deps               { return &contract.Deps{} }
func (c *fakeCore) Logf(format string, args ...any)    {}
func (c *fakeCore) LogWarn(format string, args ...any) {}
func (c *fakeCore) Publisher() contract.Publisher      { return c.pub }
func (c *fakeCore) Compactor() contract.Compactor      { return c.comp }
func (c *fakeCore) Queue() contract.Queue              { return c.queue }
func (c *fakeCore) Verifier() contract.Verifier        { return c.verif }

// ── 用例 ──────────────────────────────────────────────────────────────

// TestFinalizeSuccessStatusSettledBeforeReportStream 终态必须先于 SSE 分片落库。
func TestFinalizeSuccessStatusSettledBeforeReportStream(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-order-probe", CaseID: "c1", Status: model.SessionRunning}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	comp := &fakeCompactor{db: db}
	core := &fakeCore{comp: comp, queue: &fakeQueue{}, verif: &fakeVerifier{}, pub: &fakePublisher{}}
	f := New(core)

	final := &protocol.Report{Summary: "巡检完成"}
	status, ferr := f.FinalizeTaskSuccess(context.Background(), db, sess, final)
	if ferr != nil {
		t.Fatalf("成功收尾不应报错: %v", ferr)
	}
	if status != model.SessionSucceeded {
		t.Fatalf("收尾返回终态应为 succeeded，实际 %q", status)
	}
	if !comp.streamed {
		t.Fatal("SSE 分片下发应被调用")
	}
	// ⬇️ 决策点断言：分片下发那一刻，终态**必须已落**。
	if comp.statusAtStream != model.SessionSucceeded {
		t.Fatalf("SSE 分片下发时终态应已是 succeeded（分片是展示面，不得排在状态收敛面之前），"+
			"实际分片时刻 status=%q —— 这正是 生产环境事故形态：分片吃光 ctx 预算 ⇒ "+
			"终态 UPDATE 静默 0 行 ⇒ 会话永久滞留 running", comp.statusAtStream)
	}
	// 终态确实落库（不只是"那一刻是"）。
	var st string
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Pluck("status", &st).Error; err != nil {
		t.Fatal(err)
	}
	if st != model.SessionSucceeded {
		t.Fatalf("库内终态应为 succeeded，实际 %q", st)
	}
}

// TestDetachedFinalizeCtxBudgetExceedsReportStreamBudget 终态落库 ctx 的预算必须
// 宽于 SSE 分片的可能耗时——否则慢库上仍会重现「预算被展示面吃光」。
//
// 生产算式：40ms/片 × 169 片 ≈ 6.8 秒 > 旧预算 5 秒 ⇒ 必现。
// 本例取一份**大报告**的片数上限做算式（不真等 6.8 秒）。
func TestDetachedFinalizeCtxBudgetExceedsReportStreamBudget(t *testing.T) {
	// 生产实弹的报告规模 → 片数（40ms/片）。
	const productionChunks = 169
	const interval = 40 * time.Millisecond
	streamBudget := time.Duration(productionChunks) * interval
	if streamBudget <= 5*time.Second {
		t.Fatalf("算式前提失效：%d 片 × %v = %v，应大于旧预算 5s", productionChunks, interval, streamBudget)
	}

	ctx, cancel := contract.DetachedFinalizeCtx()
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("终态落库 ctx 必须是带 deadline 的（脱离编排 ctx 的取消连坐）")
	}
	remaining := time.Until(deadline)
	if remaining <= streamBudget {
		t.Fatalf("终态落库 ctx 预算 %v 必须宽于 SSE 分片最坏耗时 %v（生产 169 片 × 40ms）——"+
			"否则分片下发仍能吃光预算、终态 UPDATE 仍会静默 0 行", remaining, streamBudget)
	}
}
