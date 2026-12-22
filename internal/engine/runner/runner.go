// Package runner LLM agent 运行时：prompt 组装 → 工具绑定 → agentrun ReAct → 协议校验（Phase① §4.2）。
package runner

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"
	"github.com/oagentkit/agent/agentrun"
	"github.com/oagentkit/agent/roundguard"
	"github.com/oagentkit/guardx/logredact"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	skill "github.com/oagentkit/skillkit/skill"
	"github.com/oagentkit/textx/textutil"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"github.com/oagentkit/toolgate/policy"
	"github.com/oagentkit/tools/ptc"
	"github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-kernel/protocol"
	"github.com/yi-nology/goagent-kernel/sideeffect"
	"github.com/yi-nology/goagent-runtime/trace"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/oagentkit/llm/obsx"
)

// RunRequest 单次 agent 运行输入。
type RunRequest struct {
	AgentSlug   string
	CaseID      string
	SessionID   string
	Depth       int
	StepID      uint64            // 归属环节（llm_usage 归因用）
	Instruction string            // 上游蒸馏委派指令（数据字段）
	Host        string            // 目标机
	Cluster     string            // 集群名（K8s 目标二态，与 Host 互斥；记忆召回的第二锚点）
	PolicyMode  string            // 会话执行策略模式（空=confirm；操作审计门裁决入参，spec 2026-09-14）
	Artifacts   []protocol.Report // 上游蒸馏产物（数据）
	// ArtifactsView 上游产物注入视图档位（批次一百二十八）：空/standard=摘要档；
	// evidence=证据增强档（合议裁决专用，见 artifacts_view.go）。未知值按 standard。
	ArtifactsView string
	// PinnedSkills 本步钉扎技能名（链 agent 节点 skill 字段，spec 2026-09-30-chain-
	// skill-pin）：assembleSegs 强制 static 全文注入（skills_pinned 段），无视挂摘/
	// 运行模式——链步骤的确定程序优先于专家自由裁量。
	PinnedSkills []string
	// SpawnScope 派生子代理锚点后缀（批739d）：dispatch_explore/dispatch_agent 的子代理
	// 经 runSpawned 携带 spawn_id，invocationScope 给引擎快照锚点追加 `#spawn:<id>` 后缀
	// ——多路并行子代理各自独立 Loop/序号闸/快照行，不再互踩「编排进度快照序号回退」。
	// 空=无后缀（主环/调度器直派存量行为不变）。事件面 SessionID 仍是裸会话 ID（前端
	// 时间线归属不变），仅引擎锚点分键。
	SpawnScope  string
	OnEvent     func(agentrun.Event)
	OnWarn      func(warns []string)    // 协议 warn（snippet 超长/缺数据点等）——放行但留痕
	OnViolation func(IdentityViolation) // 身份守卫违规回调（守卫开启时必填；来自并行工具 goroutine，消费方自行加锁）
	Thinking    string                  // 会话级思考档位（P2-4）：auto|on|off，空=auto——llm.Resolve 按档位选模型链	// ModelProfile 会话级选模档案名（批次二百五十二，spec dialog-zcode-alignment §3）：
	// 非空且已装配=恒该档案链（压过 thinking；裁决 slug 治理件除外）；悬空=Resolve 按
	// thinking 规则回落，调度侧 model_fallback 事件显形。空=平台角色路由（存量行为）。
	ModelProfile string
	// CustomInstruction 会话级自定义设定（批次二百三十五「灵魂设定」）：用户为本会话写的
	// 偏好与要求，assembleSegs 在专家 prompt 后、防线段前注入「会话设定」段（空=零注入零漂移）。
	CustomInstruction string
	// OnContext 上下文构成测量回调（批次八十一，ContextRing 数据源）：assemble+工具面
	// 就绪后回调一次，键=段名（soul/prompt/defense/skills/skills_list/memory/env_notes/
	// todo/query/tools）值=字符数。nil=未装配（存量行为）。
	OnContext func(segs map[string]int, model string, window int)
	// OnPtcRun 程序化工具编排明细回调（批三百零五）：run_program 执行完回账目（调用
	// 清单/预算余量/中断原因），调度器发 ptc_run 事件；nil=不发。
	OnPtcRun func(res ptc.Result)
	// OnRequestSnapshot 模型可见请求存档回调（批次二百八十六，对标 deepseek-harness
	// 「model-visible means logged」）：装配完成后回调实际发给模型的 system+query 全文
	//（含 todo 提醒/工具缺失声明等最终追加段；工具 schema 不入档——其体积已在
	// context_composition 的 tools 段计量）。nil=未装配（存量行为）。落库与会话保留
	// 修剪由回调方负责（scheduler.requestSnapshotSink → repo.SaveRequestSnapshot）。
	OnRequestSnapshot func(system, query string)
	// OnRetryAttempt 协议级重试留痕回调（批次二百九十五，dsh assistant/attempt 等价
	// 物）：首跑失败决定回喂重试时回调一次（reason=失败原因摘要）——调度器侧发布
	// attempt_retried 事件（warn 级），时间线可解释「两段近似重复环节」。nil=静默
	// （存量行为）。agentkit 内部 LLM 调用级重试不经本回调（实现侧在 agentkit）。
	OnRetryAttempt func(reason string)
	// OnAgentLoop loop 路径观测回调（测试与指标面数据源）：loop 是唯一执行
	// 路径（批715 回落已删），装配成功即回调一次（status/rounds/toolCalls
	// 为实测值）。nil=静默。
	OnAgentLoop func(status string, rounds, toolCalls int, used bool)
	// OnMemoryRecall 记忆召回回调（批次一百三十五，「诊断大脑」海马区数据源）：分层
	// 记忆召回装配非空时回调一次，传召回块原文（含段头）——调度器侧发布 memory_recalled
	// 事件（chars/preview）。nil=静默（存量行为）。
	OnMemoryRecall func(block string)
	// OnTodos 任务清单变更回调（执行进程浮层数据源）：todo_plan 全量替换成功后回调，
	// 传替换后的完整清单。nil=静默（存量行为）。发布走调度器 s.pub（落库+SSE 同一出口）。
	OnTodos func(todos []Todo)
	// ChartsHook 每次工具调用合成图表回调（刀2：tool_result 事件 payload 增 charts
	// 字段，前端工具卡图形化数据源）。nil=静默。图表仍照常进 collector 由 Merge 并入
	// 报告（模型自有图优先语义不变）。
	ChartsHook func(tool string, charts []protocol.ChartSpec)
	// render 本次 Run 的图表规则收集器（Run 内部按 Registry 规则创建；测试零值=nil）。
	render *renderCollector
}

