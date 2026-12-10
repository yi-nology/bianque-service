package wfengine

import (
	"context"
	"regexp"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/goagent-runtime/workflow"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Compile 把只读工作流（v3 图模型）编译成 runtime Workflow 图。
//
// 非只读子集（ReadOnly 判定失败）直接拒绝——编译期 fail-closed，不做
// 「尽力而为」的降级图。node ID 原样保留（v3 ID 即稳定身份）。
func Compile(def agents.ChainDef, deps Deps) (*workflow.Graph, error) {
	if ok, why := ReadOnly(def); !ok {
		return nil, ekiterrors.Newf("wfengine: 工作流 %q 不在只读子集：%s", def.Slug, why)
	}
	b := newBuilder(def.Graph, deps)
	if err := b.build(); err != nil {
		return nil, err
	}
	g, err := workflow.NewGraph(b.nodes...)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "wfengine: 编译图失败（工作流 %q）", def.Slug)
	}
	return g, nil
}

// builder 一次编译的中间状态。
type builder struct {
	def     *agents.GraphDef
	deps    Deps
	byID    map[string]agents.GraphNode
	order   map[string]int // 声明序（绑定/遍历确定性）
	inEdges map[string][]agents.GraphEdge
	nodes   []workflow.Node
	// ancestors 目标节点 → 祖先节点集合（含直接入边源；绑定面=祖先，不越级
	// 引用非祖先——workflow 的「引用即依赖」会把绑定变成依赖边，绑非祖先会
	// 凭空造边甚至成环）。
	ancestors map[string][]string
}

func newBuilder(g *agents.GraphDef, deps Deps) *builder {
	b := &builder{
		def:       g,
		deps:      deps,
		byID:      make(map[string]agents.GraphNode, len(g.Nodes)),
		order:     make(map[string]int, len(g.Nodes)),
		inEdges:   make(map[string][]agents.GraphEdge, len(g.Nodes)),
		ancestors: make(map[string][]string, len(g.Nodes)),
	}
	for i, n := range g.Nodes {
		b.byID[n.ID] = n
		b.order[n.ID] = i
	}
	for _, e := range g.Edges {
		b.inEdges[e.To] = append(b.inEdges[e.To], e)
	}
	return b
}

func (b *builder) build() error {
	for _, n := range b.def.Nodes {
		var (
			node workflow.Node
			err  error
		)
		switch n.GraphNodeType() {
		case agents.GraphNodeAgent:
			node, err = b.agentNode(n)
		case agents.GraphNodeTool:
			node, err = b.toolNode(n)
		case agents.GraphNodeCondition:
			node, err = b.conditionNode(n)
		default:
			err = ekiterrors.Newf("wfengine: 节点 %s 类型 %q 不在只读子集", n.ID, n.GraphNodeType())
		}
		if err != nil {
			return err
		}
		b.nodes = append(b.nodes, node)
	}
	return nil
}

// baseOpts 所有节点共用的依赖/绑定/门控选项。
func (b *builder) baseOpts(n agents.GraphNode) ([]workflow.NodeOption, error) {
	var opts []workflow.NodeOption
	if title := strings.TrimSpace(n.Title); title != "" {
		opts = append(opts, workflow.WithLabel(title))
	}
	ins := b.inEdges[n.ID]
	if len(ins) > 0 {
		// 依赖 = 入边源集合（去重；声明序稳定）。
		seen := map[string]bool{}
		var deps []string
		for _, e := range ins {
			if !seen[e.From] {
				seen[e.From] = true
				deps = append(deps, e.From)
			}
		}
		opts = append(opts, workflow.WithDependsOn(deps...))

		// 绑定 = 祖先输出（key=节点 ID，字段按类型：agent.final / tool.result /
		// condition.port；Optional——未激活/被跳过的祖先不出值）。
		binds, err := b.ancestorBindings(n.ID)
		if err != nil {
			return nil, err
		}
		if len(binds) > 0 {
			opts = append(opts, workflow.WithInputs(binds))
		}
		if when := b.activation(n); when != nil {
			opts = append(opts, workflow.WithWhen(when))
		}
	}
	return opts, nil
}

