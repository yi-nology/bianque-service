package agents

import (
	"strings"
	"testing"
)

// 合法图（单入口 + 扇出 + 汇聚）：
//
//	n1(agent,入口) ─┬─→ n2(tool) ──────┐
//	                └─→ n3(condition) ─┴─→ n4(approval) ─→ n5(notify)
//
// n1 的两条出边 = 并行发散；n4 的两条入边 = 汇聚等待。
func validGraph() *GraphDef {
	return &GraphDef{
		Slug:    "workflow/custom/demo",
		Name:    "demo",
		Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/io-analysis", Instruction: "分析 {{sys.input}}"},
			{ID: "n2", Type: GraphNodeTool, Tool: "ask-ops.get_performance_snapshot", Args: map[string]any{"host": "{{sys.host}}"}},
			{
				ID: "n3", Type: GraphNodeCondition,
				Cases: []GraphCase{
					{ID: "low", When: &ChainWhen{Field: "n1.output.confidence", Op: "eq", Value: "low"}},
					{ID: GraphCaseDefault},
				},
			},
			{ID: "n4", Type: GraphNodeApproval, Prompt: "是否继续？"},
			{ID: "n5", Type: GraphNodeNotify, Message: "完成：{{n1.output.summary}}"},
		},
		Edges: []GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", To: "n3"},
			{From: "n3", Port: "low", To: "n4"},
			{From: "n3", Port: GraphCaseDefault, To: "n5"},
			{From: "n2", To: "n4"},
			{From: "n4", To: "n5"},
		},
	}
}

func hasIssueContaining(probs []string, sub string) bool {
	for _, p := range probs {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}

func TestValidateGraphAcceptsValidGraph(t *testing.T) {
	if probs := ValidateGraph(validGraph()); len(probs) > 0 {
		t.Fatalf("合法图不应有问题清单，实际: %v", probs)
	}
}

// 图级校验必须能抓到「环」——这是树模型下不存在的缺陷面（树天然无环）。
// TestValidateGraphDetectsCaseMergeIntoSameNode 「不同 case 的出边汇入同一节点」⇒ 报。
//
// ⭐ 这是批次四百三十一新增的规则（用户拍板「规则化」）：AND 汇聚要求**全部**入边
// 激活，而**未命中的 case 的出边永不激活** ⇒ 两 case 汇入同一下游 ⇒ 该节点永远
// 等不齐 ⇒ 运行期**静默截断**（无 error、无 abort、终报仍说「跑完了」）。
// 校验期必须拦：当场能说清的问题，不要推到运行期变成「什么都没发生」。
func TestValidateGraphDetectsCaseMergeIntoSameNode(t *testing.T) {
	g := validGraph()
	// 把 default case 的出边改指 n4 ⇒ low 与 default 两个 case 汇入同一节点。
	for i := range g.Edges {
		if g.Edges[i].From == "n3" && g.Edges[i].Port == GraphCaseDefault {
			g.Edges[i].To = "n4"
		}
	}
	probs := ValidateGraph(g)
	// ⭐ 文案**逐字**钉住（TS 侧 web/src/utils/chainGraph/entryRules.test.ts
	// 断言同一串）⇒ 两侧漂移时必有一侧红（先例：deadedge.test.ts 的跨语言对拍）。
	if len(probs) != 1 {
		t.Fatalf("应恰好报 1 条（不同 case 汇入同一节点），实际 %d 条: %v", len(probs), probs)
	}
	want := "edges[2](n3→n4): 不同 case 的出边汇入同一节点 n4（激活组 n3/default 与 n3/low）——" +
		"AND 汇聚要求全部入边激活，而未命中的 case 的出边永不激活 ⇒ 该节点永远等不齐" +
		"（静默截断）；请让每个 case 指向各自的下游"
	if probs[0] != want {
		t.Fatalf("文案应逐字等于 TS 侧同串；\n Go: %s\nwant: %s", probs[0], want)
	}
}

// TestValidateGraphAllowsSameCaseMultipleEdges 同一 case 的多条出边指向同一下游 ⇒ 安全。
//
// 「同一激活组」内的多条出边会**一起**激活 ⇒ 不产生死等 ⇒ 不得误报。
func TestValidateGraphAllowsSameCaseMultipleEdges(t *testing.T) {
	g := validGraph()
	// n3 的 low case 再加一条同端口出边（仍指 n4）⇒ 同一激活组内两条边。
	g.Edges = append(g.Edges, GraphEdge{From: "n3", Port: "low", To: "n4"})
	if probs := ValidateGraph(g); hasIssueContaining(probs, "不同 case") {
		t.Fatalf("同一 case 的多条出边不应误报，实际: %v", probs)
	}
}

// TestValidateGraphDetectsCaseMergeAcrossConditions 不同 condition 的 case 汇入同一下游 ⇒ 报。
//
// 两个 condition 各自只会命中**自己**的一个 case ⇒ 两个 case 互斥 ⇒ 汇入同一下游
// 同样是死等。
func TestValidateGraphDetectsCaseMergeAcrossConditions(t *testing.T) {
	g := validGraph()
	g.Nodes = append(g.Nodes, GraphNode{
		ID: "n6", Type: GraphNodeCondition,
		Cases: []GraphCase{
			{ID: "low", When: &ChainWhen{Field: "n1.output.confidence", Op: "eq", Value: "low"}},
			{ID: GraphCaseDefault},
		},
	})
	// n6 的 low case 也指向 n4 ⇒ 与 n3 的 low case（不同 condition）汇入同一下游。
	g.Edges = append(g.Edges,
		GraphEdge{From: "n1", To: "n6"},
		GraphEdge{From: "n6", Port: "low", To: "n4"},
	)
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "不同 case") {
		t.Fatalf("不同 condition 的 case 汇入同一节点应报错，实际: %v", probs)
	}
}