// Runner agent 运行时。
type Runner struct {
	reg       *agents.Registry
	pool      *agentkitmcp.Pool // 可为 nil（无 MCP 场景/mock 模式）
	todoStore TodoStore         // 会话任务清单（批次四十八；缺省进程内，水平扩展经 WithTodoStore 换 PG 后端）
	models    *llm.ModelRouter
	// byo 用户自带 LLM 端点（批次二百五十七，spec dialog-zcode-alignment §6 挂账清偿）：
	// resolver=组合根注入的凭证解析缝（解密+存在/启用+使用作用域校验一体，engine 不
	// 依赖 credentials——policy 红线同 http_query 打法）；cache=执行期链缓存；
	// warn=装配失败留痕缝（组合根注日志；nil=静默）。resolver 未注入=站点未启用 BYO
	// 面（cred: 档案选链点如实回落缺省链）。
	byo            *byoState
	skills         *skills.Library     // 可为 nil；def.Skills 声明的技能全文静态注入系统提示
	skillOverrides map[string][]string // 页面挂摘覆盖（nil=无覆盖，用文件基座）
	mcpDisabled    map[string]bool     // 页面禁用的 MCP server（nil=无；命中即工具不可见）
	// mcpDisabledOf 禁用集**活读**缝（批718）：组合根闭包读 snapStore 活快照——
	// 页面启停（bq_mcp_toggle）经快照换新即刻生效，新旧 Runner 都跟活
	// （与 WithExpertGate 同款；静态 mcpDisabled=测试注入形态，两者并集）。
	mcpDisabledOf   func() map[string]bool
	builtinRegistry map[string]tool.BaseTool // 平台内置工具注册表（名→工具；server:platform 授予解析源）
	urlServers      map[string]bool          // url 模式 server 集（批次五十三续）
	urlConcurrency  map[string]string        // url server 并发档 serial|annotations|concurrent（批次五十六；nil=全 serial 兼容旧装配）
	serverBudgets   map[string]int           // per-server 输出预算覆盖（批次五十六 B；0=跟全局，负=关）
	toolTimeout     time.Duration            // 单次 MCP 工具调用超时（mcp.tool_timeout；0=缺省 2m）
	// noWaitLimits/noWaitEmitter 路由角色阻塞等待闸（方案 §5.4）：阈值与留痕回调。
	// 零值阈值=缺省（nowait.go）；作用域只认 agents.IsRoutingSlug，非路由角色零影响。
	noWaitLimits    noWaitLimits
	noWaitEmitter   func(req RunRequest, toolName string, hit noWaitHit)
	auditGate       *policy.Gate                                               // 操作审计门（nil=未装配，存量行为）
	auditEmitter    func(req RunRequest, toolName string, dec policy.Decision) // 审计留痕回调（调度器经此发 operation_audited）
	usageSink       func(llm.UsageRecord)                                      // 流式用量出口（run.go 装配为 llm_usage 事件+汇总列；nil=不记）
	outputBudget    int                                                        // 单次工具输出预算字节（A4；≤0=关闭）
	spillRoot       string                                                     // 预算溢出落盘根目录（<root>/<sessionID>）
	spillTTL        time.Duration                                              // 存档按龄清理（批三百零一；0=不按龄）
	maskEnabled     bool                                                       // 低敏感掩码回填（A3；默认关）
	guardEnabled    bool                                                       // 身份守卫（默认关；conf identity_guard.enable 注入）
	skillListBudget int                                                        // on_demand 清单注入预算（批次五十三；0=未配置用缺省，负=不限）
	skillContentCap int                                                        // use_skill 全文上限（批次五十三；0=未配置用缺省，负=不限）
	artifactsBudget int                                                        // 上游产物注入视图总预算字节（批次一百二十七；0=未配置用缺省 120KB，负=不限）
	memoryRecall    func(sessionID, host, cluster string) string               // 分层记忆召回（批次八十；批次一百一十五加 sessionID 首参——组合根按会话团队上下文分层召回；nil=未装配）
	spawnSink       SpawnEventSink                                             // spawn 生命周期事件出口（批次二百四十一 R4 笼子四；nil=静默，与 usageSink 同注法）
	spawnCapacity   *spawnCapacityState                                        // spawn 全局并发容量闸（批次五百五十；nil=未装配，由 spawnCapacityState() 补缺省上限 8）
	// expertGate 专家可用闸（批 680 修 P1）：Run 是全链唯一执行入口（调度器直派与
	// spawn 子代理共用）——此前「全局插拔 ∧ 本人作用域」只在调度器契约层拦，spawn
	// 绕过（实测：本人关闭的专家仍可被 dispatch_agent 派出）。组合根注入同一判定；
	// nil=不判（直构单测/极简装配，生产在 buildRunner 统一注入）。
	expertGate func(ctx context.Context, slug string) bool
	// thinkingExtra/fastExtra per-request 请求体扩展映射（批次二百五十八，conf
	// llm.thinking_extra_body/fast_extra_body；nil/空=零注入，思考档维持换链实现）。
	thinkingExtra map[string]any
	fastExtra     map[string]any
	// journal 工具调用账本（批691，kernel invocation.Store）：loop 路径的持久
	// 执行轴账本（执行前落身份、恢复按账本续跑）。nil=不落账本（直构单测/极简
	// 装配），生产由组合根 withInvocationJournal 注入。
	//
	// 残余（如实记，登记为挂账）：账本与副作用闸是**两个机制**，只装账本时
	// 「executing 恢复 ⇒ 重做」那一步仍依赖闸的去重——而 loop 路径的闸是
	// **内存** effect store（storage.NewMem），重做会被真的再执行一遍。该形态
	// 在本仓当前编排下不可达：能留下 executing 的只有「进程死在执行中途」，
	// 而进程死亡后恢复面把会话按失败收敛（不重跑同一环节），同进程内的重试
	// 不会留下 executing（失败/未知都已由账目收口）。**将来若上「环节级跨进程
	// 续跑」，必须先把闸换成持久副作用闸**（kernel sideeffect.Store），否则
	// 这条路径会变成重复施加。
	journal invocation.Store
	// effects 持久副作用闸（批694，kernel sideeffect.Store）：loop 路径工具管线的
	// 「至多施加一次」判据面（执行意图/资源栅栏落库）。nil=沿用内存 effect store
	// （旧行为）。与 journal 配对才闭合崩溃窗口——账本保调用身份、闸保施加一次。
	effects sideeffect.Store
	// spawnCapacityOnce spawnCapacity 缺省装配的懒初始化闸（批691 存量红清除）。
	//
	// 此前 spawnCapacityState() 是「判 nil → 赋值」两步：dispatch_explore 每次并行
	// 起 3 个 goroutine，首轮并发调用会撞成数据竞争（-race 实弹：race detected in
	// TestDispatchExploreSpawnEvents；clean HEAD 复现，非本批引入）。Once 之后写读
	// 有 happens-before；装配期的 With* 写入仍早于任何派发。
	spawnCapacityOnce sync.Once
	// traceC Trace 读模型投影器（批713，runtime v0.9.0 trace 包）：进程级单例，
	// 组合根注入——boot 与 reload 重建的 Runner 共用同一实例（八问按会话聚合，
	// 跨 Runner 重建存续）。nil=不投影（直构单测/极简装配，存量行为逐字不变）。
	traceC *trace.Collector
	// engine 持久会话引擎（批714，runtimeface.Engine）：loop 路径会话的持久
	// 形态——快照/事件落 engine 库（sqlitestore），同锚点续跑，账本/闸沿用
	// 宿主注入面。nil=惰性内存引擎（直构单测/极简装配——整次 Run 一个
	// 内存引擎，与注入面同语义，批715 单路径化）。
	engine *runtimeface.Engine
}

// NewRunner 构造。
func NewRunner(reg *agents.Registry, pool *agentkitmcp.Pool, models *llm.ModelRouter) *Runner {
	return &Runner{reg: reg, pool: pool, models: models, todoStore: NewMemTodoStore()}
}

// WithToolTimeout 注入 MCP 工具调用统一超时（mcp.tool_timeout；≤0 用缺省 2m）。
func (r *Runner) WithToolTimeout(d time.Duration) *Runner {
	if d > 0 {
		r.toolTimeout = d
	}
	return r
}

// WithTodoStore 注入跨副本任务清单后端（批次四十九：水平扩展下轮次可能落在任一
// 副本，进程内清单会随副本漂移丢失——PG 单行存储让任一副本的认领轮读到同一份计划）。
func (r *Runner) WithTodoStore(s TodoStore) *Runner {
	if s != nil {
		r.todoStore = s
	}
	return r
}

// ToolTimeout 当前配置的单次工具调用超时（调度器真执行路径与采集面共用同一配置；未配置=0，由 WithTimeoutFor 回落缺省）。
func (r *Runner) ToolTimeout() time.Duration { return r.toolTimeout }

// WithSkills 注入技能库（链式）。
func (r *Runner) WithSkills(lib *skills.Library) *Runner {
	r.skills = lib
	return r
}

// WithGuardEnabled 开关身份守卫（conf identity_guard.enable；默认关）。
func (r *Runner) WithGuardEnabled(b bool) *Runner {
	r.guardEnabled = b
	return r
}

// WithMCPDisabled 注入运行时禁用的 MCP server 集（链式；页面启停）。
// 测试注入形态；生产活读走 WithMCPDisabledFunc（批718），两者并集。
func (r *Runner) WithMCPDisabled(m map[string]bool) *Runner {
	r.mcpDisabled = m
	return r
}

