package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ─────────────────────────────────────────────────────────────────────────────
// 死边族判据（批次四百二十）
//
// # 这族缺陷是什么
//
// 图模型把「分支表达」放在**边上**（edge.port）：condition 节点按命中的 case id
// 激活对应端口的出边；普通节点激活 `out` 端口；`on_error=fail-branch` 激活 `fail`
// 端口。**端口没人监听 ⇒ 那条边永不激活** ⇒ AND 汇聚判定不满足 ⇒ 下游节点
// 被 skip ⇒ 链**静默截断**：没有 error、没有 abort、终报显示「跑完了」。
//
// ⭐ 静默截断是本仓最该消灭的失败形态（AGENTS.md：退役不能变「静默失效」，
// 同一个道理适用于图校验——**校验期该拦的没拦，等于把失败推到运行期**）。
//
// # 为什么这三类必须在校验期拦（而不是运行期退化）
//
// 1. **fail-branch 无 fail 出边**：DSL 注释（graph_v3.go）明写「无该边退化为
//    terminate」⇒ 运行期**本该**终止整图。但 `graphErrPolicy` 对 fail-branch
//    **恒返回** `[]string{GraphPortFail}` ⇒ 执行面的 `len(ports)==0` 分支
//    **永不成立** ⇒ 退化语义是**死分支**。⇒ 现象：链静默截断。
// 2. **case 无出边**：case 命中但无监听者 ⇒ 同上静默截断。
// 3. **端口写错**（非 condition 节点带 case 端口 / condition 节点带 `out`）：
//    运行期普通节点只激活 `out`、condition 只激活命中的 case id ⇒ 这些边
//    **永久静默**。校验期放行 ⇒ 用户以为连上了，实际是死边。
//
// ⇒ 三条都在**保存/装载/迁移期**拦下（同一套 `ValidateGraph` ⇒ 两源一条法律）。

// TestValidateGraphDetectsFailBranchWithoutFailEdge：on_error=fail-branch 的节点
// 必须有 fail 出边，否则报「fail 分支无出边」。
func TestValidateGraphDetectsFailBranchWithoutFailEdge(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/dead-fail", Name: "dead-fail", Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活", OnError: ErrPolicyFailBranch},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/y", Instruction: "干活"},
		},
		Edges: []GraphEdge{{From: "n1", To: "n2"}},
	}
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "fail") {
		t.Fatalf("fail-branch 无 fail 出边应报问题，实际: %v", probs)
	}
	// ⭐ 判据要有牙齿：报错文案必须点名「fail 出边」这件事——
	// 只报一个泛泛的「节点有问题」的话，用户不知道该连哪条边。
	if !hasIssueContaining(probs, "fail 出边") {
		t.Fatalf("问题文案应点名「fail 出边」，实际: %v", probs)
	}
}

// TestValidateGraphAcceptsFailBranchWithFailEdge：补上 fail 出边后必须放行
// （否则这条规则就成了「永远报」的假红）。
func TestValidateGraphAcceptsFailBranchWithFailEdge(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/ok-fail", Name: "ok-fail", Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活", OnError: ErrPolicyFailBranch},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/y", Instruction: "干活"},
			{ID: "n3", Type: GraphNodeAgent, Agent: "specialists/z", Instruction: "干活"},
		},
		Edges: []GraphEdge{
			{From: "n1", To: "n2"},
			{From: "n1", Port: GraphPortFail, To: "n3"},
		},
	}
	if probs := ValidateGraph(g); len(probs) > 0 {
		t.Fatalf("有 fail 出边时不应报问题，实际: %v", probs)
	}
}

// TestValidateGraphDetectsCaseWithoutOutEdge：每个 case id 至少要有一条出边。
func TestValidateGraphDetectsCaseWithoutOutEdge(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/dead-case", Name: "dead-case", Version: GraphVersion,
		Nodes: []GraphNode{
			{
				ID: "n1", Type: GraphNodeCondition,
				Cases: []GraphCase{
					{ID: "low", When: &ChainWhen{Field: "sys.input", Op: "eq", Value: "low"}},
					{ID: GraphCaseDefault},
				},
			},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
		},
		Edges: []GraphEdge{{From: "n1", Port: GraphCaseDefault, To: "n2"}},
	}
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "low") {
		t.Fatalf("无出边的 case 应被点名（low），实际: %v", probs)
	}
	// ⭐ 判据要钉住「点名哪个 case」——只说「有 case 没有出边」的话，
	// 用户得自己逐个 case 对照才知道漏了哪条。
	if !hasIssueContaining(probs, "无出边") {
		t.Fatalf("问题文案应含「无出边」，实际: %v", probs)
	}
}