// ancestorBindings 目标节点的祖先输出绑定（含直接入边源与更上游）。
func (b *builder) ancestorBindings(target string) (map[string]workflow.Binding, error) {
	anc := b.collectAncestors(target)
	if len(anc) == 0 {
		return nil, nil
	}
	out := make(map[string]workflow.Binding, len(anc))
	for _, id := range anc {
		field := outputField(b.byID[id].GraphNodeType())
		if field == "" {
			return nil, ekiterrors.Newf("wfengine: 节点 %s 的祖先 %s 类型无输出字段", target, id)
		}
		out[id] = workflow.Binding{
			From:     workflow.Ref{Node: id, Field: field},
			Optional: true,
		}
	}
	return out, nil
}

// collectAncestors 逆边闭包（含直接入边源），按声明序排序（确定性）。
func (b *builder) collectAncestors(target string) []string {
	if got, ok := b.ancestors[target]; ok {
		return got
	}
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, e := range b.inEdges[id] {
			walk(e.From)
		}
	}
	for _, e := range b.inEdges[target] {
		walk(e.From)
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return b.order[out[i]] < b.order[out[j]] })
	b.ancestors[target] = out
	return out
}

// activation 入边激活门控：join=all（缺省）全部入边激活，join=any 任一激活。
//
// 边激活判定：
//   - 源是 condition：源 port（绑定值）== 边的 port（case id / default）；
//   - 源是普通节点：绑定存在（源未被跳过）且边级 When（若有）为真。
func (b *builder) activation(n agents.GraphNode) workflow.ConditionFunc {
	ins := b.inEdges[n.ID]
	any := n.Join == "any"
	return func(ctx context.Context, in workflow.Input) (bool, error) {
		for _, e := range ins {
			active, err := b.edgeActive(ctx, e, in)
			if err != nil {
				return false, err
			}
			if any && active {
				return true, nil
			}
			if !any && !active {
				return false, nil
			}
		}
		return !any, nil
	}
}

// edgeActive 单条入边是否激活。
func (b *builder) edgeActive(ctx context.Context, e agents.GraphEdge, in workflow.Input) (bool, error) {
	v, ok := in.Values[e.From]
	if !ok {
		return false, nil // 源被跳过 / 失败降级吸收后无值 ⇒ 未激活
	}
	if b.byID[e.From].GraphNodeType() == agents.GraphNodeCondition {
		port, err := v.AsString()
		if err != nil {
			return false, ekiterrors.Wrapf(err, "wfengine: 条件节点 %s 的 port 输出类型异常", e.From)
		}
		want := e.Port
		if want == "" {
			want = agents.GraphCaseDefault
		}
		if port != want {
			return false, nil
		}
	}
	if e.When != nil {
		okw, err := b.deps.Cond(ctx, *e.When, in)
		if err != nil {
			return false, err
		}
		if !okw {
			return false, nil
		}
	}
	return true, nil
}