// WithMCPDisabledFunc 注入禁用集的**活读**缝（链式；批718）：闭包每次派发时读
// 当前值（组合根读 snapStore 活快照）——页面启停经快照换新即刻在授予面/直调面
// 生效，无需重建 Runner，新旧 Runner 都跟活（与 WithExpertGate 同款纪律）。
// 返回的 map 只读（调用方不得改写；快照换新=换新 map 不原地改）。
func (r *Runner) WithMCPDisabledFunc(fn func() map[string]bool) *Runner {
	r.mcpDisabledOf = fn
	return r
}

// WithExpertGate 注入专家可用闸（链式；组合根=全局插拔 ∧ 本人作用域）。
// nil=不判：直构单测与极简装配保持旧行为；生产由 buildRunner 统一注入，不可漏。
func (r *Runner) WithExpertGate(fn func(ctx context.Context, slug string) bool) *Runner {
	r.expertGate = fn
	return r
}

// WithInvocationJournal 注入工具调用账本（批691；nil=不落账本，行为与旧版逐字
// 一致）。只对 loop 路径生效（agentrun 路径没有账本接缝——它的恢复面是
// SideEffectTracker，两根轴不混）。
func (r *Runner) WithInvocationJournal(j invocation.Store) *Runner {
	r.journal = j
	return r
}

// WithEffectGate 注入持久副作用闸（批694；nil=沿用内存 effect store，旧行为
// 逐字不变）。只对 loop 路径生效（agentrun 路径的恢复面是 SideEffectTracker +
// 协议重试守卫，接缝不同）。
func (r *Runner) WithEffectGate(store sideeffect.Store) *Runner {
	r.effects = store
	return r
}

// invocationScope 账本作用域：同一会话的**同一环节**共用一个账本，跨环节互不可见。
//
// 为什么不是会话级：会话级作用域会让上一环节留下的未收口账目在下一
// 环节的新运行里被「续跑」——
// 把旧工具调用及其结果注入一个全新的上下文。环节级作用域对齐的正是唯一合法的
// 续跑面：**同一环节的重试**（协议重试/内重试共用同一 RunRequest.StepID）。
//
// StepID 缺省（0=无环节归属，直构调用）：退化为会话级（此时也没有「跨环节」可言）。
//
// 口径单源在 model.InvocationScope（落库侧的 base_session_id 列与它互逆）。
// 批739d：SpawnScope 非空时追加 `#spawn:<id>` 后缀——并行子代理独立快照锚点。
func invocationScope(req RunRequest) string {
	scope := model.InvocationScope(req.SessionID, req.StepID)
	if req.SpawnScope != "" {
		scope += model.InvocationSpawnSep + req.SpawnScope
	}
	return scope
}

// expertAllowed 专家是否可执行（nil 闸=放行；Run/DispatchAgent/名册三处同源）。
func (r *Runner) expertAllowed(ctx context.Context, slug string) bool {
	return r.expertGate == nil || r.expertGate(ctx, slug)
}

// WithSkillOverrides 注入技能挂摘覆盖（链式；平台化：页面运行时组合，key=slug）。
// key 存在即覆盖 def.Skills（空数组=显式清空该专家技能）；key 不存在=用文件基座。
func (r *Runner) WithSkillOverrides(m map[string][]string) *Runner {
	r.skillOverrides = m
	return r
}

// WithBuiltinRegistry 注入平台内置工具注册表（名→工具；agent.yaml
// `tools: [{server: platform, allow: [...]}]` 授予的解析源）。按 slug 的 legacy
// 注入通道（WithBuiltinTools）已删（2026-10-07 兼容清扫）：内置工具一律授予驱动，
// 未声明 platform 授予的专家不再拿到内置工具。
func (r *Runner) WithBuiltinRegistry(m map[string]tool.BaseTool) *Runner {
	r.builtinRegistry = m
	return r
}

// WithUsageSink 注入流式用量出口（agentkit v0.10.36 OnUsage；nil=不记）：开流后
// eino callbacks OnEnd 拿到 StreamReader 无法取 Usage，agentrun 收流 concat 后逐轮
// 回调，这里落 internal/llm.UsageRecord（归因/轮次在 Run 侧闭包补齐）。非流式调用
// 不经此——与全局 callbacks 用量面板两路互斥不双计。组合根注入，engine 不依赖 repo。
func (r *Runner) WithUsageSink(fn func(llm.UsageRecord)) *Runner {
	if fn != nil {
		r.usageSink = fn
	}
	return r
}

// WithTraceCollector 注入 Trace 读模型投影器（批713，链式；nil=不注入）。
func (r *Runner) WithTraceCollector(c *trace.Collector) *Runner {
	if c != nil {
		r.traceC = c
	}
	return r
}

// WithEngine 注入持久会话引擎（批714，链式；nil=不注入——loop 路径惰性
// 内存引擎，直构单测/极简装配逐字不变）。
func (r *Runner) WithEngine(e *runtimeface.Engine) *Runner {
	if e != nil {
		r.engine = e
	}
	return r
}

// WithSpawnSink 注入 spawn 生命周期事件出口（批次二百四十一，R4 笼子四「spawned/completed
// 进 eventbus」补位）：dispatch_agent/dispatch_explore 子任务起止经此发布 spawn_started/
// spawn_finished（落库+SSE 广播单源=组合根接调度器 Publish）。engine 不依赖 service/scheduler，
// 与 usageSink 同款注入；nil=静默（存量行为）。
func (r *Runner) WithSpawnSink(fn SpawnEventSink) *Runner {
	if fn != nil {
		r.spawnSink = fn
	}
	return r
}

// WithMemoryRecall 注入分层记忆召回（批次八十）：返回该目标（host/cluster 二态
// 锚点）的渲染正文，空串=无记忆不注入；段头包装（数据声明+防回声标记）在
// assemble 单源完成。闭包实现由组合根（run.go）注入，engine 不依赖 repo。
func (r *Runner) WithMemoryRecall(f func(sessionID, host, cluster string) string) *Runner {
	r.memoryRecall = f
	return r
}

// WithURLServers 注入 url 模式 server 集（批次五十三续；这些 server 的工具调用走
// per-server 并发治理，档位见 WithURLConcurrencyModes）。
func (r *Runner) WithURLServers(m map[string]bool) *Runner {
	r.urlServers = m
	return r
}

// WithURLConcurrencyModes 注入 url server 生效并发档（server → serial|annotations|
// concurrent；批次五十六可切换并发，conf mcp.concurrency 全局 + per-server 覆盖解析）。
// 未注入的 url server 回落 serial（批次五十三语义，兼容旧装配与测试）。
func (r *Runner) WithURLConcurrencyModes(m map[string]string) *Runner {
	r.urlConcurrency = m
	return r
}

// WithServerBudgets 注入 per-server 输出预算覆盖（server → 字节；批次五十六 B 结果
// 预算分级：负=该 server 关闭预算，0/缺省=跟全局 mcp.output_budget_bytes）。
func (r *Runner) WithServerBudgets(m map[string]int) *Runner {
	r.serverBudgets = m
	return r
}

// urlMode server 生效并发档（"" = 非 url server 或未装配）。
func (r *Runner) urlMode(server string) string {
	if m, ok := r.urlConcurrency[server]; ok {
		return m
	}
	if r.urlServers[server] {
		return "serial"
	}
	return ""
}

// WithAudit 注入操作审计门与留痕回调（链式；spec 2026-09-14-policy-modes-audit-gate-design）。
// 装配后采集面每个 MCP 工具调用先过 Gate 裁决（deny 即失败），并经 emit 留痕。
func (r *Runner) WithAudit(g *policy.Gate, emit func(req RunRequest, toolName string, dec policy.Decision)) *Runner {
	r.auditGate = g
	r.auditEmitter = emit
	return r
}

// WithBudgetConf 注入工具输出预算与溢出落盘根目录（A4，spec §4；budget≤0=关闭）。
// spillTTL=存档按龄清理（批三百零一；0=不按龄，按数护栏即全部）。
func (r *Runner) WithBudgetConf(budget int, spillRoot string, spillTTL time.Duration) *Runner {
	r.outputBudget = budget
	r.spillRoot = spillRoot
	r.spillTTL = spillTTL
	return r
}