// 图级校验必须能抓到「环」——这是树模型下不存在的缺陷面（树天然无环）。
func TestValidateGraphDetectsCycle(t *testing.T) {
	g := validGraph()
	g.Edges = append(g.Edges, GraphEdge{From: "n5", To: "n4"})
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "环") {
		t.Fatalf("应报出环，实际: %v", probs)
	}
}

func TestValidateGraphDetectsDanglingEdge(t *testing.T) {
	g := validGraph()
	g.Edges = append(g.Edges, GraphEdge{From: "n1", To: "ghost"})
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "不存在") {
		t.Fatalf("应报出悬空边目标，实际: %v", probs)
	}
}

// 多入口**合法**（批次四百三十一，用户拍板方案 B）：多个无入边节点 = 并行起跑，
// 正是 v2「链首 parallel」的图模型表达。
//
// ⚠️ 这条用例**改写过**：原断言是「多根 ⇒ 报『入口节点不唯一』」。该规则挡住了
// 沉淀通道（链首 parallel 迁不动 ⇒ 草稿必然被自家退役闸门拒 ⇒ 功能对任何多专家
// 会话不可用，见台账 §8.69）。
//
// ⭐ **牙口未削弱**：从「入口必须唯一」换成「**每个节点都必须从某个入口可达**」——
// 孤立节点/不可达分支照样报（见 TestValidateGraphDetectsUnreachableComponent）。
// ⇒ 「图不连通」仍有唯一且有牙齿的表达：**不被任何入口覆盖即报**。
func TestValidateGraphAllowsMultipleRoots(t *testing.T) {
	g := validGraph()
	g.Nodes = append(g.Nodes, GraphNode{ID: "n6", Type: GraphNodeNotify, Message: "另一个起点"})
	probs := ValidateGraph(g)
	if len(probs) > 0 {
		t.Fatalf("多入口（并行起跑）应合法，实际: %v", probs)
	}
	// 牙口：真正的孤立节点（与任何入口都不连通）仍必须报。
	iso := validGraph()
	iso.Nodes = append(iso.Nodes,
		GraphNode{ID: "n7", Type: GraphNodeNotify, Message: "环岛 a"},
		GraphNode{ID: "n8", Type: GraphNodeNotify, Message: "环岛 b"},
	)
	iso.Edges = append(iso.Edges, GraphEdge{From: "n7", To: "n8"}, GraphEdge{From: "n8", To: "n7"})
	if !hasIssueContaining(ValidateGraph(iso), "不可达") {
		t.Fatalf("孤立分支（不被任何入口覆盖）仍应报不可达")
	}
}

