// Package wfengine —— 只读巡检工作流在 runtime Workflow 引擎上的执行面
// （迁移 M1 首片；PHASE2_PLAN §1A）。
//
// # 它是什么 / 不是什么
//
// 本包把 bianque **v3 图模型**工作流（agents.GraphDef：GraphNode 顶点 +
// GraphEdge 边）中的**只读巡检**子集编译成 runtime 的 workflow.Graph，并给出
// 经 runtime Workflow Facade（runtime#182）执行的入口。迁移采用绞杀者模式：
// 分类器（ReadOnly）决定一张图是否可上 新引擎；路由与灰度开关归调度层
// （本包不做路由决策），本包只提供「分类 + 编译 + 执行」三件事。
//
// 只读子集（M1 范围）：节点类型 agent / tool / condition；边不含 fail 端口
// 与兜底边；节点不含技能钉扎、子链、节点级重试/超时/产物声明。approval /
// notify / execute / chain 节点属 M3/M4。判定 fail-closed：未知形态一律
// 不可迁移（README 的迁移顺序：只读巡检 → 并行诊断 → 审批 → 副作用）。
//
// # 节点与边的映射（GraphDef → workflow.Graph）
//
//	node ID       原样保留（v3 ID 本身稳定：事件/续跑锚点/变量命名空间同一口径）
//	agent        → AgentNode（instruction 模板渲染后交给注入的 Agent 执行体；输出 final）
//	tool         → ScriptNode（参数模板渲染后调用注入的 Tool 执行体；输出 result=整包 JSON + 字段保真）
//	condition    → ScriptNode（依序求值 Cases，输出 port=命中的 case id / "default"）
//	边           → 目标节点的 DependsOn（From 集合）+ 激活门控 When
//
// **激活门控**（边的语义移植，M1 的判定核心）：
//   - 普通节点出边：源节点产出存在（未被跳过）且边级 When（若有）为真；
//   - condition 出边：源节点的 port == 边的 port（case 即 port，兜底=default）；
//   - Join：缺省 / "all" = 全部入边激活；"any" = 任一入边激活（条件分支汇合）。
//     未激活的入边不会让目标「等不到」——跳过沿分支自然传播，门控按绑定缺失
//     判定「该入边未激活」。
//
// 节点级错误策略与 bianque 默认语义对齐（EffectiveOnError）：agent/tool 缺省
// continue-on-error ⇒ 执行体失败被吸收为降级空产出（下游照常继续）；condition
// 缺省 terminate ⇒ 判定失败向上抛错中止运行。default-value / fail-branch 不在
// M1 子集（编译期拒绝）。
//
// # 变量渲染
//
// 指令与工具参数模板里的 `{{input}}` 与 `{{<nodeID>.output...}}` 在本包渲染
// （值来自祖先节点输出绑定；无法解析的变量渲染为空串——与 bianque 变量池
// 的静默空值语义一致）。`{{host}}` 等宿主状态占位留给执行体（运行时由
// 调度层注入的实现处理）。
//
// # 依赖注入
//
// 节点执行体全部由宿主注入（Deps）——本包不 import scheduler，不绑
// expert runner / tools plane / 变量池实现；生产接线时由调度层把既有实现
// 搬进来（M1 接线的后续切片），测试给假实现。
//
// # 边界（M1 首片明说的限制）
//
//   - 条件判定与边级 When 的求值语义由注入的 Cond 实现承载（生产侧=调度层
//     既有 evalGraphCondition/evalGraphEdgeWhen 的口径）；本包只负责「把
//     祖先输出绑定给它」。
//   - 不做路由/灰度/结果回写：分类器与执行入口可独立测试；调度接线是
//     下一个切片（同任务禁双写由调度层在入口裁决）。
//   - 子链（chain 节点）、节点级重试/超时、产物声明（produces/needs）不在
//     本片：编译期拒绝并写明——能力缺口要显式，不静默降级。
package wfengine