// WithOutputMasking 注入低敏感掩码回填开关（A3，spec §3；默认关——掩码词表 IPv4+会话主机）。
func (r *Runner) WithOutputMasking(enabled bool) *Runner {
	r.maskEnabled = enabled
	return r
}

// runPlan 一次 Run 的跨段状态载体（批719 A 面：Run() 295 行拆五段）。
// 段内局部不进本结构；段间必经字段。段方法开头把字段绑回局部（搬移块零改名、
// 注释原文随行），段尾回写——拆段是结构手术，不是语义重写。
type runPlan struct {
	req RunRequest
	def *agents.AgentDef
	ctx context.Context

	// 段2 上下文装配产出（模型可见的初始请求 + 最终工具表）。
	system        string
	query         string
	model         einomodel.BaseChatModel
	modelName     string
	modelWindow   int
	tools         []tool.BaseTool
	readonlyTools map[string]bool

	// 段3 观测面装配产出。
	masker *logredact.Masker

	// 段4 执行的变更类观测（wrapEvent 持 &tracker 地址——段5 经 &p.tracker
	// 读写同一变量，拆段不产生拷贝分叉）。
	tracker agentrun.SideEffectTracker
}

// Run 执行单个 agent：prompt 组装 → 工具绑定 → agentrun（事件回调透传）→ ParseReport + Validate。
// 协议违规/非报告输出：重试 1 次（回喂反馈），仍失败返回错误（拦截不传递，标失败）。
// 重试守卫：变更类（非幂等）工具已被调用后不整体重跑——重跑会重复副作用（脚本执行/
// 服务操作类工具在首轮已生效），宁可降级待人工，不可静默双跑。
//
// 批719 A 面：295 行拆五段（归因与身份→上下文装配→观测面装配→执行→报告收口），
// 段边界=数据流边界；签名/错误文案/行为零变化，测试面兜底。
func (r *Runner) Run(ctx context.Context, req RunRequest) (*protocol.Report, error) {
	p := &runPlan{req: req, ctx: ctx}
	if err := r.runIdentify(p); err != nil {
		return nil, err
	}
	if err := r.runAssemble(p); err != nil {
		return nil, err
	}
	r.runObserve(p)
	run, cleanup, err := r.runExecute(p)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return r.runReport(p, run)
}

// runIdentify 段1 归因与身份：stage 归段、LLM 归因/计数注入、注册表读取、kind 校验、专家可用闸（fail-closed）、链钉扎技能×本人可用面。
func (r *Runner) runIdentify(p *runPlan) error {
	ctx, req := p.ctx, p.req
	ctx = obsx.WithStage(ctx, req.AgentSlug) // E2: usage/trace 日志按 agent 归段
	// LLM 用量归因 + 轮次计数（obs.go）：本作用域内每次 LLM 调用（含重试）都带
	// session/step/agent/model 归因，llm_usage 事件由 main 装配的 UsageHandler 经 sink 发布。
	stepID := req.StepID
	ctx = llm.WithAttribution(ctx, llm.Attribution{
		SessionID: req.SessionID, CaseID: req.CaseID, StepID: &stepID,
		Agent: req.AgentSlug,
	})
	ctx = llm.WithCallCounter(ctx)
	def, ok := r.reg.Get(req.AgentSlug)
	if !ok {
		return ekiterrors.Newf("未注册的 agent: %s", req.AgentSlug)
	}
	if def.Kind != agents.KindLLM {
		return ekiterrors.Newf("%s: kind=%s 不经 LLM 运行", def.Slug, def.Kind)
	}
	// 专家可用闸（批 680 修 P1）：Run 是调度器直派与 spawn 子代理的唯一公共执行入口。
	// 此前本闸只在调度器契约层（contract.ExpertEnabled）——dispatch_agent 的子代理
	// 不走调度器，被本人/管理员停用的专家仍能执行（已实测）。放在读取 def 之后、
	// 任何副作用之前，fail-closed。
	if !r.expertAllowed(ctx, def.Slug) {
		return ekiterrors.Newf("%s: 专家已被停用或不在本人可用面（请先在「我的插件」中启用或联系管理员）", def.Slug)
	}
	// 链钉扎技能 × 本人可用面（批次六百二十六）：钉扎是链的确定程序——被本人关掉的
	// 钉扎技能**如实失败**（不静默降级成"自由委派"：那会让同一条链在关闭前后跑出
	// 不同语义，且失败原因不可见）。static/on_demand 的非钉扎技能由 assembleSegs 剔除。
	if sc := agents.AssetScopeFrom(ctx); sc != nil {
		for _, name := range req.PinnedSkills {
			if sc.SkillDisabled(name) {
				return ekiterrors.Newf("%s: 链钉扎技能 %q 已被本人可用面关闭（本步骤需要它，请先在「我的插件」中启用）", def.Slug, name)
			}
		}
	}
	p.ctx, p.def = ctx, def
	return nil
}

// runAssemble 段2 上下文装配：assemble 分段→todo 提醒→选模链→工具面→缺失声明→按需技能→todo 工具→构成测量→PTC 绑定/审计标记→请求存档。
// 产出=模型可见的最终初始请求与最终工具表（测量点在全部追加之后——P2-5）。
func (r *Runner) runAssemble(p *runPlan) error {
	ctx, def, req := p.ctx, p.def, p.req
	system, query, onDemandSkills, ctxSegs := r.assembleSegs(ctx, def, req)
	// 图表规则收集器：每次 Run 独立（并发安全）；无规则时 nil（零开销）。
	req.render = newRenderCollector(r.reg, req.ChartsHook)
	// 任务清单提醒（批次四十八，对标 ZCode todo_reminder 通道）：有清单即注入系统
	// 提示——计划一致性对齐，专家不重复已完成项。
	if todos := r.todoStore.Get(req.SessionID); len(todos) > 0 {
		if listing := FormatTodos(todos); listing != "" {
			system += "\n\n" + listing
			ctxSegs["todo"] = len([]rune(listing))
		}
	}
	// 会话级思考档位+选模档案+自带端点（P2-4；二百五十二扩 profile；二百五十七 cred:
	// 凭证链）：选链单源 resolveModelChain，调用与归因同链。
	model, modelName, modelWindow := r.resolveModelChain(ctx, def.Slug, req.Thinking, req.ModelProfile, req.SessionID)
	ctx = llm.WithAttributionModel(ctx, modelName)
	tools, readonlyTools, mcpMissing, err := r.toolsFor(ctx, def, req)
	if err != nil {
		return ekiterrors.Wrapf(err, "%s: 绑定工具失败", def.Slug)
	}
	if len(mcpMissing) > 0 {
		// prompt-tools 一致性守卫（2026-09-20 真 LLM 评测挂因）：prompt 通告了采集工具
		// 而 tools 参数缺失时，LLM 会编造 executed_steps/数据或幻觉调用未注册工具——
		// 系统提示显式声明不可用纪律，warns 留痕（report_validated 事件控制台可见）。
		system += "\n\n" + missingToolsNotice(mcpMissing)
		if req.OnWarn != nil {
			req.OnWarn([]string{"工具面缺失: " + strings.Join(mcpMissing, "、") +
				" 不可用（0 个工具绑定），报告不得虚构采集数据"})
		}
	}
	if len(onDemandSkills) > 0 { // 决策式技能：use_skill 按需加载全文（allowed 限定本专家名单）
		// 全文上限随装配注入（agentkit WithContentCap；身份守卫包在外层）。
		st, terr := skill.AsSkillTool(r.skills, onDemandSkills,
			skill.WithContentCap(r.skillContentCapOrDefault()))
		if terr != nil {
			return ekiterrors.Wrapf(terr, "%s: use_skill 工具注册失败", def.Slug)
		}
		if it, ok := st.(tool.InvokableTool); ok && r.guardEnabled && req.OnViolation != nil {
			st = WithIdentityGate(it, r.skills, req.OnViolation) // 身份守卫（包在全文上限外）
		}
		tools = append(tools, st)
	}

	// A3 低敏感掩码（可选）：工具输出进 LLM 前 IPv4/会话主机 → «Tn»；报告面 restoredReport 回填。
	// 会话任务清单工具（批次四十八，对标 ZCode TodoWrite/TodoRead）：进程内实现，
	// 非 MCP——写全量替换、读直出；每专家运行独立构造，sessionID 闭包绑定会话作用域。
	tools = append(tools, todoTools(r.todoStore, req.SessionID, req.OnTodos)...)

	// 上下文构成测量（批次八十一，构成条数据源）：assemble 分段 + 工具面 schema 体积。
	// 测量点在 use_skill/todo 追加**之后**——早测会漏掉技能清单与任务工具（审查 P2-5，
	// tools 段系统性低估）。nil=未装配零开销。
	if req.OnContext != nil {
		ctxSegs["tools"] = toolsSchemaChars(ctx, tools)
		req.OnContext(ctxSegs, modelName, modelWindow)
	}
	// PTC 绑定快照（批三百零五）：run_program 的 bindings=本环节模型可见的最终工具表
	//（含 use_skill/todo 追加——「程序内可达=本环节模型可达」恒等式由快照时点保证），
	// 全部追加之后快照；回调经 ctx 缝带给工具（per-run 表只活在当次 Run 里）。
	ctx = ptc.WithEnv(ctx, ptc.RunEnv{Table: ptcTableFrom(tools), OnRun: req.OnPtcRun})
	// PTC 判定归属标记（与上面的绑定表快照同一时点、同一条装饰链）：
	// 本环节工具面已过操作审计门 ⇒ 程序内绑定调用逐笔有判定 ⇒ PTC 可以开
	// 「未受管逃逸口」（声明见 internal/engine/tools/ptc_escape.go）。
	// 审计门缺席时不打标记 ⇒ 逃逸口不开 ⇒ 内核按「有绑定无判定环」拒绝执行
	//（fail-closed，ErrorKind=unmanaged）——不静默跑一次没人审的批量调用。
	ctx = WithPTCAudited(ctx, r.auditGate != nil && r.auditEmitter != nil)
	// 请求存档（批次二百八十六）：system 已完成全部追加段（todo 提醒/工具缺失声明），
	// query 原样进 run——此处即模型可见的最终初始请求形态。nil=未装配零开销。
	if req.OnRequestSnapshot != nil {
		req.OnRequestSnapshot(system, query)
	}
	p.ctx, p.req = ctx, req
	p.system, p.query = system, query
	p.model, p.modelName, p.modelWindow = model, modelName, modelWindow
	p.tools, p.readonlyTools = tools, readonlyTools
	return nil
}