// agentNode 编译 agent 节点：指令模板在 PromptFunc 里按 Input 渲染，执行体
// 只收渲染后的 prompt；continue-on-error 缺省吸收失败为降级空产出。
func (b *builder) agentNode(n agents.GraphNode) (workflow.Node, error) {
	if n.Agent == "" {
		return workflow.Node{}, ekiterrors.Newf("wfengine: agent 节点 %s 缺专家 slug", n.ID)
	}
	if strings.TrimSpace(n.Instruction) == "" {
		return workflow.Node{}, ekiterrors.Newf("wfengine: agent 节点 %s 缺 instruction（M1 不支持技能钉扎/空指令）", n.ID)
	}
	opts, err := b.baseOpts(n)
	if err != nil {
		return workflow.Node{}, err
	}
	cont := n.EffectiveOnError() == agents.ErrPolicyContinueOnError
	instruction := n.Instruction
	slug := n.Agent
	deps := b.deps
	return workflow.AgentNode(n.ID,
		func(_ context.Context, in workflow.Input) (string, error) {
			if deps.Render != nil {
				return deps.Render(n.ID, instruction, in), nil
			}
			return renderTemplate(instruction, in), nil
		},
		func(ctx context.Context, prompt string) (string, error) {
			if deps.Agent == nil {
				return "", ekiterrors.Newf("wfengine: 未注入 Agent 执行体（节点 %s）", n.ID)
			}
			res, err := deps.Agent(ctx, n.ID, slug, prompt)
			if err != nil {
				if cont {
					// bianque 缺省语义：降级占位继续（空产出等价降级）。
					return "", nil
				}
				return "", err
			}
			return res, nil
		},
		opts...,
	), nil
}

// toolNode 编译 tool 节点：参数模板渲染后交执行体；输出 result=整包 JSON +
// 各顶层字段（基础类型保真）。continue-on-error 缺省吸收失败为降级空产出。
func (b *builder) toolNode(n agents.GraphNode) (workflow.Node, error) {
	if n.Tool == "" {
		return workflow.Node{}, ekiterrors.Newf("wfengine: tool 节点 %s 缺工具名", n.ID)
	}
	opts, err := b.baseOpts(n)
	if err != nil {
		return workflow.Node{}, err
	}
	cont := n.EffectiveOnError() == agents.ErrPolicyContinueOnError
	tool := n.Tool
	args := n.Args
	deps := b.deps
	return workflow.ScriptNode(n.ID, func(ctx context.Context, in workflow.Input) (workflow.Values, error) {
		if deps.Tool == nil {
			return nil, ekiterrors.Newf("wfengine: 未注入 Tool 执行体（节点 %s）", n.ID)
		}
		rendered := renderArgs(args, in)
		if deps.RenderArgs != nil {
			rendered = deps.RenderArgs(n.ID, args, in)
		}
		out, err := deps.Tool(ctx, n.ID, tool, rendered)
		if err != nil {
			if cont {
				return workflow.Values{"result": workflow.MustJSON(map[string]any{})}, nil
			}
			return nil, err
		}
		return valuesFromMap(out)
	}, opts...), nil
}

// conditionNode 编译 condition 节点：依序求值 Cases（nil When 视同兜底），
// 输出 port。错误策略缺省 terminate：判定失败向上抛错；显式
// continue-on-error 时降级为走 default。
func (b *builder) conditionNode(n agents.GraphNode) (workflow.Node, error) {
	opts, err := b.baseOpts(n)
	if err != nil {
		return workflow.Node{}, err
	}
	cont := n.EffectiveOnError() == agents.ErrPolicyContinueOnError
	cases := n.Cases
	deps := b.deps
	return workflow.ScriptNode(n.ID, func(ctx context.Context, in workflow.Input) (workflow.Values, error) {
		if deps.Cond == nil {
			return nil, ekiterrors.Newf("wfengine: 未注入 Cond 判定（节点 %s）", n.ID)
		}
		port := agents.GraphCaseDefault
		for _, c := range cases {
			if c.ID == agents.GraphCaseDefault || c.When == nil {
				continue // 兜底 case：最后统一落 default
			}
			hit, err := deps.Cond(ctx, *c.When, in)
			if err != nil {
				if !cont {
					return nil, err
				}
				port = agents.GraphCaseDefault
				break
			}
			if hit {
				port = c.ID
				break
			}
		}
		if deps.OnCondition != nil {
			deps.OnCondition(ctx, n.ID, port)
		}
		return workflow.Values{"port": workflow.String(port)}, nil
	}, opts...), nil
}