// 与入口不连通的环岛：既报环也报不可达（两处定位给出）。
func TestValidateGraphDetectsUnreachableComponent(t *testing.T) {
	g := validGraph()
	g.Nodes = append(g.Nodes,
		GraphNode{ID: "n7", Type: GraphNodeNotify, Message: "环岛 a"},
		GraphNode{ID: "n8", Type: GraphNodeNotify, Message: "环岛 b"},
	)
	g.Edges = append(g.Edges,
		GraphEdge{From: "n7", To: "n8"},
		GraphEdge{From: "n8", To: "n7"},
	)
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "不可达") {
		t.Fatalf("应报出不可达节点，实际: %v", probs)
	}
	if !hasIssueContaining(probs, "环") {
		t.Fatalf("应报出环，实际: %v", probs)
	}
}

func TestValidateGraphDetectsDuplicateNodeID(t *testing.T) {
	g := validGraph()
	g.Nodes = append(g.Nodes, GraphNode{ID: "n1", Type: GraphNodeNotify, Message: "重复"})
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "重复") {
		t.Fatalf("应报出节点 id 重复，实际: %v", probs)
	}
}

func TestValidateGraphRequiresDefaultCase(t *testing.T) {
	g := validGraph()
	g.Nodes[2].Cases = g.Nodes[2].Cases[:1] // 去掉 default case
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "default case") {
		t.Fatalf("应报出缺 default case，实际: %v", probs)
	}
}

func TestValidateGraphDetectsPortNotMatchingCase(t *testing.T) {
	g := validGraph()
	g.Edges[2].Port = "nosuchcase"
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "未命中任何 case") {
		t.Fatalf("应报出端口未命中 case，实际: %v", probs)
	}
}

func TestValidateGraphDetectsVarRefIssues(t *testing.T) {
	t.Run("引用不存在的节点", func(t *testing.T) {
		g := validGraph()
		g.Nodes[4].Message = "{{ghost.output.summary}}"
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "不存在的节点") {
			t.Fatalf("应报出不存在的节点引用，实际: %v", probs)
		}
	})
	t.Run("自引用", func(t *testing.T) {
		g := validGraph()
		g.Nodes[4].Message = "{{n5.output.summary}}"
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "自引用") {
			t.Fatalf("应报出自引用，实际: %v", probs)
		}
	})
	t.Run("非上游引用（并行分支互引）", func(t *testing.T) {
		g := validGraph()
		// n4 引用 n2：n2 与 n4 之间无路径（n2→n3→n4 有路径，其实有）——
		// 改引 n5（n5 是 n4 的下游）⇒ 报非上游。
		g.Nodes[3].Prompt = "{{n5.output.summary}}"
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "非上游节点") {
			t.Fatalf("应报出非上游引用，实际: %v", probs)
		}
	})
	t.Run("合法上游引用不误报", func(t *testing.T) {
		g := validGraph()
		g.Nodes[3].Prompt = "{{n1.output.summary}}" // n1 是 n4 的祖先
		probs := ValidateGraph(g)
		if hasIssueContaining(probs, "非上游节点") {
			t.Fatalf("祖先引用不应被报非上游，实际: %v", probs)
		}
	})
}