// TestValidateGraphAcceptsAllCasesWithOutEdge：每个 case 都有出边时放行。
func TestValidateGraphAcceptsAllCasesWithOutEdge(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/ok-case", Name: "ok-case", Version: GraphVersion,
		Nodes: []GraphNode{
			{
				ID: "n1", Type: GraphNodeCondition,
				Cases: []GraphCase{
					{ID: "low", When: &ChainWhen{Field: "sys.input", Op: "eq", Value: "low"}},
					{ID: GraphCaseDefault},
				},
			},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
			{ID: "n3", Type: GraphNodeAgent, Agent: "specialists/y", Instruction: "干活"},
		},
		Edges: []GraphEdge{
			{From: "n1", Port: "low", To: "n2"},
			{From: "n1", Port: GraphCaseDefault, To: "n3"},
		},
	}
	if probs := ValidateGraph(g); len(probs) > 0 {
		t.Fatalf("每个 case 都有出边时不应报问题，实际: %v", probs)
	}
}

// TestValidateGraphDetectsInvalidPortOnNonConditionNode：非 condition 节点只能
// 用 out / fail 端口——写 case 端口的边运行期永不激活（永久静默死边）。
func TestValidateGraphDetectsInvalidPortOnNonConditionNode(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/dead-port", Name: "dead-port", Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/y", Instruction: "干活"},
		},
		Edges: []GraphEdge{{From: "n1", Port: "low_conf", To: "n2"}},
	}
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "low_conf") {
		t.Fatalf("非 condition 节点的非法端口应被点名（low_conf），实际: %v", probs)
	}
}

// TestValidateGraphDetectsOutPortOnConditionNode：condition 节点不能用 out 端口
// （运行期它只激活命中的 case id ⇒ out 边永不激活 ⇒ 死边）。
func TestValidateGraphDetectsOutPortOnConditionNode(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/dead-out", Name: "dead-out", Version: GraphVersion,
		Nodes: []GraphNode{
			{
				ID: "n1", Type: GraphNodeCondition,
				Cases: []GraphCase{
					{ID: "low", When: &ChainWhen{Field: "sys.input", Op: "eq", Value: "low"}},
					{ID: GraphCaseDefault},
				},
			},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
		},
		Edges: []GraphEdge{{From: "n1", Port: GraphPortOut, To: "n2"}},
	}
	probs := ValidateGraph(g)
	if !hasIssueContaining(probs, "out") {
		t.Fatalf("condition 节点的 out 端口应被点名，实际: %v", probs)
	}
}

// TestValidateGraphDeadEdgeMessagesPointAtEdgeIndex：死边类问题必须带**边下标**
// ——控制台靠 `edges[i]` 前缀把问题定位到具体那条边（web/src/utils/chainGraph/spec.ts
// 的 graphIssueEdgeIndex 只认这个前缀）。
//
// ⭐ 这条是「问题能不能被定位」的判据：文案说「有端口不合法」但不带下标 ⇒
// 用户看到清单红字却点不出是哪条边 ⇒ 等于没报。
func TestValidateGraphDeadEdgeMessagesPointAtEdgeIndex(t *testing.T) {
	g := &GraphDef{
		Slug: "workflow/custom/dead-idx", Name: "dead-idx", Version: GraphVersion,
		Nodes: []GraphNode{
			{ID: "n1", Type: GraphNodeAgent, Agent: "specialists/x", Instruction: "干活"},
			{ID: "n2", Type: GraphNodeAgent, Agent: "specialists/y", Instruction: "干活"},
		},
		Edges: []GraphEdge{{From: "n1", Port: "low_conf", To: "n2"}},
	}
	probs := ValidateGraph(g)
	found := false
	for _, p := range probs {
		if strings.Contains(p, "edges[0]") {
			found = true
		}
	}
	if !found {
		t.Fatalf("端口非法类问题应带边下标（edges[0]）以便控制台定位，实际: %v", probs)
	}
}