// outputField 节点类型 → 输出绑定字段（workflow Ref 用）。
func outputField(kind string) string {
	switch kind {
	case agents.GraphNodeAgent:
		return "final"
	case agents.GraphNodeTool:
		return "result"
	case agents.GraphNodeCondition:
		return "port"
	}
	return ""
}

// varRefRe 模板占位：{{input}} / {{<nodeID>.output...}} / {{host}} 等。
var varRefRe = regexp.MustCompile(`\{\{([^}]+)\}\}`)

// renderTemplate 渲染指令/参数模板：input → 链根输入；<nodeID>.xxxx →
// 祖先输出值（整体字符串化）；无法解析的变量渲染为空串（与 bianque 变量池
// 的静默空值语义一致）；{{host}} 等宿主占位原样保留（执行体的职责）。
func renderTemplate(tpl string, in workflow.Input) string {
	if !strings.Contains(tpl, "{{") {
		return tpl
	}
	return varRefRe.ReplaceAllStringFunc(tpl, func(m string) string {
		name := strings.TrimSpace(m[2 : len(m)-2])
		if name == "" {
			return m
		}
		if name == "input" {
			return runInput(in)
		}
		base := name
		if i := strings.IndexByte(name, '.'); i > 0 {
			base = name[:i]
		}
		if v, ok := in.Values[base]; ok {
			return valueToString(v)
		}
		if isHostPlaceholder(name) {
			return m // 宿主状态占位：留给执行体
		}
		return "" // 未解析变量：bianque 变量池静默空值
	})
}

// isHostPlaceholder 已知的宿主状态占位（不参与节点输出解析）。
func isHostPlaceholder(name string) bool {
	switch name {
	case "host", "summary", "followups":
		return true
	}
	return false
}

// renderArgs 递归渲染参数模板里的字符串值；map/slice 走一层展开。
func renderArgs(args map[string]any, in workflow.Input) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = renderArgValue(v, in)
	}
	return out
}

func renderArgValue(v any, in workflow.Input) any {
	switch t := v.(type) {
	case string:
		return renderTemplate(t, in)
	case map[string]any:
		return renderArgs(t, in)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = renderArgValue(item, in)
		}
		return out
	default:
		return v
	}
}

// valueToString 输出值 → 模板字符串（JSON 值给原始 JSON 文本）。
func valueToString(v workflow.Value) string {
	if s, err := v.AsString(); err == nil {
		return s
	}
	return string(v.Raw)
}

// runInput 读链根输入（Run 调用时给出）。
func runInput(in workflow.Input) string {
	if v, ok := in.Run["input"]; ok {
		if s, err := v.AsString(); err == nil {
			return s
		}
	}
	return ""
}

// valuesFromMap 工具返回值 → 节点输出：result=整包 JSON（供变量/指针下钻）
// + 各顶层字段（基础类型保真：string/bool/number 直出，其余 JSON）。
func valuesFromMap(m map[string]any) (workflow.Values, error) {
	whole, err := workflow.JSON(m)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "wfengine: 工具返回值无法序列化")
	}
	out := workflow.Values{"result": whole}
	for k, v := range m {
		if k == "result" {
			continue // 保留整包键，字段同名不覆盖（避免自指）
		}
		val, err := scalarValue(v)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "wfengine: 工具返回字段 %q 无法序列化", k)
		}
		out[k] = val
	}
	return out, nil
}

// scalarValue 基础类型直出、复合类型 JSON（类型保真：下游直接绑定不丢型）。
func scalarValue(v any) (workflow.Value, error) {
	switch t := v.(type) {
	case string:
		return workflow.String(t), nil
	case bool:
		return workflow.Bool(t), nil
	case float64:
		return workflow.Number(t), nil
	case float32:
		return workflow.Number(float64(t)), nil
	case int:
		return workflow.Int(int64(t)), nil
	case int64:
		return workflow.Int(t), nil
	case int32:
		return workflow.Int(int64(t)), nil
	default:
		return workflow.JSON(v)
	}
}
