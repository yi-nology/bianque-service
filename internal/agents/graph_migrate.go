package agents

// v2 树模型 → v3 图模型 的一次性迁移（spec 2026-10-22 §5.9）。
//
// 为什么需要它：链模板是**用户自建内容**（不是代码），模型换代不能靠「改代码
// 就自动兼容」——存量模板必须被显式转换。转换规则写死且**可重放**（同一棵树
// 两次转换结果逐字一致），迁移器因此可以安全重跑（幂等）。
//
// 转换语义对照（v2 树 → v3 图）：
//
//	v2 顺序步骤        → 节点 + out 边串联
//	v2 condition       → condition 节点（cases: then=原判定 / default）+ 两条端口边
//	v2 parallel        → **不落节点**：各分支首节点由上游多出边指向（发散），
//	                     各分支末节点多出边指向下游（汇聚）——并行语义由图表达
//	v2 空分支 condition → 透传（不落节点）：v2 里「两个分支都空」= 无条件通过，
//	                     链继续往下走；图模型若落一个无出边的 condition 会把链截断
//
// 节点 id 由路径派生（"0"→n1、"1/then/0"→n2_then_1、"2/branch/0/1"→n3_branch_1_2）：
// 稳定、可重放、不随转换次数漂移。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// migrateNodeID 路径 → 稳定节点 id（字符集 [A-Za-z0-9_-]，符合图模型 id 规则）。
//
// 序号**全部 1 基**（"0"→n1、"1/then/0"→n2_then_1、"2/branch/0/1"→n3_branch_1_2）：
// 读起来是「第几个」而不是「第几个减一」；路径本身是 0 基的（v2 约定），转换器
// 在这一层做一次 1 基化，之后 id 与路径不再有算术关系（只保持可重放）。
func migrateNodeID(path string) string {
	segs := strings.Split(path, "/")
	out := make([]string, 0, len(segs))
	for i, s := range segs {
		if n, err := strconv.Atoi(s); err == nil {
			if i == 0 {
				// 顶层序号带 n 前缀（n1=第一个节点）；子序号不带（then_1 / branch_1_2）。
				out = append(out, fmt.Sprintf("n%d", n+1))
			} else {
				out = append(out, strconv.Itoa(n+1))
			}
			continue
		}
		out = append(out, s)
	}
	return strings.Join(out, "_")
}

// graphMigrator 迁移器状态（一次转换一个实例）。
type graphMigrator struct {
	g     *GraphDef
	seen  map[string]bool
	probs []string
}

// MigrateChainToGraph v2 树模型链 → v3 图模型链。
//
// 返回（转换结果, 问题清单）。问题清单非空 ⇒ 转换结果不可用（调用方应拒写库）。
// 已是图模型的链（def.IsGraph()）原样返回（幂等：迁移器可重跑）。
func MigrateChainToGraph(def *ChainDef) (*GraphDef, []string) {
	return MigrateChainToGraphWithBudget(def, GraphBudget{})
}

// MigrateChainToGraphWithBudget v2 树模型链 → v3 图模型链（带校验预算）。
//
// ⭐ 为什么要带预算（批次四百二十）：迁移结果要过图级校验，而校验期与执行期
// **共用同一份预算** ⇒ 迁移器也得用同一份——否则「迁移器按 20 拒、运行按 64 跑」
// 两套口径并存，或「运行配小了却能迁出超限的图」。
func MigrateChainToGraphWithBudget(def *ChainDef, budget GraphBudget) (*GraphDef, []string) {
	if def == nil {
		return nil, []string{"链定义为空"}
	}
	if def.IsGraph() {
		return def.Graph, nil // 幂等：已是图模型，原样返回
	}
	m := &graphMigrator{
		g: &GraphDef{
			Slug:          def.Slug,
			Name:          def.Name,
			Version:       GraphVersion,
			RoutePriority: def.RoutePriority,
			RouteGroup:    def.RouteGroup,
			RouteKeywords: def.RouteKeywords,
			Symptoms:      def.Symptoms,
			RouteDesc:     def.RouteDesc,
		},
		seen: map[string]bool{},
	}
	heads, _ := m.convertSeq(def.Steps, "")
	if len(m.g.Nodes) == 0 {
		m.probs = append(m.probs, "转换后无节点（链内容为空或全是空分支）")
		return nil, m.probs
	}
	// 单入口校验：图模型要求恰好一个无入边节点。
	inDeg := map[string]int{}
	for _, e := range m.g.Edges {
		inDeg[e.To]++
	}
	var roots []string
	for _, n := range m.g.Nodes {
		if inDeg[n.ID] == 0 {
			roots = append(roots, n.ID)
		}
	}
	sort.Strings(roots)
	if len(roots) > 1 {
		m.probs = append(m.probs, fmt.Sprintf("转换后有 %d 个入口节点（%s）：图模型要求单入口——链首若是 parallel 节点（多分支并发起步），需人工改为单入口",
			len(roots), strings.Join(roots, ", ")))
	}
	// 转换结果必须自洽（图级校验走同一条法律）。
	m.probs = append(m.probs, ValidateGraphWithBudget(m.g, budget)...)
	if len(m.probs) > 0 {
		return nil, m.probs
	}
	_ = heads
	return m.g, nil
}