func TestValidateGraphNodeFieldRules(t *testing.T) {
	t.Run("agent 禁 workflow/ 前缀", func(t *testing.T) {
		g := validGraph()
		g.Nodes[0].Agent = "workflow/other-chain"
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "叶子专家") {
			t.Fatalf("应报出禁 engine/workflow/ 前缀，实际: %v", probs)
		}
	})
	t.Run("agent 缺 instruction", func(t *testing.T) {
		g := validGraph()
		g.Nodes[0].Instruction = ""
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "缺 instruction") {
			t.Fatalf("应报出缺 instruction，实际: %v", probs)
		}
	})
	t.Run("execute 缺 reason", func(t *testing.T) {
		g := validGraph()
		g.Nodes = append(g.Nodes, GraphNode{ID: "n7", Type: GraphNodeExecute, Steps: []string{"ls"}})
		g.Edges = append(g.Edges, GraphEdge{From: "n5", To: "n7"})
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "缺 reason") {
			t.Fatalf("应报出 execute 缺 reason，实际: %v", probs)
		}
	})
	t.Run("非法 on_error", func(t *testing.T) {
		g := validGraph()
		g.Nodes[0].OnError = "whatever"
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "非法 on_error") {
			t.Fatalf("应报出非法 on_error，实际: %v", probs)
		}
	})
	t.Run("default-value 缺 default_value", func(t *testing.T) {
		g := validGraph()
		g.Nodes[0].OnError = ErrPolicyDefaultValue
		probs := ValidateGraph(g)
		if !hasIssueContaining(probs, "缺 default_value") {
			t.Fatalf("应报出缺 default_value，实际: %v", probs)
		}
	})
}

func TestValidateGraphEnforcesNodeBudget(t *testing.T) {
	g := validGraph()
	// 造一条超预算的链：n5 之后串一串通知节点。
	prev := "n5"
	for i := 0; i < GraphNodeMax; i++ {
		id := "x" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		g.Nodes = append(g.Nodes, GraphNode{ID: id, Type: GraphNodeNotify, Message: "m"})
		g.Edges = append(g.Edges, GraphEdge{From: prev, To: id})
		prev = id
	}
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "超上限") {
		t.Fatalf("应报出节点数超上限，实际: %v", probs)
	}
}

// 版本分派：version≥3 ⇒ 图模型；缺省 ⇒ v2 树模型。
func TestParseChainDefYAMLDispatchesByVersion(t *testing.T) {
	graphYAML := `
slug: workflow/custom/demo
name: demo
version: 3
route_priority: P3
route_keywords: [disk]
nodes:
  - id: n1
    type: agent
    agent: specialists/io-analysis
    instruction: "分析"
edges: []
`
	def, err := ParseChainDefYAML([]byte(graphYAML))
	if err != nil {
		t.Fatalf("图模型解析失败: %v", err)
	}
	if !def.IsGraph() {
		t.Fatalf("version=3 应走图模型")
	}
	if def.Graph.Version != GraphVersion {
		t.Fatalf("图版本号应为 %d，实际 %d", GraphVersion, def.Graph.Version)
	}
	if def.RoutePriority != "P3" {
		t.Fatalf("路由字段应从图模型拷回 ChainDef，实际 %q", def.RoutePriority)
	}

	treeYAML := `
slug: workflow/custom/legacy
steps:
  - agent: specialists/io-analysis
    instruction: "分析"
`
	def2, err := ParseChainDefYAML([]byte(treeYAML))
	if err != nil {
		t.Fatalf("树模型解析失败: %v", err)
	}
	if def2.IsGraph() {
		t.Fatalf("缺省 version 应走 v2 树模型")
	}
	if len(def2.Steps) != 1 {
		t.Fatalf("树模型应解析出 1 步，实际 %d", len(def2.Steps))
	}
}

// 模板语法：提取、渲染、未解析留痕（不静默）。
func TestParseVarRefsAndRenderTemplate(t *testing.T) {
	refs := ParseVarRefs("a {{n1.output.confidence}} b {{ sys.host }} c {{input}}")
	if len(refs) != 3 {
		t.Fatalf("应提取 3 个引用，实际 %d: %v", len(refs), refs)
	}
	if refs[0].Raw != "n1.output.confidence" {
		t.Fatalf("首引用原文应逐字保留，实际 %q", refs[0].Raw)
	}
	if len(refs[0].Path) != 3 || refs[0].Path[0] != "n1" {
		t.Fatalf("首引用路径应切为 3 段，实际 %v", refs[0].Path)
	}

	lookup := func(path []string) (any, bool) {
		if len(path) == 1 && path[0] == "input" {
			return "hello", true
		}
		if len(path) == 3 && path[0] == "n1" && path[1] == "output" && path[2] == "confidence" {
			return "low", true
		}
		return nil, false
	}
	out, unresolved := RenderTemplate("conf={{n1.output.confidence}} in={{input}} miss={{n9.output.x}}", lookup)
	if out != "conf=low in=hello miss=" {
		t.Fatalf("渲染结果不符，实际 %q", out)
	}
	if len(unresolved) != 1 || unresolved[0] != "n9.output.x" {
		t.Fatalf("未解析引用应逐条留痕，实际 %v", unresolved)
	}
}

