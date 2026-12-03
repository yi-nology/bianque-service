// 意图路由契约类型（自 intent.go 拆出）：路由目标常量、决策树节点（TraceNode）、
// Decision 载荷与 LLM 面/目标结构。
package intent

import (
	"strings"
	"sync"
	"sync/atomic"

	model "github.com/cloudwego/eino/components/model"
	agentkitrouter "github.com/oagentkit/agent/router"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

const minLLMConfidence = 0.6

// keywordRule 硬规则（治理铁律）：处置/执行意图不咨询 LLM/消歧/关键词表——必须确定性命中。
// 数据已外置 experts/_shared/hard_rules.yaml（agents.HardRule），本类型仅是调度器侧视图。
type keywordRule = agents.HardRule

// routerSlotSpecs LLM 语义面槽位定义（与选路同一分类调用顺带提取，零额外调用；
// 确定性词表始终优先——关键词命中不可被 LLM 槽位值推翻）。
var routerSlotSpecs = []agentkitrouter.SlotSpec{
	{Name: SlotPlan, Description: "用户是否要求产出方案/处置/修复/执行变更动作（true/false）；纯咨询、查询现状、解释概念为 false"},
	{Name: SlotTarget, Description: "用户输入指向的诊断目标类型：host=远程主机（含主机名/IP）| k8s=K8s 集群或 Pod | local=本机 | none=未提及目标；不确定时省略本槽"},
	{Name: SlotTask, Description: "任务性质：execute=要求动手执行/变更操作 | assess=评估可行性/方案建议/做法咨询类开放问题（如「能不能做X」「X怎么做」「值不值得」） | answer=纯知识问答；不确定时省略本槽"},
}

// routerSlots 分类调用的实际槽位集：plan 槽恒在；standard_symptom 槽仅当词表声明了
// 维度（零词表=不进 prompt，分类行为与存量逐字节一致）。
func routerSlots(tbl *agents.RoutingTable) []agentkitrouter.SlotSpec {
	specs := make([]agentkitrouter.SlotSpec, len(routerSlotSpecs))
	copy(specs, routerSlotSpecs)
	if dims := tbl.TermDimensions(); len(dims) > 0 {
		specs = append(specs, agentkitrouter.SlotSpec{Name: SlotStandard,
			Description: "用户输入症状对应的标准运维维度键（只能从此清单选一，无匹配则省略本槽）：" + strings.Join(dims, "/")})
	}
	return specs
}

// llmTarget LLM 路由名 → 表条目映射（同源生成，Classify 时回查）。
type llmTarget struct {
	slug     string
	priority string
}

// llmFace LLM 语义面的不可变快照（router + 路由名映射整体原子换新）。
// SwapPlug 热替换与运行中会话的 Classify 并发——router/byPath 曾是两个裸字段无锁写读，
// 是真实 data race；整体装进快照经 atomic.Pointer 发布，读侧一次 Load 拿到一致视图。
type llmFace struct {
	router *agentkitrouter.Router
	byPath map[string]llmTarget
}

// IntentRouter 意图路由：硬规则 → 消歧（确定性）→ P0 守门 → 语义层（embedding，A 项）
// → LLM 选路（agentkit router，路由描述同源生成）→ 优先级关键词 → P6 症状兜底。
// mock/无 LLM 时直接走确定性路径（测试可重放）。语义面未装配时该层静默旁路。
// 追问轮（history!=""）走 followup 面（F 项）：候选=专家+链+concept（粘性会话再加
// stay），首轮与确定性部署维持原面。
// plug 插拔视图（平台化）：nil=全启用；各层命中判定前先过闸，被禁条目 miss 留痕 layer=plug。
type IntentRouter struct {
	face         atomic.Pointer[llmFace]      // LLM 语义面快照（nil=确定性模式）
	decFace      atomic.Pointer[decisionFace] // 决策模型快路径快照（nil=未装配；与 LLM 面独立）
	semFace      atomic.Pointer[semanticFace] // embedding 语义面快照（nil=层旁路，A 项）
	table        *agents.RoutingTable
	chatModel    model.BaseChatModel // SwapPlug 重建 LLM 候选面用
	plug         atomic.Pointer[agents.Plugboard]
	chainProbe   atomic.Value // func(string) bool 链视图成员探针（nil=退回 custom 前缀正则）
	chainCatalog atomic.Value // func() []ChainRoute 链候选目录（F 项追问轮选路面；nil=无链候选）
	minConf      atomic.Value // float64 LLM 分类置信度门槛（零值=未设，取 minLLMConfidence 缺省）

	// scopeFaces 用户作用域候选面缓存（批次六百二十六）：有偏好的用户按作用域签名
	// 共享一份"只剩可用专家"的 LLM 候选面——被禁专家不进 prompt，LLM 不会选中再被
	// 闸门打回（否则收窄到一两个专家时路由质量会崩）。无作用域的会话走全局 face
	// （零成本）。scopeGen 随 SwapPlug/换模型/改门槛递增：基座面一变，所有缓存面作废
	// （缓存键含代次，旧条目惰性不再命中；超上限整体清空）。
	scopeMu    sync.Mutex
	scopeGen   uint64
	scopeFaces map[string]*llmFace
}

// ChainRoute 追问轮选路的链候选（F 项）：Slug/Desc/Priority 三元组由装配侧从链视图
// 派生（SetChainCatalog 注入 provider 而非快照——链启停运行时生效，无需重建 IntentRouter）。
type ChainRoute struct {
	Slug     string
	Desc     string
	Priority string
}

// minConfidence 当前门槛（未设置=缺省 0.6；conf intent.min_confidence 可配，批次一百一十八）。
func (r *IntentRouter) minConfidence() float64 {
	if v, ok := r.minConf.Load().(float64); ok && v > 0 && v < 1 {
		return v
	}
	return minLLMConfidence
}

// SetChainProbe 注入链视图成员判定（生产=Scheduler.IsChainInView，装配期接线）。
// 出域层的「绑定对象是链」判定与 classifyFor 直派分支必须同语义——探针化是为了
// 包声明链（非 custom 前缀）在两层拿到同一答案（2026-10-01 包链直派 bug 修复件）。