// runObserve 段3 观测面装配：低敏感掩码装饰（工具输出进 LLM 前）、请求侧 ctx 注入（session/caller meta）、父环节 id、循环卫生守卫（最外层装饰）。
func (r *Runner) runObserve(p *runPlan) {
	ctx, def, req, tools := p.ctx, p.def, p.req, p.tools
	var masker *logredact.Masker
	if r.maskEnabled {
		masker = logredact.NewMasker()
		masker.AddSecret(req.Host)
		for i, t := range tools {
			if it, ok := t.(tool.InvokableTool); ok {
				tools[i] = WithRedactMask(masker, it)
			}
		}
	}

	// 请求侧上下文（批次五十六 B）：session/caller 进 ctx，池 RequestMeta 注入每笔
	// MCP 调用 _meta——serverkit 侧读出写审计关联（com.bianque/* 命名空间）。
	ctx = mcpclient.WithRequestMeta(ctx, map[string]any{
		mcpclient.MetaSessionID: req.SessionID,
		mcpclient.MetaCaller:    def.Slug,
	})
	// 父环节 id 进 ctx（批次二百四十一）：工具面 spawn 原语（dispatch_agent/dispatch_explore）
	// 发生命周期事件时经此关联父环节——被派子任务无独立 bq_step 行，step_id 是时间线归位
	// 与审计关联的唯一锚点（只读键，不影响 RequestMeta 外发面）。
	if req.StepID > 0 {
		ctx = context.WithValue(ctx, ctxParentStepKey{}, req.StepID)
	}

	// 循环卫生守卫（批次二百八十八，对标 dsh repeat-tool-reminder）：环节级共享计数，
	// 同参 3/5/8 次追加 advisory 提醒（不阻断）。装饰在全部注入/装饰完成之后=最外层
	//（提醒文本不进身份校验、不进 spill 存档、不被掩码改写）；cfg 组装前完成（下方
	// RetryAfterMutation 判定与 agentrun 拿到的都是最终工具表）。
	repeatState := newRepeatState()
	for i, t := range tools {
		if it, ok := t.(tool.InvokableTool); ok {
			tools[i] = WithRepeatGuard(repeatState, toolName(t), it)
		}
	}
	p.ctx, p.tools = ctx, tools
	p.masker = masker
}