// TestValidateGraphDeadEdgeParityWithTS 跨语言对拍：读**共享期望单源**
// （web/src/utils/chainGraph/graphDeadEdgeParity.json），与前端
// deadedge.test.ts 的同一条对拍用例读**同一个文件**。
//
// ⭐ **为什么必须单源**（批次四百三十三）：此前两侧**各自写死一份**期望清单 ⇒
// 那不是对拍，只是两份会各自漂移的副本——实测：Go 侧改了文案，前端那份只是
// 「过时的副本」，前端测试**根本不知道 Go 侧变了** ⇒ 漂移无人拦。
// ⇒ 期望清单抽成**一个 JSON**，两侧都读它 ⇒ 任一侧改了文案而没改这里 ⇒
// **两侧同时红** ⇒ 才是真双向对拍。
//
// ⚠️ 口径 = **集合相等**（逐条包含 + 条数相等），不依赖排序实现：两侧校验流程
// 顺序本来不同；且中文按字节序（Go sort.Strings）与按 UTF-16 码元序（JS
// Array.sort）排序结果可能不同 ⇒ 排序比较会引入跨语言假红。
func TestValidateGraphDeadEdgeParityWithTS(t *testing.T) {
	// 批六四六拆仓：共享期望单源（graphDeadEdgeParity.json）随前端代码迁
	// bianque-frontend 仓（前端 deadedge.test.ts 读其本仓文件）；Go 侧读兄弟仓。
	// 兄弟仓缺失（CI 只 checkout 本仓）⇒ 明确跳过——单源对拍由本地开发（兄弟在位）
	// 全检，不装作检查过。
	parityPath := filepath.Join("..", "..", "..", "bianque-frontend", "src", "utils", "chainGraph", "graphDeadEdgeParity.json")
	raw, err := os.ReadFile(parityPath)
	if err != nil {
		if os.IsNotExist(err) {
			t.Skipf("前端兄弟仓不在位（%s）——死边对拍单源已迁 bianque-frontend 仓", parityPath)
		}
		t.Fatalf("读共享期望单源失败: %v", err)
	}
	var parity struct {
		Graph struct {
			Nodes []struct {
				ID    string `json:"id"`
				Type  string `json:"type"`
				Agent string `json:"agent"`
				Instr string `json:"instruction"`
				OnErr string `json:"on_error"`
				Cases []struct {
					ID   string `json:"id"`
					When *struct {
						Field string `json:"field"`
						Op    string `json:"op"`
						Value string `json:"value"`
					} `json:"when"`
				} `json:"cases"`
			} `json:"nodes"`
			Edges []struct {
				From string `json:"from"`
				To   string `json:"to"`
				Port string `json:"port"`
			} `json:"edges"`
		} `json:"graph"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal(raw, &parity); err != nil {
		t.Fatalf("解析共享期望单源失败: %v", err)
	}
	g := &GraphDef{Slug: "workflow/custom/demo", Name: "demo", Version: GraphVersion}
	for _, n := range parity.Graph.Nodes {
		gn := GraphNode{ID: n.ID, Type: n.Type, Agent: n.Agent, Instruction: n.Instr, OnError: n.OnErr}
		for _, c := range n.Cases {
			gc := GraphCase{ID: c.ID}
			if c.When != nil {
				gc.When = &ChainWhen{Field: c.When.Field, Op: c.When.Op, Value: c.When.Value}
			}
			gn.Cases = append(gn.Cases, gc)
		}
		g.Nodes = append(g.Nodes, gn)
	}
	for _, e := range parity.Graph.Edges {
		g.Edges = append(g.Edges, GraphEdge{From: e.From, To: e.To, Port: e.Port})
	}
	probs := ValidateGraph(g)
	if len(probs) != len(parity.Problems) {
		t.Fatalf("问题条数应与共享期望一致（%d），实际 %d: %v", len(parity.Problems), len(probs), probs)
	}
	for _, w := range parity.Problems {
		if !hasIssueContaining(probs, w) {
			t.Fatalf("缺少与共享期望逐字相同的问题：%s\n实际清单: %v", w, probs)
		}
	}
}
