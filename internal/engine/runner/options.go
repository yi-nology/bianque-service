package runner

// 批719 A 面：Runner 装配词汇收 4 组（Tooling/Observability/Guards/Persistence）。
//
// 为什么收：30 个体 With* 是字段级原语——组合根（cmd buildRunner）的长链把
// 「哪些字段属于哪个领域」的记忆全留给读代码的人（上帝对象病灶之二）。4 组
// 结构体让装配知识按领域成块可见；个体 With* **保留**为原语（包内测试 59 处
// 细粒度调用零改动，组 setter 内部也复用它们——单源不复制赋值逻辑）。
//
// 语义约定：**零值=不改**（只应用非零字段）。组合根总在新鲜 Runner 上装配，
// 故 bool 的 false-跳过 ≡ 显式置 false（缺省即 false）；配对参数（Audit 门+
// emitter、BYO 三件、SpawnQuota 三件）按「任一非零即整组应用」，与个体 setter
// 的无条件调用逐字等价（双 nil 调用本就是 no-op）。

import (
	"context"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-kernel/scheduling"
	"github.com/yi-nology/goagent-kernel/sideeffect"
	"github.com/yi-nology/goagent-runtime/trace"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// ToolingOptions 工具与调用面装配组：技能/超时/内置与 URL server 面/预算与
// 掩码/MCP 禁用活读/per-request extra_body。
type ToolingOptions struct {
	Skills            *skills.Library
	SkillOverrides    map[string][]string
	ToolTimeout       time.Duration
	BuiltinRegistry   map[string]tool.BaseTool
	URLServers        map[string]bool
	URLConcurrency    map[string]string
	ServerBudgets     map[string]int
	SkillListBudget   int
	SkillContentCap   int
	ArtifactsBudget   int
	MCPDisabled       map[string]bool
	MCPDisabledFunc   func() map[string]bool
	OutputBudget      int
	SpillRoot         string
	SpillTTL          time.Duration
	OutputMasking     bool
	ThinkingExtraBody map[string]any
	FastExtraBody     map[string]any
}

// WithTooling 应用工具与调用面装配组（零值字段跳过）。
func (r *Runner) WithTooling(o ToolingOptions) *Runner {
	if o.Skills != nil {
		r.WithSkills(o.Skills)
	}
	if o.SkillOverrides != nil {
		r.WithSkillOverrides(o.SkillOverrides)
	}
	if o.ToolTimeout != 0 {
		r.WithToolTimeout(o.ToolTimeout)
	}
	if o.BuiltinRegistry != nil {
		r.WithBuiltinRegistry(o.BuiltinRegistry)
	}
	if o.URLServers != nil {
		r.WithURLServers(o.URLServers)
	}
	if o.URLConcurrency != nil {
		r.WithURLConcurrencyModes(o.URLConcurrency)
	}
	if o.ServerBudgets != nil {
		r.WithServerBudgets(o.ServerBudgets)
	}
	if o.SkillListBudget != 0 || o.SkillContentCap != 0 {
		r.WithSkillBudget(o.SkillListBudget, o.SkillContentCap)
	}
	if o.ArtifactsBudget != 0 {
		r.WithArtifactsBudget(o.ArtifactsBudget)
	}
	if o.MCPDisabled != nil {
		r.WithMCPDisabled(o.MCPDisabled)
	}
	if o.MCPDisabledFunc != nil {
		r.WithMCPDisabledFunc(o.MCPDisabledFunc)
	}
	if o.OutputBudget != 0 || o.SpillRoot != "" || o.SpillTTL != 0 {
		r.WithBudgetConf(o.OutputBudget, o.SpillRoot, o.SpillTTL)
	}
	if o.OutputMasking {
		r.WithOutputMasking(true)
	}
	if o.ThinkingExtraBody != nil || o.FastExtraBody != nil {
		r.WithExtraBody(o.ThinkingExtraBody, o.FastExtraBody)
	}
	return r
}

// ObservabilityOptions 观测面装配组：用量出口/spawn 事件出口/trace 投影。
type ObservabilityOptions struct {
	UsageSink      func(llm.UsageRecord)
	SpawnSink      SpawnEventSink
	TraceCollector *trace.Collector
}

// WithObservability 应用观测面装配组（零值字段跳过）。
func (r *Runner) WithObservability(o ObservabilityOptions) *Runner {
	if o.UsageSink != nil {
		r.WithUsageSink(o.UsageSink)
	}
	if o.SpawnSink != nil {
		r.WithSpawnSink(o.SpawnSink)
	}
	if o.TraceCollector != nil {
		r.WithTraceCollector(o.TraceCollector)
	}
	return r
}

// GuardOptions 闸面装配组：身份守卫/专家闸/spawn 容量与配额/调用账本/副作用
// 闸/操作审计门/路由等待留痕。
type GuardOptions struct {
	GuardEnabled       bool
	ExpertGate         func(ctx context.Context, slug string) bool
	SpawnCapacity      int
	SpawnQuotaStore    scheduling.QuotaStore
	SpawnQuotaResource string
	SpawnQuotaLimit    int
	InvocationJournal  invocation.Store
	EffectGate         sideeffect.Store
	AuditGate          *policy.Gate
	AuditEmit          func(req RunRequest, toolName string, dec policy.Decision)
	NoWaitEmit         func(req RunRequest, toolName string, kind, param, value string)
}

// WithGuards 应用闸面装配组（零值字段跳过；配对参数任一非零即整组应用）。
func (r *Runner) WithGuards(o GuardOptions) *Runner {
	if o.GuardEnabled {
		r.WithGuardEnabled(true)
	}
	if o.ExpertGate != nil {
		r.WithExpertGate(o.ExpertGate)
	}
	if o.SpawnCapacity != 0 {
		r.WithSpawnCapacity(o.SpawnCapacity)
	}
	if o.SpawnQuotaStore != nil {
		r.WithSpawnQuota(o.SpawnQuotaStore, o.SpawnQuotaResource, o.SpawnQuotaLimit)
	}
	if o.InvocationJournal != nil {
		r.WithInvocationJournal(o.InvocationJournal)
	}
	if o.EffectGate != nil {
		r.WithEffectGate(o.EffectGate)
	}
	if o.AuditGate != nil || o.AuditEmit != nil {
		r.WithAudit(o.AuditGate, o.AuditEmit)
	}
	if o.NoWaitEmit != nil {
		r.WithNoWaitGuard(o.NoWaitEmit)
	}
	return r
}

// PersistenceOptions 注入/持久面装配组：任务清单/记忆召回/会话引擎/自带凭证链。
type PersistenceOptions struct {
	TodoStore    TodoStore
	MemoryRecall func(sessionID, host, cluster string) string
	Engine       *runtimeface.Engine
	BYOResolver  BYOResolver
	BYOCache     *llm.BYOCache
	BYOWarn      func(format string, args ...any)
}

// WithPersistence 应用注入/持久面装配组（零值字段跳过；BYO 三件按 resolver
// 非零整组应用——与个体 WithBYO 的无条件调用等价）。
func (r *Runner) WithPersistence(o PersistenceOptions) *Runner {
	if o.TodoStore != nil {
		r.WithTodoStore(o.TodoStore)
	}
	if o.MemoryRecall != nil {
		r.WithMemoryRecall(o.MemoryRecall)
	}
	if o.Engine != nil {
		r.WithEngine(o.Engine)
	}
	if o.BYOResolver != nil {
		r.WithBYO(o.BYOResolver, o.BYOCache, o.BYOWarn)
	}
	return r
}
