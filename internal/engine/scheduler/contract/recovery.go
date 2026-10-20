package contract

// 收尾面与恢复面的跨簇契约。
//
// 恢复簇（recovery）回答「进程崩了/被取消了/被接管了，之后怎么把会话收敛掉」——
// 协作式取消注册表、启动锚点、三条中断收敛路径。
// 收尾面（finalize）回答「一轮跑完了怎么落终态」。
// 两者互为对方的消费者：恢复面收尾时借收尾面落终态，收尾面在取消/接管路径上
// 借恢复面的取消注册表。

import (
	"context"
	"time"

	"gorm.io/gorm"

	hdrain "github.com/yi-nology/agent-harness/drain"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/protocol"
)

// DetachTurnCtx 轮次 ctx 与根 ctx 取消脱钩（批次二百九十四）：值保留、取消传播切断。
//
// DrainTimeout<0 时原样返回（存量语义）。
//
// 为什么进契约包：编排面（HandleTask 首段）与恢复面（恢复已批准会话）都要它——
// 脱钩语义是「轮次不该被根 ctx 的取消打断」，属跨簇共享的生命周期约定。
func DetachTurnCtx(ctx context.Context, drainTimeout time.Duration) context.Context {
	return hdrain.DetachCtx(ctx, drainTimeout)
}

// Queue 输入队列面窄接口（排队续跑 + 预算闸）：收尾面与恢复面消费。
//
// 队列簇（queue 子包）只依赖本包与 model/repo——它本身已独立成包，故本接口是
// 「上层看队列」的唯一窗口：方法集按收尾面/恢复面的真实调用面收敛。
type Queue interface {
	// QueuedInputs 本会话待消费排队条目。
	QueuedInputs(ctx context.Context, sessionID string) []model.SessionInput
	// AbandonQueue 放弃排队条目（会话失败/终态时清算）。
	AbandonQueue(ctx context.Context, db *gorm.DB, sess *model.Session, reason string)
	// BudgetState 自动续跑预算状态（是否还有预算、耗尽原因）。
	BudgetState(sess *model.Session) (string, bool)
	// FinalizeBudgetExhausted 预算尽的收敛（本轮产物保留落报告 + 终态 + 需人工跟进）。
	FinalizeBudgetExhausted(ctx context.Context, db *gorm.DB, sess *model.Session,
		final *protocol.Report, reason string) (string, error)
	// InterruptedStepsNote 中断环节说明（写进终报正文）。
	InterruptedStepsNote(ctx context.Context, db *gorm.DB, sessionID string, includeRunning bool) string
}

// Finalizer 收尾面窄接口（会话终态落库）：恢复面消费。
//
// 恢复面在收敛中断会话时借收尾面落终态（不自己写终态——终态协议单源在收尾面）。
type Finalizer interface {
	// FinalizeCancelled 取消路径收尾（终态 + 终报 + 排队清算）。
	FinalizeCancelled(db *gorm.DB, sess *model.Session, extra map[string]any)
	// FinalizeSteered 接管路径收尾（终态 + 终报 + 排队清算）。
	FinalizeSteered(ctx context.Context, db *gorm.DB, sess *model.Session) (string, error)
	// FinalizeTimedOut 超时路径收尾（timed_out 终态，先于停机分支）。
	FinalizeTimedOut(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error)
	// FinalizeTaskError 编排失败收尾（按 Cause 四分：接管/取消/超时/停机）。
	FinalizeTaskError(ctx context.Context, db *gorm.DB, sess *model.Session, err error) (string, error)
	// FinalizeTaskSuccess 编排成功收尾（终态 + 排队续跑 + 目标驻留 + needs_review 复核）。
	FinalizeTaskSuccess(ctx context.Context, db *gorm.DB, sess *model.Session, final *protocol.Report) (string, error)
}