import (
	"context"
	"fmt"

	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Deps 节点执行体注入面（生产接调度层实现；测试给假实现）。
type Deps struct {
	// Agent 执行一个 agent 节点：nodeID=图节点 ID（事件/续跑锚点同一口径），
	// slug=叶子专家，instruction=已渲染的指令模板。返回终稿文本。
	Agent func(ctx context.Context, nodeID, slug, instruction string) (string, error)
	// Tool 执行一个 tool 节点：nodeID=图节点 ID，tool=MCP 工具真名，
	// args=已渲染的参数模板。返回 JSON 对象（字段进节点输出）。
	Tool func(ctx context.Context, nodeID, tool string, args map[string]any) (map[string]any, error)
	// Cond 条件判定：condition 节点的 Case 与边级 When 共用同一实现
	//（生产侧=调度层既有的变量池求值口径）。in 携带根输入（Run）与祖先
	// 输出绑定（Values：节点 ID → 该节点输出值）。
	Cond func(ctx context.Context, when agents.ChainWhen, in workflow.Input) (bool, error)

	// Render 指令渲染（**进模型面**，宿主注入）。
	//
	// 生产必须注入——调度层的图变量池渲染对上游产出做「数据块围栏」隔离
	// （防提示注入），与 legacy 图执行器同一实现；nil 走本包内置简易渲染
	//（{{input}} 与祖先输出直填，**无围栏**），仅测试/演示可用。
	Render func(nodeID, tpl string, in workflow.Input) string
	// RenderArgs 工具参数渲染（不进模型 ⇒ 生产=同一变量池的非围栏渲染）。
	// nil 走内置简易渲染。
	RenderArgs func(nodeID string, args map[string]any, in workflow.Input) map[string]any
	// OnCondition 条件节点定案回调（可选；生产用于画布事件留痕与变量池回填：
	// chain_node condition 事件 + vars.SetCase）。wfengine 只报 port，不解释。
	OnCondition func(ctx context.Context, nodeID, port string)
}

// ReadOnly 报告工作流是否落在 M1 只读巡检子集内；不可迁移时给出首个拒绝
// 原因，便于调度层留痕与名单建设。
func ReadOnly(def agents.ChainDef) (bool, string) {
	if !def.IsGraph() {
		return false, "v2 树模型已退役（运行时只接受 v3 图模型；先经 /api/v1/chains/migrate 迁移）"
	}
	g := def.Graph
	if len(g.Nodes) == 0 {
		return false, "空图（无节点）"
	}
	byID := make(map[string]agents.GraphNode, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.ID == "" {
			return false, "节点缺 ID"
		}
		byID[n.ID] = n
	}
	for _, n := range g.Nodes {
		kind := n.GraphNodeType()
		switch kind {
		case agents.GraphNodeAgent, agents.GraphNodeTool:
			// 只读执行节点。
		case agents.GraphNodeCondition:
			hasFallback := false
			for _, c := range n.Cases {
				if c.ID == agents.GraphCaseDefault || c.When == nil {
					hasFallback = true
					break
				}
			}
			if !hasFallback {
				return false, n.ID + ": condition 缺兜底 case（default）"
			}
		default:
			return false, fmt.Sprintf("%s: 节点类型 %q 不在只读子集（approval/notify/execute/chain 属后续里程碑）", n.ID, kind)
		}
		if n.Skill != nil {
			return false, n.ID + ": 技能钉扎不在 M1 子集"
		}
		if n.Chain != "" {
			return false, n.ID + ": 子链节点不在 M1 子集"
		}
		if n.OnError != "" && n.OnError != agents.ErrPolicyContinueOnError && n.OnError != agents.ErrPolicyTerminate {
			return false, fmt.Sprintf("%s: on_error=%q 不在 M1 子集（default-value / fail-branch 未支持）", n.ID, n.OnError)
		}
		if n.Retry != nil {
			return false, n.ID + ": 节点级重试不在 M1 子集"
		}
		if n.TimeoutSec > 0 {
			return false, n.ID + ": 节点级超时不在 M1 子集"
		}
		if n.DefaultValue != nil {
			return false, n.ID + ": default_value 不在 M1 子集"
		}
		if len(n.Produces) > 0 || len(n.Needs) > 0 {
			return false, n.ID + ": 产物声明（produces/needs）不在 M1 子集"
		}
	}
	for _, e := range g.Edges {
		from, ok := byID[e.From]
		if !ok {
			return false, fmt.Sprintf("边 %s→%s 的源节点不存在", e.From, e.To)
		}
		to, ok := byID[e.To]
		if !ok {
			return false, fmt.Sprintf("边 %s→%s 的目标节点不存在", e.From, e.To)
		}
		if e.Default {
			return false, fmt.Sprintf("边 %s→%s: 兜底边（default）不在 M1 子集", e.From, e.To)
		}
		if from.GraphNodeType() == agents.GraphNodeCondition {
			if e.Port == "" {
				return false, fmt.Sprintf("边 %s→%s: condition 出边必须带 port（case id / default）", e.From, e.To)
			}
		} else {
			if e.Port != "" && e.Port != agents.GraphPortOut {
				return false, fmt.Sprintf("边 %s→%s: port=%q 不在 M1 子集（fail 分支需 on_error=fail-branch）", e.From, e.To, e.Port)
			}
		}
		if join := to.Join; join != "" && join != "all" && join != "any" {
			return false, fmt.Sprintf("%s: join=%q 不在支持面（all / any / 空）", to.ID, join)
		}
	}
	return true, ""
}