// runExecute 段4 执行：重试放行判定→别名→模型选项→事件出口（reasoning-off/tracker 喂给）→工具面转换三 fail-closed→循环映射器→引擎装配/绑定→内重试 run 闭包。
// cleanup=引擎解绑+（内存形态）关闭——必须活到段5 协议重试结束，交 Run defer。
func (r *Runner) runExecute(p *runPlan) (func(string) (string, error), func(), error) {
	ctx, def, req, system, model, modelName, tools, readonlyTools := p.ctx, p.def, p.req, p.system, p.model, p.modelName, p.tools, p.readonlyTools
	// agentkit 层重试守卫放行判定（cfg 组装必须在全部工具注入/装饰完成后——tools
	// 切片在上方还会被 todo/use_skill 注入与掩码装饰改写，提前捕获=跑在旧工具表上，
	// 实弹 2026-10-08：todo_plan 注入被吞）。本步骤工具集经注解校正（目录
	// hints.ReadOnly + 编排面白名单）后不含任何变更类工具时，重跑不可能重复
	// 副作用 ⇒ 放行协议级/内重试；含变更类 ⇒ 拒绝整体重跑（防副作用重复优先
	// 于自纠成功率）。实弹 2026-10-08 评测：memory-analysis 首轮调用
	// run_readonly_commands 报告校验失败后守卫拒重试（「run」段误判变更），
	// 环节 failed——注解校正即修此误报（批715 前 NonMutatingTools 豁免集
	// 服务 agentrun 内部守卫，随回落路径一并退役）。
	retryAllowed := !stepToolsetMutating(tools, readonlyTools)
	// 工具名别名（toolAliasesFor）：把 MCP 工具的裸名注册为「带 server 前缀的
	// 规范名」的别名，让模型用任一写法都能命中（成因与冲突规避见该函数）。
	toolAliases := r.toolAliasesFor(ctx, def, req, tools)
	// per-request extra_body（批次二百五十八）：thinking=on/off 档各按 conf 映射下发
	// provider 扩展字段；judge 链/未配/自动档=零注入（既有换链语义不动）。
	modelOptions := r.modelOptionsFor(def.Slug, req.Thinking, def.Temperature)

	// 变更类工具观测：首轮 ReAct 循环里改过真机状态（执行/重启/写入类）即置位，
	// 供重试守卫判定（判定内核已沉淀 agentrun.IsMutatingTool）。事件回调透传不截断。
	// 注解显式只读的工具不计变更类（readonlyTools，与审计门 Mutating 判定同口径）：
	// 动词段启发式对 run_readonly_commands/run_analyzers 类「run*」只读执行器误报，
	// 首轮合法调用即挡死协议级重试（实弹 2026-10-07 生产：memory/network 报告校验
	// 失败后守卫拒重试，用户拿错误串收场）。
	onEvent := req.OnEvent
	if req.Thinking == "off" && req.OnEvent != nil {
		// 会话级思考档位 off（P2-4）：快档链不产思维链——reasoning 事件在调度器出口
		// 即吞掉（mock/演示面同口径，防「关了思考还在流思考」的假象）；内部用量观测
		// 在 agentkit 侧，不受此包装影响。
		onEvent = func(ev agentrun.Event) {
			if ev.Type == agentrun.EventReasoning {
				return
			}
			req.OnEvent(ev)
		}
	}
	wrapEvent := sideEffectObserver(&p.tracker, onEvent, readonlyTools)

	// 批715：agentrun 回落执行路径已删——loop 是唯一执行路径。原三回落条件
	// 改显式失败（fail-closed，工具面不缩不漂的另一面：失败就说清，不静默换
	// 执行路径）：生产面三条件均不可达（工具全 Invokable/registry 加载期拒零
	// 预算/模型链全带 WithTools），此处是装配期防御。
	pipeTools, cerr := runtimeface.PipelineTools(ctx, tools)
	if cerr != nil {
		return nil, nil, ekiterrors.Wrapf(cerr, "%s: 工具面转换失败（agentloop 只接 InvokableTool）", def.Slug)
	}
	if def.MaxIterations <= 0 {
		return nil, nil, ekiterrors.Newf("%s: max_iterations 未配置正整数（注册表加载期应已拒）", def.Slug)
	}
	if !isToolCallingModel(model) {
		return nil, nil, ekiterrors.Newf("%s: 模型 %s 缺 WithTools 绑定面（loop 路径要求 ToolCallingChatModel）", def.Slug, modelName)
	}
	// 面2（批669）：事件映射/流式/usage 归因/别名/内重试全接线——
	// SSE/用量观测在 loop 路径与 agentrun 路径同形态。
	// 别名条目化：eino aliasConfigs（规范名→裸名别名）⇒ pipeline 别名
	// 条目（规格复制+Handler 直通），裸名调用与规范名命中同一执行体。
	if len(toolAliases) > 0 {
		pipeTools = runtimeface.AliasTools(pipeTools, loopAliasesFor(toolAliases))
	}
	// 事件出口统一走 wrapEvent（SSE/reasoning-off/tracker 喂给同一处）。
	// 用量记账单源（2026-12-21 双计修复）：ctx 带 llm.WithCallbacksUsage 标记 ⇒ 组合根已挂
	// llm.NewUsageHandler（eino callbacks 记录字段更全：cached/reasoning/duration/finish_reason）；
	// loop 的 usage 增量片段是同一笔物理调用的第二份投影，再喂 usageSink 即双计
	//（实弹 3 次调用 6 条 llm_usage / 汇总列与 turn 预算同翻倍）。无标（直构单测）仍走映射器兜底。
	loopUsage := r.usageSink
	if llm.CallbacksUsageActive(ctx) {
		loopUsage = nil
	}
	em := newLoopEventMapper(wrapEvent, loopUsage, r.traceC)
	// 账本作用域（批691）：环节级——同一环节的重试（协议重试/内重试）
	// 共用同一账本，跨环节互不可见。
	loopSession := invocationScope(req)
	// Engine 会话锚点（批714）：与账本作用域同值（「会话#环节」）——
	// 同一环节的协议重试/内重试在同锚点上续跑（历史带重），已施加的
	// 调用由账本与副作用闸保证不重做。模型链身份键=模型对象+专家+档位
	// （Engine 按 ModelKey 缓存 Runtime；BYO 换链=换对象=换键）。
	loopModelKey := fmt.Sprintf("%p|%s|%s|%s", model, def.Slug, req.Thinking, req.ModelProfile)
	// 对账裁决缝（批703，runtime v0.7.0 agentloop.Reconcile 红利）：只在
	// **本步骤工具集纯只读**时装配（判据单源 stepToolsetMutating——与
	// RetryAfterMutation 同一双闸）——只读工具恢复重做不可能重复副作用，
	// uncertain/executing 账目自动放行重做（批695 Safe 语义在 loop 层落法）；
	// 含变更类步骤不装：loop 的 Reconcile 缝没有 skip 出口，装了会把
	// 「uncertain 收口」升级成「整轮失败」=倒退（批695「变更类不猜」红线）。
	var loopReconcile func(context.Context, string, invocation.Entry) (invocation.State, []byte, error)
	if !stepToolsetMutating(tools, readonlyTools) {
		loopReconcile = func(_ context.Context, _ string, e invocation.Entry) (invocation.State, []byte, error) {
			return loopReconcileVerdict(e)
		}
	}
	// 执行引擎装配（批715 B 面：RunLoop 兼容面已删，单路径）：
	// 注入=持久会话引擎（批714 快照/事件落库）；未注入=惰性**内存**
	// 引擎——直构单测/极简装配的缺省。整次 Run 一个引擎：环节内重试
	// 与协议重试同锚点续跑（与注入面同一语义）。
	eng := r.engine
	owned := false
	if eng == nil {
		var merr error
		// 内存形态继承 runner 注入面（journal/effects——直构单测与
		// 极简装配的账本/闸接缝，批715 前 RunLoop 同款传参）。
		eng, merr = runtimeface.NewEngine(ctx, runtimeface.EngineConfig{
			Journal: r.journal,
			Effects: r.effects,
		})
		if merr != nil {
			return nil, nil, ekiterrors.Wrapf(merr, "%s: 内存会话引擎装配失败", def.Slug)
		}
		owned = true
	}
	// 事件经 runtime 级 Observer 分派（Bind/Unbind 环节级登记）：
	// 注入面逐事件持久+即时广播，内存面只广播——流式均不降级。
	eng.Bind(loopSession, func(ev eventbus.Event) {
		_ = em.Publish(ctx, ev.SessionID, ev.CaseID, ev.StepID, ev.Type, ev.Level, ev.Payload)
	})
	// 批719 拆段：原 Run 作用域的两条 defer（LIFO=先 Unbind 后 Close）收进
	// cleanup——段5 协议重试期间绑定必须存活，cleanup 交 Run 的 defer（语义逐字不变）。
	cleanup := func() {
		eng.Unbind(loopSession)
		if owned {
			_ = eng.Close()
		}
	}
	// 环节级模型调用预算（2026-12-04 prod-home 实弹）：一次环节可能被三层重试叠加
	// 放大——agentrun 内重试（≤2 次整程）× 协议级重试（+1 次整程）× 每次整程
	// max_iterations 轮。security-assistant 实弹跑到 35 轮、单会话 80 万 prompt token。
	// 预算=2×max_iterations（允许一次完整自纠），跨所有重试累计；耗尽即止并标注
	// ErrIterationBudgetExhausted（上层协议重试不再重复注定失败的重跑）。
	stepBudget := newStepCallBudget(def.MaxIterations)
	runFn := func(q string) (string, error) {
		query := q
		for attempt := 0; ; attempt++ {
			if !stepBudget.Allow() {
				return "", fmt.Errorf("%s: %w（环节模型调用预算耗尽：跨重试累计 %d 轮 ≥ 上限 %d，max_iterations=%d）",
					def.Slug, agentrun.ErrIterationBudgetExhausted, stepBudget.Spent(), stepBudget.Cap(), def.MaxIterations)
			}
			sess, serr := eng.Session(ctx, runtimeface.SessionSpec{
				ID:           loopSession,
				System:       system,
				ModelKey:     loopModelKey,
				Tools:        pipeTools,
				Budget:       roundguard.Budget{MaxRounds: def.MaxIterations},
				Model:        model,
				ModelOptions: modelOptions,
				Reconcile:    loopReconcile,
			})
			if serr != nil {
				return "", serr
			}
			out, lerr := sess.Run(ctx, query)
			if out != nil {
				stepBudget.Add(out.Rounds)
			}
			if lerr == nil && out != nil && out.Status == contract.StatusSucceeded {
				if req.OnAgentLoop != nil {
					req.OnAgentLoop(out.Status, out.Rounds, out.ToolCalls, true)
				}
				return out.Final, nil
			}
			if lerr == nil {
				if out == nil {
					lerr = ekiterrors.New("agentloop 运行失败（无结果返回）")
				} else {
					lerr = ekiterrors.Newf("agentloop 未成功（status=%s rounds=%d uncertain=%v）", out.Status, out.Rounds, out.Uncertain)
				}
			}
			// 迭代预算耗尽的重跑注定同样耗尽（同 def/同 max_iterations）——直接返回，
			// 不再白烧一整程（与协议级重试同一判据）。
			if ekiterrors.Is(lerr, agentrun.ErrIterationBudgetExhausted) {
				return "", lerr
			}
			// agentrun WithRetry 同语义内重试：仅只读工具集放行（变更类
			// 工具已施加时重跑会重复副作用）；重试查询带完整原 query
			// （retryQuery 单源）；attempt_retry 留痕与既有路径同词表。
			// 同锚点续跑：重试在同会话上继续（历史带重），已施加的
			// 调用由账本/闸收口不重做。
			if attempt > 0 || !retryAllowed {
				return "", lerr
			}
			wrapEvent(agentrun.Event{Type: agentrun.EventAttemptRetry, Text: lerr.Error()})
			query = retryQuery(q)
		}
	}
	return runFn, cleanup, nil
}

