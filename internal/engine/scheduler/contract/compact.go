package contract

// 上下文打包面（compact 簇）的跨簇契约。
//
// compact 簇回答「喂进 LLM 的上下文是什么」——跨轮历史装配、结论滚动压缩、报告增量
// 流、用量计价。压缩、拼装、流式下发、计量四件事共用同一份依赖集与同一批助手
// （折叠触发判据、压缩面存储、usage 锚定），拆开会把它们摊成四个文件互相调用。

import (
	"context"

	"gorm.io/gorm"

	akllm "github.com/oagentkit/llm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Compactor 上下文打包面窄接口：编排面（历史装配 / 覆写前折叠 / 报告增量流）与
// 用量面（计价）消费。
//
// 方法集按**真实跨簇调用面**收敛：
//   - DialogueHistory：跨轮对话历史装配（编排面首段消费）；
//   - FoldHistoryOnOverwrite：FinalReport 覆写前折叠旧结论（四路收尾各调一次）；
//   - StreamReportDeltas：定稿报告分片发布（SSE 真打字机）；
//   - PriceOf：按模型名估成本并返回计价状态（用量事件出口）；
//   - CompactNow：手动压缩（页面「立即压缩」，控制台公开面）。
//
// 簇内私有面（压缩环节构造、工具发现精选、阈值常量）**不进接口**。
type Compactor interface {
	// DialogueHistory 跨轮对话历史（此前各轮用户输入 + 压缩面槽位 + 上一轮系统结论）。
	DialogueHistory(ctx context.Context, sess *model.Session, curInput string) string
	// FoldHistoryOnOverwrite FinalReport 覆写前把旧结论折叠进压缩面（best-effort）。
	FoldHistoryOnOverwrite(db *gorm.DB, sess *model.Session)
	// StreamReportDeltas 定稿报告按行边界分片发布（节奏由真实网络到达驱动）。
	StreamReportDeltas(ctx context.Context, sessionID, caseID, markdown string)
	// PriceOf 按模型名匹配定价表估算单次调用成本，并返回计价状态
	// （「价格未知」与「成本为 0」不可区分——前者是账目缺口）。
	PriceOf(model string, prompt, completion int) (float64, akllm.PriceStatus)
	// CompactNow 手动强制压缩一轮（无视压力阈值；失败响亮返回）。
	CompactNow(ctx context.Context, db *gorm.DB, sessionID string) (bool, string, int, error)
}

// PressureGauge 压力高水位闸（usage 锚定）：压缩面预折叠的触发条件之一。
//
// 为什么是接口而不是直接用 pressure 包的具体类型：压力面是独立簇，压缩面只该
// 问「上一请求是否已顶到窗口」这一个问题——窄接口让两簇之间没有实现依赖。
type PressureGauge interface {
	// PressureHot usage 锚定证明上一请求已顶到窗口高水位（读取失败恒 false）。
	PressureHot(ctx context.Context, db *gorm.DB, sessionID string) bool
}