// convertSeq 转换一串步骤，返回（入口节点集, 出口节点集）。
func (m *graphMigrator) convertSeq(steps []ChainStep, pathPrefix string) (heads, tails []string) {
	pending := []string{} // 待连接的上游出口（空=本段是链首）
	// defaultPending：上一节点留下的「default 分支待连」请求（批次四百二十）。
	// 连向的是**本轮的下一个节点**——它此刻还没转换出来 ⇒ 转换完再补。
	var defaultPending []deferredEdge
	for i, s := range steps {
		path := fmt.Sprintf("%s%d", pathPrefix, i)
		h, t, deferred := m.convertStep(s, path, pending)
		// 上一节点留下的 default 请求 ⇒ 连到本节点入口（v2 else 空 = 继续往下走）。
		for _, d := range defaultPending {
			for _, x := range h {
				m.addEdge(d.from, x, d.port)
			}
		}
		defaultPending = deferred
		if len(heads) == 0 {
			heads = h
		}
		pending = t
	}
	// 收尾：链尾的 default 请求没有后继可连 ⇒ 留给 ValidateGraph 报
	// 「case 无出边」（**响亮失败**优于静默截断）。
	return heads, pending
}

// deferredEdge 延后补边请求（批次四百二十）：{from, port} —— 待连到**后续节点**。
type deferredEdge struct {
	from string
	port string
}

// convertStep 转换单个步骤（含其子树），返回（入口节点集, 出口节点集, 延后补边请求）。
// incoming 是待连接的上游出口。
func (m *graphMigrator) convertStep(s ChainStep, path string, incoming []string) (heads, tails []string, deferred []deferredEdge) {
	switch ChainStepType(s) {
	case "condition":
		// 两个分支都空 ⇒ 透传（v2 语义：条件不产生任何效果，链继续往下走）。
		// 不落节点：图模型里一个无出边的 condition 会把链截断（分支走完就停），
		// 与 v2 的「继续」语义相反。
		if len(s.Then) == 0 && len(s.Else) == 0 {
			return incoming, incoming, nil
		}
		id := migrateNodeID(path)
		cases := []GraphCase{}
		if s.When != nil {
			cases = append(cases, GraphCase{ID: "then", When: s.When})
		}
		cases = append(cases, GraphCase{ID: GraphCaseDefault})
		m.addNode(GraphNode{ID: id, Type: GraphNodeCondition, Cases: cases})
		for _, p := range incoming {
			m.addEdge(p, id, "")
		}
		var exits []string
		if len(s.Then) > 0 {
			h, t := m.convertSeq(s.Then, path+"/then/")
			for _, x := range h {
				m.addEdge(id, x, "then")
			}
			exits = append(exits, t...)
		}
		if len(s.Else) > 0 {
			h, t := m.convertSeq(s.Else, path+"/else/")
			for _, x := range h {
				m.addEdge(id, x, GraphCaseDefault)
			}
			exits = append(exits, t...)
		} else {
			// ⭐ else 为空 ⇒ v2 语义是「条件不成立 ⇒ 跳过 then ⇒ 继续往下走」
			// （批次四百二十）。图模型里 default case 必须有出边（否则该 case 命中
			// 时无人监听 ⇒ **链静默截断**：没有 error、没有 abort、终报说跑完了）。
			// 「往下走」指向尚未转换的后续节点 ⇒ 延后补边（由 convertSeq 在下一
			// 节点转换完成后连上）。
			//
			// ⚠️ 若 condition 在链尾 ⇒ 没有后续节点可连 ⇒ 留给 ValidateGraph 报
			// 「case 无出边」——**响亮失败**优于静默截断。
			deferred = append(deferred, deferredEdge{from: id, port: GraphCaseDefault})
		}
		return []string{id}, exits, deferred
	case "parallel":
		// parallel 节点本身不落节点：并行语义由「多条出边」表达。
		var in, exits []string
		for bi, br := range s.Branches {
			if len(br.Steps) == 0 {
				continue
			}
			h, t := m.convertSeq(br.Steps, fmt.Sprintf("%s/branch/%d/", path, bi))
			for _, p := range incoming {
				for _, x := range h {
					m.addEdge(p, x, "")
				}
			}
			in = append(in, h...)
			exits = append(exits, t...)
		}
		if len(exits) == 0 {
			// 全空分支 ⇒ 透传（与空 condition 同理）。
			return incoming, incoming, nil
		}
		return in, exits, nil
	default:
		id := migrateNodeID(path)
		m.addNode(GraphNode{
			ID:          id,
			Type:        ChainStepType(s),
			Agent:       s.Agent,
			Instruction: s.Instruction,
			Skill:       s.Skill,
			Tool:        s.Tool,
			Args:        s.Args,
			Prompt:      s.Prompt,
			Message:     s.Message,
			Reason:      s.Reason,
			Steps:       s.Steps,
			Rollback:    s.Rollback,
		})
		for _, p := range incoming {
			m.addEdge(p, id, "")
		}
		return []string{id}, []string{id}, nil
	}
}

// addNode 追加节点（重复 id 记问题——路径派生理论上不撞，撞了就是转换器有 bug）。
func (m *graphMigrator) addNode(n GraphNode) {
	if m.seen[n.ID] {
		m.probs = append(m.probs, "转换产生重复节点 id: "+n.ID)
		return
	}
	m.seen[n.ID] = true
	m.g.Nodes = append(m.g.Nodes, n)
}

// addEdge 追加边（去重：同一对节点同一端口只留一条）。
func (m *graphMigrator) addEdge(from, to, port string) {
	if from == "" || to == "" {
		return
	}
	for _, e := range m.g.Edges {
		if e.From == from && e.To == to && e.Port == port {
			return
		}
	}
	m.g.Edges = append(m.g.Edges, GraphEdge{From: from, To: to, Port: port})
}