// runReport 段5 报告收口：协议级重试执行 + 渲染合并（图表规则并入报告）。
func (r *Runner) runReport(p *runPlan, run func(string) (string, error)) (*protocol.Report, error) {
	report, err := r.runWithProtocolRetry(&p.tracker, p.def, run, p.query, p.req, p.masker)
	if err != nil {
		return nil, err
	}
	p.req.render.Merge(report)
	return report, nil
}

// sideEffectObserver 重试守卫的变更类观测器：注解显式只读的工具（readonlyTools，
// toolsFor 按目录 hints 收集）不计变更——tracker 跳过观测，事件照常透传给原回调。
// 与审计门 Mutating 判定同口径（注解覆盖动词启发式，只降不升）。
func sideEffectObserver(tracker *agentrun.SideEffectTracker, onEvent func(agentrun.Event),
	readonlyTools map[string]bool) func(agentrun.Event) {
	inner := tracker.Wrap(onEvent)
	return func(ev agentrun.Event) {
		if ev.Type == agentrun.EventToolCall && readonlyLookup(readonlyTools, ev.Tool) {
			if onEvent != nil {
				onEvent(ev)
			}
			return
		}
		inner(ev)
	}
}

// readonlyLookup 只读白名单查表（键形态归一）：表内按双形态建键（见
// markReadonlyTool），此处再按裸名兜一层——调用方送来的可能是暴露名
// （ask-ops.run_readonly_commands）也可能是裸名（run_readonly_commands，
// r6 Qwen4 实弹经别名调用占绝对多数）。
func readonlyLookup(readonlyTools map[string]bool, name string) bool {
	if len(readonlyTools) == 0 || name == "" {
		return false
	}
	if readonlyTools[name] {
		return true
	}
	raw := mcpclient.RawToolName(name)
	return raw != "" && raw != name && readonlyTools[raw]
}

// isToolCallingModel loop 路径的模型绑定面要求判定（见双路回落条件第四支）。
func isToolCallingModel(m einomodel.BaseChatModel) bool {
	_, ok := m.(einomodel.ToolCallingChatModel)
	return ok
}

// stepToolsetMutating 本步骤工具集经注解校正后是否仍含变更类工具（目录 hints.ReadOnly
// + 编排面白名单双豁免，与审计门 Mutating 判定同口径）。false=纯只读工具集——
// loopReconcileVerdict 账目对账裁决（批703）：只读/幂等 ⇒ 未知结果按未生效放行
// 重做（StateExecuting，下游幂等键去重）；变更类 ⇒ 拒绝（不猜，批695 红线）。
//
// ⚠ e.Tool 可能是**暴露名**（生产 bq_invocation 43 实录 `ask-ops.get_performance_snapshot`
// 形态——pipeline 注册名经 mcpkit 暴露名透传）⇒ 必须剥前缀按**裸名**判（批745 同源
// 教训：暴露名判 mutating 恒 false ⇒ 不剥则「双保险」fail-open，变更类恢复被放行重做）。
func loopReconcileVerdict(e invocation.Entry) (invocation.State, []byte, error) {
	if agentrun.IsMutatingTool(mcpclient.RawToolName(e.Tool)) {
		return invocation.StateApplied, nil, ekiterrors.Newf("对账裁决拒绝：工具 %s 为变更类（不猜）", e.Tool)
	}
	// 只读/幂等：未知结果按未生效放行重做——与批695 SafeActionResolver 同一结论、同一文案。
	return invocation.StateExecuting, nil, nil
}

// agentrun 内部重试守卫放行（重跑不可能重复副作用）。
//
// ⭐ 必须按**裸名**判（批次四百五十六）：工具的 Info().Name 是**暴露名**
// （server.裸名），而动词启发式按 `_` 分段找 "run"/"delete"… ⇒ 暴露名里动词段被
// server 前缀粘住（"ask-ops.run_approved_command" 首段是 "ask-ops.run"）
// ⇒ **变更类工具被判成只读** ⇒ 重试守卫放行 ⇒ 已执行过的破坏性命令被**再跑一遍**。
// 实测：裸名 IsMutating=true / 暴露名 false。只读白名单同样按裸名建键 ⇒ 一并还原。
func stepToolsetMutating(tools []tool.BaseTool, readonlyTools map[string]bool) bool {
	for _, t := range tools {
		// mcpkit v0.11.0（mcpkit#46）有官方 RawToolNameOf（RawNamer 接口透传包装层），
		// 此处**刻意不收编**：其非 RawNamer 回落形态返回 Info().Name（暴露名）且无法
		// 与「真原始名」区分——本判据之后不再有机会剥前缀；而字符串剥前缀
		//（mcpclient.RawToolName）对「只有暴露名可拿」的工具桩/外部工具同样成立
		//（包装层不改写 Info().Name，生产路径两法等价）。toolname_contract_test
		// 钉死「暴露名形态必须判 mutating」，收编 RawToolNameOf 会令该契约失效。
		name := mcpclient.RawToolName(toolName(t))
		if name == "" {
			continue
		}
		if agentrun.IsMutatingTool(name) && !schedulerReadonlyTools[name] && !readonlyLookup(readonlyTools, name) {
			return true
		}
	}
	return false
}