// 判定比较：任意类型（数字跨类型、布尔、列表）。
func TestCompareGraphValue(t *testing.T) {
	cases := []struct {
		op   string
		got  any
		want any
		ok   bool
	}{
		{"eq", "low", "low", true},
		{"eq", "low", "high", false},
		{"ne", "low", "high", true},
		{"eq", 1, 1.0, true}, // 数字跨类型
		{"eq", true, true, true},
		{"eq", true, "true", false}, // 布尔不与字符串混同
		{"in", "low", []any{"low", "medium"}, true},
		{"in", "x", []any{"low", "medium"}, false},
		{"contains", "abc def", []any{"def"}, true},
		{"contains", "abc", []any{"zzz"}, false},
		{"unknownop", "a", "a", false},
	}
	for _, c := range cases {
		if got := CompareGraphValue(c.op, c.got, c.want); got != c.ok {
			t.Fatalf("op=%s got=%v want=%v：期望 %v，实际 %v", c.op, c.got, c.want, c.ok, got)
		}
	}
}

// 图节点 → 执行面形状投影（六类节点执行器复用点）。
func TestGraphNodeToStepProjection(t *testing.T) {
	n := GraphNode{
		ID: "n1", Type: GraphNodeAgent, Agent: "specialists/io-analysis",
		Instruction: "分析", Tool: "srv.tool", Args: map[string]any{"a": 1},
		Prompt: "p", Message: "m", Reason: "r", Steps: []string{"ls"}, Rollback: "rb",
	}
	s := n.GraphNodeToStep()
	if s.Type != GraphNodeAgent || s.Agent != "specialists/io-analysis" || s.Instruction != "分析" {
		t.Fatalf("agent 字段投影不符: %+v", s)
	}
	if s.Tool != "srv.tool" || s.Prompt != "p" || s.Message != "m" || s.Reason != "r" {
		t.Fatalf("其它类型字段投影不符: %+v", s)
	}
	if len(s.Steps) != 1 || s.Steps[0] != "ls" || s.Rollback != "rb" {
		t.Fatalf("execute 字段投影不符: %+v", s)
	}
	// 图模型没有 then/else/branches——投影后必须为空（条件分支由图调度层负责）。
	if s.Then != nil || s.Else != nil || s.Branches != nil {
		t.Fatalf("图节点投影不应带出树结构: %+v", s)
	}
}

// 缺省错误策略表（存量模板迁过来行为不变的关键）。
func TestEffectiveOnErrorDefaults(t *testing.T) {
	cases := map[string]string{
		GraphNodeAgent:     ErrPolicyContinueOnError,
		GraphNodeTool:      ErrPolicyContinueOnError,
		GraphNodeNotify:    ErrPolicyContinueOnError,
		GraphNodeCondition: ErrPolicyTerminate,
		GraphNodeApproval:  ErrPolicyTerminate,
		GraphNodeExecute:   ErrPolicyTerminate,
	}
	for typ, want := range cases {
		if got := (GraphNode{Type: typ}).EffectiveOnError(); got != want {
			t.Fatalf("节点类型 %s 缺省策略应为 %s，实际 %s", typ, want, got)
		}
	}
	// 显式声明优先
	if got := (GraphNode{Type: GraphNodeAgent, OnError: ErrPolicyFailBranch}).EffectiveOnError(); got != ErrPolicyFailBranch {
		t.Fatalf("显式 on_error 应优先，实际 %s", got)
	}
}
