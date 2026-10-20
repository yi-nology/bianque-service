package contract

import (
	"context"

	"github.com/oagentkit/rag"
	"github.com/yi-nology/agent-harness/policy"
)

// ── 宿主面 ────────────────────────────────────────────────────────────

// Base 宿主基础能力面：各簇向宿主索取的最小公共部分（依赖集 + 日志出口）。
//
// 为什么日志也进契约：日志是**副作用出口**，簇内任何一次失败留痕都要走宿主——
// 簇自持 logger 会让「同一事件在两个出口各打一次」成为可能（分叉即漏）。
//
// 纪律：实现方只能是宿主（*Scheduler 或其适配器）——本包不放任何实现。
type Base interface {
	// Deps 当前生效依赖集（指针语义：读侧不拷贝，避免大结构体复制）。
	Deps() *Deps
	// Logf 错误档日志（引擎侧告警出口）。
	Logf(format string, args ...any)
	// LogWarn 告警档日志（降级/回落这类「已自愈但需留痕」的场景）。
	LogWarn(format string, args ...any)
}

// PublisherAware 编排簇的公共索取面：宿主基础能力 + 事件出口。
//
// 为什么单独抽一个组合而不是让每个簇各自内嵌：编排面十来个簇**都要发事件**
// （Pub/StepFinished 是跨簇最热依赖，110+ 调用点），逐个内嵌两个接口会
// 让每个簇的 Core 声明都长一样——组合接口把这份重复收在一处，
// 新增编排簇时直接内嵌它。
type PublisherAware interface {
	Base
	// Publisher 事件发布面（跨簇最热依赖）。
	Publisher() Publisher
}

// Canceller 会话取消面（取消原因沿生命周期传播；队列与恢复都消费它）。
type Canceller interface {
	// CancelCause 取消会话并附带原因；返回是否命中该会话。
	CancelCause(sessionID string, cause error) bool
}

// DroppedCounter 丢事件累计面（事件落库失败即丢，计数与调度器同生命周期）。
type DroppedCounter interface {
	// Dropped 返回丢事件累计并自增 1（原子语义内聚在宿主）。
	Dropped() int64
}

// ── 簇间能力面（消费者侧窄接口）────────────────────────────────────────

// Publisher 事件发布面：脱敏 → 落库 → 总线广播 → Hub 直投，三出口同源。
//
// 跨簇最热的依赖（60+ 调用点）——故本接口是**跨包契约的第一公民**：
// 任何簇要发事件，只需认这两个方法，不认 publisher 的实现。
type Publisher interface {
	// Pub 会话/环节事件主出口（载荷脱敏在落库与 SSE 同一处完成）。
	Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any)
	// StepFinished 环节收口事件（step_finished）：前端据此即时刷新环节状态/耗时。
	StepFinished(sessionID, caseID string, stepID uint64, agent, status string)
	// Publish 旁路面事件出口（watchdog 配对泄漏告警等）：复用同一脱敏落库+SSE 广播路径，
	// 避免旁路组件各自拼 InsertEvent+Broadcast（脱敏语义分叉）。
	Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any)
	// PublishOperationAudited 工具面审计事件出口（runner auditEmitter 回调）。
	PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
		dec policy.Decision, mode policy.Mode)
	// Gate 操作审计门缺省兜省（未装配 PolicyGate 时给内置 confirm 语义基座）。
	Gate() *policy.Gate
}

// IntentFace 意图路由面：宿主装配的路由器能力（决策链 + 槽位探针 + 显式路由词）。
//
// 为什么是接口而不是具体类型：装配集 Deps 位于本包，而路由器实现位于 intent 包
// （intent 依赖本包的 Decision/Slots）——具体类型会成环，接口面是唯一无环解。
type IntentFace interface {
	// Classify 分类判定（追问轮走 history 面）。
	Classify(ctx context.Context, input string, history ...string) Decision
	// ClassifyPinned 粘性钉住面分类（候选受限）。
	ClassifyPinned(ctx context.Context, input, pinned string, history ...string) Decision
	// HasExplicitRouteWord 输入含显式路由词（复合短语）。
	HasExplicitRouteWord(lower string) bool
	// ResolveClarify 消歧承接：按挂起词表回查落点。
	ResolveClarify(keyword, answer string) (slug, priority string, ok bool)
	// SlotProbe 目标类型槽位探针（词面抓不住的目标表述兜底）。
	SlotProbe(ctx context.Context, input string) (Slots, bool)
	// GeneralistRoutable 当前输入是否可由通用顾问承接。
	GeneralistRoutable(enabled func(string) bool) bool
	// Enabled 当前插拔视图的命中判定函数（nil = 全启用）。
	Enabled() func(string) bool
	// SetSemanticFace 语义面装配/重建（nil embedder = 卸载；治理热应用缝）。
	SetSemanticFace(embedder rag.Embedder, minScore float64, queryInstr string) error
}