// runWithProtocolRetry 协议级重试编排（Run 尾段拆出）：首跑 → ParseReport+Validate；
// 变更类工具已被调用（tracker）即拒绝整体重跑——重跑会重复副作用，如实失败交上层
// 降级占位/人工复核；否则回喂精确失败原因重试 1 次，仍失败拦截不传递。原始输出仅
// 截断示意——错误会进 final_report/报告卡直接面向用户，全量 dump 是调试留痕不是
// 用户信息（实弹 2026-09-09：千字 dump 刷屏报告卡）。
func (r *Runner) runWithProtocolRetry(tracker *agentrun.SideEffectTracker, def *agents.AgentDef,
	run func(q string) (string, error), query string, req RunRequest,
	masker *logredact.Masker) (*protocol.Report, error) {
	out, runErr := run(query)
	var parseErr error
	if runErr == nil {
		var report *protocol.Report
		report, parseErr = r.parseAndValidate(def, out, req.OnWarn)
		if parseErr == nil {
			return restoredReport(report, masker), nil
		}
	}
	// 变更守卫（两路同语义，批670 起生效于 loop 路径）：tracker 经面2 事件
	// 映射（loopEventMapper→wrapEvent）在 loop 路径同样由事件驱动——变更类
	// 工具已执行即拒绝整体重跑，防副作用重复优先于自纠成功率。
	if tracker.Called() {
		// 重试守卫（2026-09-12 审查）：变更已落地真机，整体重跑=重复执行。agentrun
		// 重试入口现已内建同一守卫（v0.9.4），此处守的是 runner 自身的协议级重试。
		if runErr != nil {
			return nil, fmt.Errorf("%s: 运行失败且已执行变更类工具，跳过整体重试（防副作用重复）: %w", def.Slug, budgetAnnotated(def, runErr))
		}
		return nil, fmt.Errorf("%s: %w（已执行变更类工具，不整体重试防副作用重复；原始输出片段：%.600s…）",
			def.Slug, parseErr, out)
	}
	// 迭代预算耗尽不重跑：同 def/同 max_iterations 的重跑注定同样耗尽，纯浪费
	// （2026-12-04 prod-home 实弹：agentrun 内重试×协议级重试叠加把 security-assistant
	// 打到 35 轮、单会话 80 万+ prompt token）。如实失败交上层降级/人工复核。
	if runErr != nil && ekiterrors.Is(runErr, agentrun.ErrIterationBudgetExhausted) {
		return nil, fmt.Errorf("%s: %w", def.Slug, budgetAnnotated(def, runErr))
	}
	// 重试 1 次：回喂精确失败原因 + 原始输出片段（模型可自纠；审计留痕）。
	// 词表随错误回喂（批六百零五）：43 实弹证明只回喂「不在白名单」不回喂**合法值**
	// 时，小模型重试照样写词表外值——回喂值从 protocol.AllScopes/AllDecisions 取
	//（枚举与判定同源，内核扩词表自动跟随），并显式给「省略字段」这条出路。
	feedback := fmt.Sprintf("上次输出未通过协议校验：%v；枚举字段合法值——scope 限 %s、decision 限 %s（不确定就省略该字段，严禁写自由文本）；steps 字段仅收可执行 shell 命令，说明性/建议性内容放 conclusion 或 needs_followup；原始输出片段：%.300s",
		parseErr, strings.Join(protocol.AllScopes(), "|"), strings.Join(protocol.AllDecisions(), "|"), out)
	if runErr != nil {
		feedback = fmt.Sprintf("上次调用失败：%v", runErr)
	} else if strings.TrimSpace(out) == "" {
		// 空正文（常见=推理 token 吃满输出上限被截断：finish_reason=length、text 为空）——
		// 通用协议反馈只说「不是报告 JSON」，模型下一轮照旧长思考再被截断（2026-12-22
		// 43 实弹 zentao-defect-audit n2/n3：6400 输出上限全耗在思考里，正文 0 字）。
		// 明确告知「空正文 + 直接落笔」并保留词表回喂。
		feedback = fmt.Sprintf("上次输出为空（未落任何正文，通常是被输出长度上限截断或只思考未落笔）：%v；请立即直接输出最终统一报告 JSON 正文（不要只写思考过程、不要复述全部原始数据，字段齐全即可）；枚举字段合法值——scope 限 %s、decision 限 %s（不确定就省略该字段，严禁写自由文本）；steps 字段仅收可执行 shell 命令，说明性/建议性内容放 conclusion 或 needs_followup。",
			parseErr, strings.Join(protocol.AllScopes(), "|"), strings.Join(protocol.AllDecisions(), "|"))
	}
	// 重试留痕（批次二百九十五，dsh assistant/attempt 等价物）：时间线显式标记
	// 「首轮失败→重试」，此前两段近似重复环节无解释（排障误读为模型重复劳动）。
	if req.OnRetryAttempt != nil {
		req.OnRetryAttempt(textutil.TruncEllipsis(feedback, 300))
	}
	out2, err2 := run(query + "\n\n【系统提示】" + feedback + " 最终答复必须仅为一个符合统一报告 schema 的 JSON 对象。")
	if err2 != nil {
		return nil, fmt.Errorf("%s: 运行失败（含重试）: %w", def.Slug, budgetAnnotated(def, err2))
	}
	report, perr := r.parseAndValidate(def, out2, req.OnWarn)
	if perr != nil {
		return nil, fmt.Errorf("%s: %w（已重试 1 次，拦截不传递；原始输出片段：%.600s…）", def.Slug, perr, out2)
	}
	return restoredReport(report, masker), nil
}

// stepCallBudget 环节级模型调用预算（2026-12-04 prod-home 实弹）：cap=2×
// max_iterations，跨 agentrun 内重试与协议级重试**累计**——单层预算有界不等于
// 环节有界（11×2 次整程≈44 轮）。耗尽即返回 ErrIterationBudgetExhausted，
// 上层不再重跑。
type stepCallBudget struct {
	cap   int
	spent int
}

func newStepCallBudget(maxIterations int) *stepCallBudget {
	if maxIterations <= 0 {
		maxIterations = 1
	}
	return &stepCallBudget{cap: maxIterations * 2}
}

func (b *stepCallBudget) Allow() bool { return b.spent < b.cap }
func (b *stepCallBudget) Add(rounds int) {
	if rounds > 0 {
		b.spent += rounds
	}
}
func (b *stepCallBudget) Spent() int { return b.spent }
func (b *stepCallBudget) Cap() int   { return b.cap }

// budgetAnnotated 把「迭代预算耗尽」翻成可执行的处置提示（批次五百零三）。
//
// oagentkit/agent v0.14.0（agent#60）把 MaxIterations 的语义钉死为**模型调用
// 次数（含终稿轮）**，并新增哨兵 ErrIterationBudgetExhausted——但哨兵只解决
// 「判得出」，不解决「读得懂」：上游错误串（「未产出最终文本」）在报告卡上
// 与「模型失语」不可分辨，于是没人会想到去改 yaml。
//
// 判据走 error 链（errors.Is），不看文案；注解用 %w 追加，链不破，
// 上层仍可 errors.Is 到原哨兵做自己的处置。
func budgetAnnotated(def *agents.AgentDef, err error) error {
	if err == nil || !ekiterrors.Is(err, agentrun.ErrIterationBudgetExhausted) {
		return err
	}
	return fmt.Errorf("%w（max_iterations=%d 计的是模型调用次数含终稿轮、不是工具轮数——链长超出预算请调大该字段，或收缩工具轮）",
		err, def.MaxIterations)
}

// 变更类工具判定内核（动词段表/分段精确匹配）已沉淀 agentkit/agentrun v0.9.4：
// IsMutatingTool + MutatingVerbs（可扩展）+ SideEffectTracker，bianque 直接消费。

func (r *Runner) parseAndValidate(def *agents.AgentDef, out string, onWarn func([]string)) (*protocol.Report, error) {
	// 形态宽容归一（r6 实弹根修）：Qwen4 的 evidence 字符串数组/双 JSON 顶对象/
	// decision:"none" 三类形态先归到协议合法形，再走内核严格解析与校验——不合法
	// 形态仍照常拒收（ErrNotReport/Validate critical），只收敛「模型想给但写法偏离」。
	out = normalizeLLMReportShapes(out)
	// ParseLLMReport：模型输出入口（剥离 followups/meta/profile 等引擎侧字段——
	// ParseReport 是落库往返入口，不该用于 LLM 输出，内核 engine_fields 约定）。
	report, err := protocol.ParseLLMReport(out)
	if err != nil {
		return nil, err
	}
	warns, verr := report.Validate()
	if verr != nil {
		return nil, verr
	}
	if len(warns) > 0 && onWarn != nil {
		onWarn(warns)
	}
	// 审批铁律的运行时强化：approval_subject 的 agent 产出必须 pending_approval + requires_approval。
	if def.ApprovalSubject {
		// 仅当方案给出可执行动作时要求审批决策；结论"无可执行动作"（action=none 或
		// 缺 action——"无需处置"漏写 action 的诚实形态）无需 pending。空串与 none 同判
		//（实弹审计：`Action != ActionNone` 会把空串当可执行动作误拒）。
		if report.Recommendation != nil &&
			report.Recommendation.Action != "" && report.Recommendation.Action != protocol.ActionNone {
			if report.Decision != protocol.DecisionPending || !report.Recommendation.RequiresApproval {
				return nil, fmt.Errorf("%w: approval_subject agent 给出可执行动作必须 decision=pending_approval 且 requires_approval=true",
					protocol.ErrViolation)
			}
		}
	}
	return report, nil
}

// retryQuery agentrun 内部重试（第一轮运行失败：LLM 调用错误/超时等）的 query。
// ⚠ agentrun.RunWithEventsAndRetry 的 retryQuery 是**完整替换**原 query 而非追加——
// 不携带 q 会让重试轮只剩一句提示语，工单/合议材料全丢：真实评测实锤（2026-09-19
// 金标准 r1，verdict reasoning 原文「There are no expert reports provided in this
// conversation」），合议 3/7 丢输入与员工直派丢工单同此根因。故必须携带完整原 query。
func retryQuery(q string) string {
	return q + "\n\n【系统提示】上次输出未能完成有效答复。重试要求：\n" +
		"1. 最终答复必须仅为一个符合统一报告 schema 的 JSON 对象；\n" +
		"2. 常见语法错误自查：字段间用英文逗号分隔（不得缺逗号）、键与字符串值一律双引号（禁单引号）、不得有尾逗号、不得包裹 markdown 栅栏；\n" +
		"3. 若上轮已有近似内容，修正格式后复用，不要推倒重写。"
}
