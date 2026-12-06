package flow

// 图模型执行器（spec 2026-10-22-workflow-orchestration-v3-design §5.4–§5.6）。
//
// 与 v2 树执行器的根本差别：v2 是**递归下降**（execChainSteps 先序走树，condition 的
// then/else 是子节点）；v3 是**波次调度**（拓扑分层，层内并发，层间串行），
// 分支表达在**边**上而不是节点嵌套里。
//
// 三条语义决策（与 Dify 有意不同，理由在注释里）：
//
//  1. **AND 汇聚**：一个节点只有在它**全部入边**都被激活时才运行；任一入边未激活
//     ⇒ 该节点跳过。Dify 是「任一入边激活即跑」——那会让「条件选了另一条分支」
//     的下游节点照样运行，与作者的意图相反（条件分流形同虚设）。
//     代价：作者想表达「任一分支有结果就跑」必须显式加一个 condition 节点。
//  2. **单入口**：图有且只有一个无入边节点（v2 的 steps[0]）。多入口 = 图不连通，
//     校验期即拒（见 agents.ValidateGraph）。
//  3. **错误策略节点级**：v2 只有一种全局语义（失败降级占位继续），作者写不出
//     「这步失败就终止」或「失败走另一条路」；v3 四种策略见 agents.ErrPolicy*。

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/oagentkit/guardx/toolfail"
	toolgatepolicy "github.com/oagentkit/toolgate/policy"
	ekitretry "github.com/oekit/concurrency/retry"
	syncx "github.com/oekit/concurrency/syncx"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 图级事件类型。
//
// 为什么本地定义而不并入 harness eventbus 常量表：新增上游常量要等上游发版 +
// 抬依赖（跨仓两跳），而图级事件是本仓自产的编排语义——先本地定义，
// 上游补齐后再并入（AGENTS.md 纪律：能力能下沉优先，但不等它）。
const (
	// EventChainGraphStarted 图开始执行（对标 Dify GraphRunStartedEvent）。
	EventChainGraphStarted = "chain_graph_started"
	// EventChainGraphCompleted 图执行完成（对标 Dify GraphRunCompletedEvent）。
	EventChainGraphCompleted = "chain_graph_completed"
	// EventChainNodeVarUnresolved 节点模板引用了未解析的变量（不静默——空串与「值就是空」
	// 在界面上长得一样，这是最难查的一类缺陷）。
	EventChainNodeVarUnresolved = "chain_node_var_unresolved"
	// EventChainNodeRetried 节点级重试发生（瞬态错误；只报 warn——重试成功是常态）。
	EventChainNodeRetried = "chain_node_retried"
)

// 图执行预算缺省值（conf chain.max_graph_nodes / chain.max_graph_depth 可覆盖；
// 0=走缺省）。
//
// ⭐ 缺省值与**校验期同源**（批次四百二十）：此前执行期缺省 64、校验期写死 20
// ⇒ 两个上限互不知情（合法图 ≤20 ⇒ 64 这档永远够不着；而配小了就出现
// 「保存全绿、运行腰斩」）。现在两侧共用 agents 包的缺省常量 ⇒ 配置不配时
// 两侧口径也一致。
const (
	graphMaxNodesDefault = agents.GraphNodeMax
	graphMaxDepthDefault = agents.GraphDepthMax
)

// graphEdgeRef 编译后的出边。
type graphEdgeRef struct {
	to          string
	port        string
	when        *agents.ChainWhen
	defaultOnly bool
}

// graphPlan 编译后的执行图（不可变；执行期只读）。
type graphPlan struct {
	nodes   map[string]*agents.GraphNode
	out     map[string][]graphEdgeRef
	inCount map[string]int
	roots   []string
}

// compileGraph 图模型 → 执行图（邻接表 + 入度）。
//
// 环在编译期即拒（Kahn 分层放不下的节点即环上的节点）——运行期再发现环就晚了：
// 波次调度会死等一个永远不就绪的节点。
func compileGraph(g *agents.GraphDef) (*graphPlan, error) {
	if g == nil {
		return nil, fmt.Errorf("图模型为空")
	}
	p := &graphPlan{
		nodes:   make(map[string]*agents.GraphNode, len(g.Nodes)),
		out:     make(map[string][]graphEdgeRef, len(g.Nodes)),
		inCount: make(map[string]int, len(g.Nodes)),
	}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if _, dup := p.nodes[n.ID]; dup {
			return nil, fmt.Errorf("节点 id %q 重复", n.ID)
		}
		p.nodes[n.ID] = n
		// 入度先补零：根节点（无入边）也必须在表里，否则分层时找不到它，
		// 「放不下的节点即环上节点」会把整张图误判成环。
		p.inCount[n.ID] = 0
	}
	for _, e := range g.Edges {
		if _, ok := p.nodes[e.From]; !ok {
			return nil, fmt.Errorf("边源节点 %q 不存在", e.From)
		}
		if _, ok := p.nodes[e.To]; !ok {
			return nil, fmt.Errorf("边目标节点 %q 不存在", e.To)
		}
		port := e.Port
		if port == "" {
			port = agents.GraphPortOut
		}
		p.out[e.From] = append(p.out[e.From], graphEdgeRef{to: e.To, port: port, when: e.When, defaultOnly: e.Default})
		p.inCount[e.To]++
	}
	for id, d := range p.inCount {
		if d == 0 {
			p.roots = append(p.roots, id)
		}
	}
	sort.Strings(p.roots)
	// 环检测：分层放不下的节点即环上节点。
	//
	// 用 done 集合标记已分层节点，**不从 indeg 里删**——删了之后 `indeg[ed.to]--`
	// 会把已处理的节点重新建出来（值 -1），既分层不完又误报成环。
	indeg := make(map[string]int, len(p.inCount))
	maps.Copy(indeg, p.inCount)
	done := make(map[string]bool, len(p.nodes))
	placed := 0
	for {
		var layer []string
		for id, d := range indeg {
			if d == 0 && !done[id] {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			break
		}
		sort.Strings(layer)
		placed += len(layer)
		for _, id := range layer {
			done[id] = true
			for _, ed := range p.out[id] {
				indeg[ed.to]--
			}
		}
	}
	if placed != len(p.nodes) {
		return nil, fmt.Errorf("图存在环（节点 %d/%d 无法分层）", len(p.nodes)-placed, len(p.nodes))
	}
	return p, nil
}

// graphNodeOutcome 单个节点的执行结果。
type graphNodeOutcome struct {
	nodeID string
	status string // succeeded|degraded|failed|skipped
	err    error
	// fatal 该错误是否**编排级**（编排被取消/停机）——只有这类错误才上抛终止
	// 整次图执行。节点级失败（降级/策略处置）不是 fatal：它们由错误策略处置，
	// 上抛会让「一个节点失败」变成「整条链失败」，与 v2 语义相反。
	fatal bool
	// blocked 依赖门拦截（M4-D）：节点未启动；产物声明不得登记。
	blocked bool
	// abort 节点要求终止整图的原因（空=不终止）。图模型里每个节点有独立运行态，
	// 节点态上的 Aborted 必须回传主状态，否则终止信号会丢（审批驳回就止不住链）。
	abort string
	// ports 本节点激活的出边端口（普通节点=out；condition=命中的 case id；
	// fail-branch 策略= fail）。
	ports []string
	// reports 本节点产出的报告（并入链 artifacts）。
	reports []protocol.Report
	// resumeRef/resumeRep 只读节点成功后的续跑凭据（由主协程串行落库——并行期
	// 写同一行会竞态）。
	resumeRef string
	resumeRep *protocol.Report
	// caseID condition 节点命中的 case id。
	caseID string
	// unresolved 未解析的模板引用（留痕用）。
	unresolved []string
	// eventStart/eventEnd 节点执行窗口的会话事件 ID 区间（执行前/后 MAX(id) 快照；
	// 并行同波节点区间重叠是拓扑事实）。捕获失败为 0，前端回落近似窗口。
	eventStart uint64
	eventEnd   uint64
}

// graphNodeRunner 节点执行器（可注入）。
//
// 为什么抽成参数而不是写死 e.runGraphNode：调度语义（波次、AND 汇聚、跳过级联、
// 错误策略、预算闸）是**纯逻辑**，而节点执行要碰 DB 与 LLM。两者不拆开就只能
// 靠 e2e 覆盖调度语义——而调度语义恰恰是最容易写错、又最难从端到端现象里
// 定位的部分（分支走错一条线，表面上只是「结论不对」）。
type graphNodeRunner func(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, wave int, hasFailEdge bool) graphNodeOutcome

// execGraph 图模型执行（波次调度）。
//
// 返回 error 只在「编排被取消/停机」时非空（与 v2 execChainSteps 同语义：这类错误
// 上抛给 RunPackChain 按既有错误路径收口，续跑锚点必须保留）。
func (e *Engine) execGraph(ctx context.Context, sess *model.Session, topID *uint64,
	ch *agents.ChainDef, st *contract.ChainRunState) error {
	return e.execGraphWith(ctx, sess, topID, ch, st, e.runGraphNode)
}

// GraphPausePoll 暂停轮询间隔（#28）：暂停状态由 DB 承载，轮询间隔即「继续」的
// 响应上界（也是跨副本唯一的唤醒通道——执行副本可能不是 API 所在副本）。
var GraphPausePoll = time.Second

// waitWhilePaused 波次边界让行（#28 对标 LoopForge LOOP pause/resume）：status=paused
// 时阻塞（当前波已跑完，不再调度下一波）；状态回 running 即继续同一轮；ctx 取消
// （用户取消/停机）返回取消错误走既有收尾。DB 读失败按「未暂停」继续——暂停是
// 增强面，不能因观测抖动把编排卡死。
//
// 事件留痕在 API 侧（状态落库即发 session_paused/resumed）；本函数只负责让行与
// 读状态的跨副本一致性——执行副本可能不是接请求的副本，DB 轮询是唯一唤醒通道。
func (e *Engine) waitWhilePaused(ctx context.Context, sess *model.Session) error {
	for {
		// 探针用「脱离取消、保留值」的 ctx（context.WithoutCancel）：编排 ctx 被取消
		// 时若直接用它查库，GORM 当场返回 context canceled ⇒ 误判「未暂停」⇒ 取消中
		// 的图反而继续跑节点（#28 回归用例在并发负载下抓到的假完成）。值仍保留 ⇒
		// 租户作用域不丢。2s 上限防 DB 抖动把波次边界卡死。
		probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		status, err := e.c.SessionStatus(probeCtx, sess.SessionID)
		cancel()
		if err != nil {
			return nil
		}
		if status != model.SessionPaused {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(GraphPausePoll):
		}
	}
}

// resumeIfPaused 收尾保活（#28）：图已跑完但会话仍是 paused（暂停落在最后一波之后，
// 没有下一次边界检查）⇒ 交回 running 让收尾按常规写终态/续跑排队输入。否则会话永久
// 卡 paused：终态写只认 running/waiting_approval，恢复循环也不扫「活着的暂停」。
func (e *Engine) resumeIfPaused(ctx context.Context, sess *model.Session) {
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	status, err := e.c.SessionStatus(probeCtx, sess.SessionID)
	if err != nil || status != model.SessionPaused {
		return
	}
	if e.c.ResumePaused(probeCtx, sess.SessionID) {
		e.c.Publisher().PubEvent(sess.SessionID, sess.CaseID, nil, events.SessionResumed())
	}
}

// execGraphWith 图模型执行（可注入节点执行器——测试用假实现覆盖调度语义）。
func (e *Engine) execGraphWith(ctx context.Context, sess *model.Session, topID *uint64,
	ch *agents.ChainDef, st *contract.ChainRunState, runner graphNodeRunner) error {
	plan, err := compileGraph(ch.Graph)
	if err != nil {
		return err
	}
	vars := newGraphVars()
	vars.SetSys("input", st.Input)
	vars.SetSys("host", sess.Host)
	vars.SetSys("session_id", sess.SessionID)
	vars.SetSys("chain", ch.Slug)
	// sys.now：图运行的时刻（RFC3339）。此前设计稿 §5.3 与控制台变量选择器都声明了
	// 它、后端**从不写** ⇒ 用户插 `{{sys.now}}` 恒为空（批次四百二十一补上）。
	// 取「运行开始时刻」而非每次渲染时刻——同一张图多次引用要一致（否则同一次运行里
	// 两个引用点拿到不同时刻，产出不可复现）。
	vars.SetSys("now", time.Now().Format(time.RFC3339))

	maxNodes, maxDepth := e.graphBudget()
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, topID, EventChainGraphStarted, "info",
		map[string]any{"chain": ch.Slug, "node_count": len(plan.nodes), "edge_count": len(ch.Graph.Edges)})

	pending := make(map[string]bool, len(plan.nodes))
	alive := len(plan.nodes) // 存活计数：pending 是 map，处理完只置 value=false，
	// key 仍在 ⇒ len(pending) 永不减少，不能拿它当循环条件（会空转报「停滞」）。
	for id := range plan.nodes {
		pending[id] = true
	}
	resolved := make(map[string]int, len(plan.nodes))  // 已解析入边数
	activated := make(map[string]int, len(plan.nodes)) // 已激活入边数
	executed := 0
	skipped := 0
	wave := 0
	var graphErr error

	for alive > 0 {
		if err := e.waitWhilePaused(ctx, sess); err != nil {
			return err
		}
		if st.Aborted != "" {
			break
		}
		wave++
		if wave > maxDepth {
			st.Aborted = fmt.Sprintf("图执行超出层数预算（%d 层）", maxDepth)
			break
		}
		// 就绪节点：全部入边都已解析（激活或未激活都算「已解析」）。
		var ready []string
		for id, alive := range pending {
			if !alive {
				continue // 已在本波或前波处理过
			}
			if resolved[id] >= plan.inCount[id] {
				ready = append(ready, id)
			}
		}
		if len(ready) == 0 {
			// 理论上不可达（编译期已判环）：兜底终止，不死等。
			st.Aborted = "图调度停滞（存在未就绪节点且无可推进者）"
			break
		}
		sort.Strings(ready)
		// 汇聚规则（spec §5.6 决策 1 + #27 增量）：
		//   - 缺省 all：全部入边都被激活才运行（AND 汇聚）；任一入边未激活 ⇒ 跳过。
		//   - any：任一入边被激活即运行（条件分支汇合；未选中分支不激活、不阻塞）。
		// 跳过的节点仍要解析自己的出边（未激活）——否则下游会
		// 永远等不到「已解析」，调度死等。
		var runnable []string
		var skipNow []string
		for _, id := range ready {
			if plan.nodes[id].Join == agents.GraphJoinAny {
				if activated[id] > 0 {
					runnable = append(runnable, id)
				} else {
					skipNow = append(skipNow, id)
				}
				continue
			}
			if activated[id] >= plan.inCount[id] {
				runnable = append(runnable, id)
			} else {
				skipNow = append(skipNow, id)
			}
		}
		// 节点预算闸：超出即截断本波并在波后终止。
		// 先判「已用尽」——否则截断下标为负会 panic（切片越界）。
		truncated := false
		if executed >= maxNodes {
			st.Aborted = fmt.Sprintf("图执行超出节点预算（%d 节点）", maxNodes)
			break
		}
		if executed+len(runnable) > maxNodes {
			runnable = runnable[:maxNodes-executed]
			truncated = true
		}
		// 本波起点状态快照（层内节点看到的上游产出；legacy 占位与 artifacts 视野）。
		arts := append([]protocol.Report(nil), st.Chain...)
		lastBefore := st.Last
		seqBase := st.Seq

		// 层内并发（同一波内节点彼此无依赖）。
		results := syncx.FanIn(len(runnable), func(i int) graphNodeOutcome {
			nodeID := runnable[i]
			node := plan.nodes[nodeID]
			// 本节点是否真有 fail 出边（批次四百二十）：错误策略裁决要用它判断
			// 「on_error=fail-branch 但没连 fail 边 ⇒ 退化为 terminate」。
			// 在调度层算（plan 在这里可见），随 runner 回调传下去。
			hasFailEdge := false
			for _, ed := range plan.out[nodeID] {
				if ed.port == agents.GraphPortFail {
					hasFailEdge = true
					break
				}
			}
			nst := &contract.ChainRunState{
				ChainSlug:  st.ChainSlug,
				Input:      st.Input,
				Seq:        seqBase + i, // 本节点的序号槽（NextSeq() 返回 seqBase+i+1）
				Last:       lastBefore,
				Resume:     st.Resume,
				ResumeRow:  st.ResumeRow,
				Graph:      true,
				PathPrefix: st.PathPrefix, // 子链命名空间（M4-C）：子图节点继承前缀
				ChainStack: st.ChainStack, // 环/深度守卫栈
			}
			startID := e.sessionEventID(sess.SessionID)
			out := e.graphRunWithRetry(ctx, sess, topID, nst, node, arts, vars, runner, wave, hasFailEdge)
			out.eventStart, out.eventEnd = startID, e.sessionEventID(sess.SessionID)
			return out
		})

		// 合并（按节点 id 序，确定性）：报告入链、续跑凭据串行落库、出边解析。
		for i, res := range results {
			nodeID := runnable[i]
			pending[nodeID] = false
			alive--
			for _, rep := range res.reports {
				st.Append(&rep)
			}
			if res.resumeRep != nil {
				key := st.PathPrefix + nodeID
				e.recordChainResume(sess, st, key, res.resumeRef, res.resumeRep)
				e.recordChainNodeResult(sess, ch.Slug, key, res.status, res.resumeRef, res.resumeRep, res.eventStart, res.eventEnd)
			}
			if len(res.unresolved) > 0 {
				e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, EventChainNodeVarUnresolved, "warn",
					map[string]any{"chain": ch.Slug, "node_id": nodeID, "vars": res.unresolved})
			}
			// 出边解析：端口激活 + 边级条件/兜底（#27）。同端口下：
			//   条件边命中 ⇒ 激活命中者；default 边仅在所有条件边未命中时激活；
			//   无条件非 default 边恒激活（存量并行发散语义不变）。
			outEdges := plan.out[nodeID]
			condHit := make([]bool, len(outEdges))
			portAny := map[string]bool{}
			hasEdgeCond := false
			for i, ed := range outEdges {
				if ed.when == nil {
					continue
				}
				hasEdgeCond = true
				hit, unresolvedField := e.evalGraphEdgeWhen(st, vars, *ed.when)
				condHit[i] = hit
				if hit {
					portAny[ed.port] = true
				}
				if unresolvedField != "" {
					e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, EventChainNodeVarUnresolved, "warn",
						map[string]any{"chain": ch.Slug, "node_id": nodeID, "vars": []string{unresolvedField}})
				}
			}
			var selected, skippedEdges []string
			for i, ed := range outEdges {
				resolved[ed.to]++
				on := graphPortActivated(res.ports, ed.port)
				if on && ed.when != nil {
					on = condHit[i]
				}
				if on && ed.defaultOnly {
					on = !portAny[ed.port]
				}
				if on {
					activated[ed.to]++
					selected = append(selected, ed.to)
				} else {
					skippedEdges = append(skippedEdges, ed.to)
				}
			}
			// route 决策遥测（#27 对标 route.decided）：只在实际有边级条件时发，
			// 存量图零事件噪声。未选中的边在运行详情/拓扑据此显示「未选中/已跳过」。
			if hasEdgeCond {
				e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, "chain_route_decided", "info",
					map[string]any{"chain": ch.Slug, "node_id": nodeID,
						"ports": res.ports, "selected": selected, "not_selected": skippedEdges})
			}
			switch res.status {
			case "skipped":
				skipped++
			default:
				executed++
			}
			if res.err != nil && res.fatal && graphErr == nil {
				graphErr = res.err
			}
			// 节点态的终止要求回传主状态（审批驳回/terminate 策略都靠它止链）。
			if res.abort != "" && st.Aborted == "" {
				st.Aborted = res.abort
			}
		}
		// 本波被 AND 汇聚判掉的节点：skip 留痕（审计可数「没走哪条路」），
		// 并把自己的出边解析为「未激活」——否则下游永远等不到已解析，调度死等。
		for _, id := range skipNow {
			node := plan.nodes[id]
			nst := &contract.ChainRunState{
				ChainSlug: st.ChainSlug, Input: st.Input, Seq: st.Seq, Last: st.Last, Graph: true,
			}
			e.skipGraphNode(ctx, sess, topID, nst, node, vars)
			st.Seq = nst.Seq
			pending[id] = false
			alive--
			skipped++
			for _, ed := range plan.out[id] {
				resolved[ed.to]++
			}
		}
		// 序号推进：本波节点各占一个序号槽（condition 节点不建行 ⇒ 槽位空出，
		// 序号有洞但单调——seq 只作排序用，不要求连续）。
		if seqBase+len(runnable) > st.Seq {
			st.Seq = seqBase + len(runnable)
		}
		if truncated {
			st.Aborted = fmt.Sprintf("图执行超出节点预算（%d 节点）", maxNodes)
			break
		}
	}
	// 余下节点（终止/预算耗尽）：逐个 skip 留痕（审计可数「没走哪条路」）。
	if alive > 0 {
		var rest []string
		for id, on := range pending {
			if on {
				rest = append(rest, id)
			}
		}
		sort.Strings(rest)
		for _, id := range rest {
			node := plan.nodes[id]
			nst := &contract.ChainRunState{ChainSlug: st.ChainSlug, Input: st.Input, Seq: st.Seq, Last: st.Last, Graph: true}
			e.skipGraphNode(ctx, sess, topID, nst, node, vars)
			st.Seq = nst.Seq
			skipped++
		}
	}
	// 收尾保活（#28）：暂停落在最后一波之后时没有下一次边界检查，仍为 paused 的
	e.resumeIfPaused(ctx, sess)
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, topID, EventChainGraphCompleted, "info",
		map[string]any{"chain": ch.Slug, "executed": executed, "skipped": skipped,
			"waves": wave, "aborted": st.Aborted})
	return graphErr
}

// graphPortActivated 端口是否被激活。
//
// 普通节点成功 ⇒ 激活 "out"；condition ⇒ 激活命中的 case id；fail-branch ⇒ 激活 "fail"。
// "out" 是所有普通出边的缺省端口，故节点激活 out 即激活其全部 out 边。
func graphPortActivated(ports []string, port string) bool {
	return slices.Contains(ports, port)
}

// graphBudget 图执行预算（conf 覆盖，0=缺省）。
func (e *Engine) graphBudget() (maxNodes, maxDepth int) {
	maxNodes, maxDepth = graphMaxNodesDefault, graphMaxDepthDefault
	if d := e.c.Deps(); d != nil {
		if d.ChainMaxGraphNodes > 0 {
			maxNodes = d.ChainMaxGraphNodes
		}
		if d.ChainMaxGraphDepth > 0 {
			maxDepth = d.ChainMaxGraphDepth
		}
	}
	return maxNodes, maxDepth
}

// graphRunWithRetry 节点级重试循环。
//
// **重试是调度职责，不在节点执行器里**——放在执行器里，注入假执行器的测试就
// 绕过了它（判据够不着被测逻辑＝假绿）。故重试循环独立成函数：生产路径与
// 测试路径共用同一条法律。
//
// 只在瞬态错误上重试（瞬态判定走 error 链，见 graphTransientErr）；次数与退避
// 由节点声明（retry.max_attempts / retry.backoff_ms）。缺省 1 次=不重试。
//
// ⭐ **退避骨架收编到 oekit/concurrency/retry**（批次四百三十九）：退避序列/指数/
// MaxDelay 封顶/比例抖动/可重试门/ctx 取消，全部只有一份实现。此前本函数**手搓了
// 一份退避**（graphBackoff）⇒ 与 llm 层（internal/llm）、语义面装配、milvus 重索引
// 的 oekit/concurrency/retry 是**同一机制的两份实现** ⇒ 退避口径迟早漂移
// （典型漂移：llm 层有抖动与 MaxDelay 语义，图层没有）。
func (e *Engine) graphRunWithRetry(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars,
	runner graphNodeRunner, wave int, hasFailEdge bool) graphNodeOutcome {
	attempts, backoffMS := 1, 0
	if node.Retry != nil {
		// ⭐ 只有**只读**节点才允许节点级重试（闸门见 graphNodeRetryable）：
		// 重试 = 重跑节点，治理面（approval/execute）重跑=重复提审 ⇒ 违反 spec §6.4
		// 「不改审批治理语义」。
		if node.Retry.MaxAttempts > 1 && graphNodeRetryable(node) {
			attempts = node.Retry.MaxAttempts
		}
		backoffMS = node.Retry.BackoffMS
	}

	// 收编后的状态捕获：上游 DoValue **失败时返回零值**（契约：失败那次的中间结果
	// 不可用）⇒ 本函数需要的「最后一次 outcome」必须自己在闭包里留住。
	var (
		last        graphNodeOutcome
		merged      []string
		lastAttempt int
	)
	cfg := graphRetryConfig(attempts, backoffMS)
	cfg.Retryable = func(err error) bool {
		// ⭐ fatal（编排级错误：取消/停机）不重试。
		if last.fatal {
			return false
		}
		if !graphTransientErr(err) {
			return false // 永久失败重试无意义（重试代价是白等一轮退避）
		}
		// ⭐ 上游只在「**会重试**」时问 Retryable ⇒ 事件与指标在这里发就等于
		// 「确实要重试了」（旧实现是等完退避才发 ⇒ 8s 退避时事件晚 8s 才到）。
		metrics.ObserveChainNode(node.GraphNodeType(), "retried")
		e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, EventChainNodeRetried, "warn",
			map[string]any{"chain": nst.ChainSlug, "node_id": node.ID, "attempt": lastAttempt,
				"max_attempts": attempts, "backoff_ms": backoffMS,
				// error 暴露失败原因（节点检查器 #6 直接展示）；publisher 统一脱敏。
				"error":        err.Error(),
				"max_delay_ms": graphRetryMaxDelay.Milliseconds()})
		return true
	}
	_, _ = ekitretry.DoValue(ctx, cfg, func(attempt int) (graphNodeOutcome, error) {
		out := runner(ctx, sess, topID, nst, node, arts, vars, wave, hasFailEdge)
		// ⭐ 重试**不吞**上一轮的未解析变量留痕（批次四百二十二）：首轮失败时发现
		// 「模板引用了不存在的变量」是最值钱的线索；若被后一轮覆盖 ⇒ 重试成功后
		// 这条线索永久丢失（用户看到「跑通了」却不知道模板本来写错过）。
		if len(merged) > 0 {
			out.unresolved = append(append([]string{}, merged...), out.unresolved...)
		}
		merged = out.unresolved
		last, lastAttempt = out, attempt
		if out.status != "failed" {
			return out, nil
		}
		if out.err == nil {
			// failed 必须带错误：否则上游看不到失败、不会重试（且错误链断了）。
			out.err = fmt.Errorf("节点 %s 失败（无错误详情）", node.ID)
			last.err = out.err
		}
		return out, out.err
	})
	return last
}

// graphRetryMaxDelay 节点级重试的**单次退避上限**（上游 retry 的 MaxDelay 语义）。
//
// ⭐ 为什么需要它（批次四百三十九）：`retry.max_attempts` 有上界（≤5），但
// `retry.backoff_ms` **原先只校验了非负** ⇒ 用户写 `backoff_ms: 60000` 时退避序列
// 是 1/2/4/8 分钟（单节点合计 15 分钟静默等待），而**链级没有任何总超时兜底**
// ⇒ 一条链能静默挂住一刻钟，用户只看到「没反应」（没有报错、没有进度）。
//
// ⭐ 为什么是**运行时封顶**而不是**保存期拒收**：拒收会让**存量模板**（可能已写了
// 大的 backoff_ms）**加载即失败** ⇒ 存量链直接跑不起来 ⇒ 一次配置收紧变成生产事故。
// 运行时封顶是**优雅降级**（等得短一点，但跑得起来）⇒ 零存量风险。
// ⇒ 封顶 30s：单节点重试总等待 ≤ 4×30s×1.25（抖动在封顶之后叠加）≈ 2.5 分钟，
// 有界且在运维可接受范围。
//
// ⭐ 声明为 **var**（不是 const）：判据要能在毫秒级验证「封顶真的生效」（const 只能
// 改源码才能改值 ⇒ 判据要么等 30s、要么只能验文案）。测试用 defer 还原。
var graphRetryMaxDelay = 30 * time.Second

// graphRetryJitterRatio 退避的**比例抖动**（单侧向上 [d, d*(1+ratio))）——与
// internal/llm 的 retryJitterRatio **同值同语义**（0.25）。
//
// ⭐ 上一轮台账写「加 jitter 会让『等多久』不可判定 ⇒ 不加」——**那条理由已过期**：
// 不可判定的前提是「自己实现抖动」；上游的比例抖动是**有界**的（≤1.25 倍）⇒ 判据
// 断言**区间**即可判定。且 llm 层早已启用 ⇒ 图层不同步才是漂移。
var graphRetryJitterRatio = 0.25

// graphRetryConfig 节点级重试的退避装配（纯函数——**判据面从这里派生**，批次四百八十）。
//
// ⭐ 为什么要有这个把手：批次四百三十九收编退避骨架时判「上游把退避算成不可导出
// 的内部函数 ⇒ 仓内无纯函数把手 ⇒ 判据只能测墙钟时间」——那个判断**漏了这把把手**：
// 指数/抖动/封顶/基数的**装配**（Config 字段）就在仓内，是仓内责任面；只有算术在
// 上游。纯函数化之后：
//   - 装配语义（Exponential/JitterRatio/MaxDelay/Delay）由确定性判据钉（零抖动、
//     零负载假红——全量并发下墙钟上界 120ms 余量不够是实弹）；
//   - 墙钟判据只保留「下界严格（负载免疫）+ 上界放到变异最小值之下」的积分界。
func graphRetryConfig(attempts int, backoffMS int) ekitretry.Config {
	return ekitretry.Config{
		Attempts: attempts,
		Delay:    time.Duration(backoffMS) * time.Millisecond,
		// 指数退避（spec §5.4）：Delay*2^(n-1)——与 llm 层同口径。
		Exponential: true,
		// ⭐ 单次退避封顶（见 graphRetryMaxDelay 的理由）。
		MaxDelay: graphRetryMaxDelay,
		// 比例抖动（单侧向上 [d, d*(1+ratio))）——与 llm 层同口径（0.25）：
		// 图里多节点同刻撞同一个限流时，抖动把它们错开（惊群缓解）。
		JitterRatio: graphRetryJitterRatio,
	}
}

// runGraphNode 单节点执行（生产实现；波次内并发调用；本函数不碰共享可变状态——
// 节点自己的产出写进局部状态与变量池，共享状态的合并由主协程做）。
func (e *Engine) runGraphNode(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, _ int, hasFailEdge bool) graphNodeOutcome {
	return e.runGraphNodeOnce(ctx, sess, topID, nst, node, arts, vars, hasFailEdge)
}

// graphNodeRetryable 该节点类型**允许**被节点级重试（纯函数，便于判据直接钉）。
//
// ⭐ 为什么要有这道闸门（批次四百三十七）：节点级重试 = **重跑节点**，只有**只读**
// 节点重跑才安全：
//   - agent / tool：只读（spec §7「图节点永不直接产生写操作」）⇒ 重跑无副作用。
//   - approval：等的是**人工决策**——重跑 = 再等一次人 / 重复提审。
//   - execute：预置处置**必过平台治理闭环**——重跑 = **重复提审**；而 spec §6.4 明写
//     「不改审批治理语义」⇒ 治理面不得被节点级重试改写。
//   - condition：确定性分支判定，不发外部调用。
//   - notify：有损通知会**真的发出去**——且它的失败本就不阻塞（不进重试路径）。
//
// ⇒ 治理面（approval/execute）**一律不重试**，哪怕节点声明了 retry、哪怕错误被判成
// 瞬态。闸门与瞬态判定是**两道独立的闸**：前者管「能不能重跑」，后者管「该不该重试」。
func graphNodeRetryable(node *agents.GraphNode) bool {
	switch node.GraphNodeType() {
	case agents.GraphNodeAgent, agents.GraphNodeTool:
		return true
	}
	return false
}

// graphTransientErr 节点级重试的瞬态判定。
//
// ⭐ 走**上游单源** `toolgatepolicy.Disposition`（toolfail 链 → MCP 协议层），
// 零文本匹配：
//   - toolfail 链：*Failure → 错误自报 Retryable() → 哨兵 → unknown；
//   - MCP 协议层（链上判不出时兜底）：`mcp.ClassifyError` 按 **errors.Is 哨兵 +
//     errors.As 错误链类型**（net.Error / syscall / context）判「连不上」等协议层事实。
//
// ⭐ 为什么必须接上协议层（批次四百三十七）：同仓兄弟路径
// `scheduler/experts.dispatchErrorClass` 用的就是同一个上游单源（链 + 协议层 +
// 文本兜底），而本函数此前**只到链** ⇒ 图里的 **tool 节点**在 MCP 传输层瞬态失败
// （连不上/超时/服务不可用）时落 ClassUnknown ⇒ **不重试** ⇒ 用户在节点上声明的
// `retry: {max_attempts: 3}` 白声明 ⇒ spec §5.5「瞬态判定走 error 链」的**另一半**
// （「瞬态要能重试」）名存实亡（LLM 限流那侧因 internal/llm 自报可重试而幸免）。
//
// ⭐ 换成上游单源**不新增误判面**（三条性质）：
//  1. **只增不减**：链上判出非 unknown 时 Disposition 直接以链为准 ⇒ 链的既有判定
//     一条都不变；新增的只是「链上判不出、协议层判得出」那部分。
//  2. **自报不可重试 ⇒ 不翻案**：Disposition 第 2 步专门拦这一条（生产者已否决的
//     失败不得回落到协议层映射）——否则「自报永久」会被协议层翻成可重试。
//  3. **零新增文本匹配**：协议层判据是哨兵与错误链类型，不是文案 ⇒ 符合 spec
//     §5.5「禁文本匹配」。
//
// 判不出的（ClassUnknown）一律**不重试**——保守侧：误判成瞬态的代价是白等一轮
// 退避（此前实测 ≈62s 串行卡死会话）。
func graphTransientErr(err error) bool {
	if err == nil {
		return false
	}
	return toolfail.PolicyOf(toolgatepolicy.Disposition(err)).Retryable
}

// runGraphNodeOnce 单次节点执行。
func (e *Engine) runGraphNodeOnce(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, arts []protocol.Report, vars *graphVars, hasFailEdge bool) graphNodeOutcome {
	out := graphNodeOutcome{nodeID: node.ID, status: "succeeded"}
	// 节点级超时（只对 agent/tool 生效）：
	//   - approval 节点等的是**人工决策**，不是计算——套超时会把「等审批」变成
	//     「审批超时」，语义不同（前者是人在等，后者是闸门 deny-by-default）；
	//   - notify/execute 是本机快操作，超时无意义。
	if node.TimeoutSec > 0 {
		switch node.GraphNodeType() {
		case agents.GraphNodeAgent, agents.GraphNodeTool:
			cctx, cancel := context.WithTimeout(ctx, time.Duration(node.TimeoutSec)*time.Second)
			defer cancel()
			ctx = cctx
		}
	}

	// 模板渲染（节点执行前一次性渲染：渲染后交给 v2 节点执行器，它内部的
	// chainRender 对已渲染文本是空操作——六类节点执行器一行不改即复用）。
	step := node.GraphNodeToStep()
	out.unresolved = vars.renderStep(&step)

	// 依赖门（M4-D）：needs 未满足 ⇒ 节点不启动；失败处置走与普通节点失败同一份
	// 策略裁决（condition/approval/execute 缺省 terminate，agent/tool 缺省降级）。
	// fail-closed（M4-D 打磨）：「未知 ≠ 满足」——声明表读取失败同样不启动。
	missing, gateErr := e.missingNodeNeeds(ctx, sess, node)
	if gateErr != nil {
		out.status = "failed"
		out.blocked = true
		out.err = fmt.Errorf("依赖门读取失败（未知≠满足）: %w", gateErr)
		out.reports = append(out.reports, nst.Chain...)
		e.pubChainNode(sess, nst, node.ID, node.GraphNodeType(), "blocked", map[string]any{"error": gateErr.Error()})
		return e.applyNodeErrPolicy(node, out, hasFailEdge, nst, vars, sess)
	}
	if len(missing) > 0 {
		out.status = "failed"
		out.blocked = true
		out.err = fmt.Errorf("依赖产物缺失: %s", strings.Join(missing, "、"))
		out.reports = append(out.reports, nst.Chain...)
		e.pubChainNode(sess, nst, node.ID, node.GraphNodeType(), "blocked", map[string]any{"missing": missing})
		return e.applyNodeErrPolicy(node, out, hasFailEdge, nst, vars, sess)
	}

	switch node.GraphNodeType() {
	case agents.GraphNodeAgent:
		// 断点续跑复用：path+ref 双重比对（图模型 path=node_id，锚点稳定不随插删漂）。
		if e.ResumeReplay(sess, nst, nst.PathPrefix+node.ID, node.Agent, "agent") {
			out.ports = []string{agents.GraphPortOut}
			out.reports = append(out.reports, nst.Chain...)
			if nst.Last != nil {
				vars.SetReport(node.ID, nst.Last)
			}
			return out
		}
		rep, execErr := e.runAgentNode(ctx, sess, topID, nst, step, node.ID, arts, "链步骤失败")
		out.reports = append(out.reports, nst.Chain...)
		if rep == nil {
			// 降级占位（runAgentNode 内部已落 degraded 报告与节点事件）。
			out.status = "failed"
			out.err = fmt.Errorf("agent 节点 %s 降级: %w", node.ID, execErr)
		} else {
			vars.SetReport(node.ID, rep)
			out.resumeRef, out.resumeRep = node.Agent, rep
		}
	case agents.GraphNodeTool:
		if e.ResumeReplay(sess, nst, nst.PathPrefix+node.ID, node.Tool, "tool") {
			out.ports = []string{agents.GraphPortOut}
			out.reports = append(out.reports, nst.Chain...)
			// ⭐ 续跑复用时**回填变量池**（批次四百二十一）：变量池每次运行都从空池
			// 新建（graph_exec.go 的 newGraphVars），完全依赖「重放节点回填」才
			// 有上游产出。此前 **agent 节点回填了、tool 节点没回填** ⇒ 下游写
			// `{{n_tool.output.snippet}}` 时：首跑有值、续跑变空串 ⇒
			// **同一张图两次运行给模型不同指令**（续跑不可复现）。
			// ⭐ 与 agent 分支同款：取重放出来的报告写回池里。
			if nst.Last != nil {
				vars.SetTool(node.ID, nst.Last.Conclusion, artifactIDFromReport(nst.Last))
			}
			return out
		}
		rep, artifactID, execErr := e.runToolNode(ctx, sess, topID, nst, step, node.ID)
		nst.Append(rep)
		out.reports = append(out.reports, nst.Chain...)
		if !adjudicate.IsPlaceholder(*rep) {
			vars.SetTool(node.ID, rep.Conclusion, artifactID)
			out.resumeRef, out.resumeRep = node.Tool, rep
		} else {
			out.status = "failed"
			out.err = fmt.Errorf("tool 节点 %s 降级: %w", node.ID, execErr)
		}
	case agents.GraphNodeCondition:
		caseID, unresolved := e.evalGraphCondition(sess, node, nst, vars)
		out.caseID = caseID
		out.unresolved = append(out.unresolved, unresolved...)
		out.ports = []string{caseID}
		vars.SetCase(node.ID, caseID)
		// 条件节点也要发 chain_node 事件：画布按 node_id 高亮节点状态——
		// v2 的 runConditionNode 有这一发，图模型分支初版漏了 ⇒ 画布高亮不到
		// 条件节点（e2e GR-3 实弹抓到：事件面缺 n3 的 node_id 留痕）。
		e.pubChainNode(sess, nst, node.ID, "condition", "succeeded", map[string]any{"branch": caseID})
	case agents.GraphNodeApproval:
		ok, err := e.runApprovalNode(ctx, sess, topID, nst, step, node.ID)
		if err != nil {
			// 闸门等待失败=编排被取消/停机 → 编排级错误（上抛，锚点保留待续跑）。
			out.status = "failed"
			out.err = err
			out.fatal = true
			return out
		}
		out.reports = append(out.reports, nst.Chain...)
		if !ok {
			// 驳回/超时：runApprovalNode 已置 nst.Aborted（链终止语义）——回传给主状态。
			out.status = "failed"
			out.err = fmt.Errorf("approval 节点 %s 未通过", node.ID)
			out.abort = nst.Aborted
			return out
		}
	case agents.GraphNodeNotify:
		e.runNotifyNode(ctx, sess, topID, nst, step, node.ID)
		out.reports = append(out.reports, nst.Chain...)
	case agents.GraphNodeChain:
		// 子链节点（M4-C）：复用键带 "chain:" 前缀（与 agent/tool 的 ref 空间隔离）。
		ref := "chain:" + strings.TrimSpace(node.Chain)
		if e.ResumeReplay(sess, nst, nst.PathPrefix+node.ID, ref, "chain") {
			out.ports = []string{agents.GraphPortOut}
			out.reports = append(out.reports, nst.Chain...)
			if nst.Last != nil {
				vars.SetReport(node.ID, nst.Last)
			}
			return out
		}
		rep, execErr := e.runChainNode(ctx, sess, topID, nst, node)
		out.reports = append(out.reports, nst.Chain...)
		if rep == nil {
			out.status = "failed"
			out.err = fmt.Errorf("chain 节点 %s 失败: %w", node.ID, execErr)
		} else {
			vars.SetReport(node.ID, rep)
			out.resumeRef, out.resumeRep = ref, rep
		}
	case agents.GraphNodeExecute:
		blocked, err := e.runExecuteNode(ctx, sess, topID, nst, step, node.ID)
		if err != nil {
			out.status = "failed"
			out.err = err
			return out
		}
		out.blocked = blocked
		out.reports = append(out.reports, nst.Chain...)
	default:
		out.status = "failed"
		out.err = fmt.Errorf("未知节点类型 %q", node.Type)
		return out
	}

	return e.applyNodeErrPolicy(node, out, hasFailEdge, nst, vars, sess)
}

// applyNodeErrPolicy 节点错误策略裁决 + 产物登记（M4-D）。生产路径与依赖门
// 早退共用这一份：依赖门不启动节点，但失败处置必须与普通节点失败逐字同源。
func (e *Engine) applyNodeErrPolicy(node *agents.GraphNode, out graphNodeOutcome, hasFailEdge bool,
	nst *contract.ChainRunState, vars *graphVars, sess *model.Session) graphNodeOutcome {
	// 错误策略裁决（节点级）。
	if out.status == "failed" {
		// ⭐ 死边防护（批次四百二十）：fail-branch 的「无 fail 边 ⇒ 退化为 terminate」
		// 在此**真正生效**——判据是「本节点是否真有 fail 出边」（调度层算好后
		// 随 runner 回调传入），而不是「策略裁决返回的端口列表是否为空」
		//（后者恒非空 ⇒ 该分支是死分支）。
		//
		// 为什么执行面还要这一层（校验期已拦）：校验期拦的是**保存/装载**；
		// 运行期这一层防的是**绕过校验的图**（DB 直改 / 遗留行 / 其他写路径）
		// ⇒ 两层同一条法律（都有牙齿），任一层失效另一层还兜着。
		action, ports, abortReason := graphErrPolicy(node, out.err, hasFailEdge)
		switch action {
		case graphErrTerminate:
			out.ports = nil
			nst.Aborted = graphAbortReason(nst.Aborted, abortReason)
			out.abort = nst.Aborted
			return out
		case graphErrDefault:
			vars.SetDefault(node.ID, node.DefaultValue)
			out.status = "degraded"
			out.ports = []string{agents.GraphPortOut}
		case graphErrFailBranch:
			out.ports = ports
			if len(ports) == 0 {
				// 无 fail 端口 ⇒ 退化为 terminate（不留悬空语义）。
				nst.Aborted = fmt.Sprintf("节点 %s 失败且无 fail 分支：%v", node.ID, out.err)
				return out
			}
		default: // continue-on-error
			out.status = "degraded"
			out.ports = []string{agents.GraphPortOut}
		}
	} else if len(out.ports) == 0 {
		out.ports = []string{agents.GraphPortOut}
	}
	// 产物声明（M4-D）：只有真正成功执行（非依赖门拦截/非降级占位）才登记，
	// 否则下游依赖门会被「没做也声明做了」骗过。
	if out.status == "succeeded" && !out.blocked && len(node.Produces) > 0 {
		e.recordNodeProduces(sess, node)
	}
	return out
}

// graphErrAction 节点失败后的处置动作。
type graphErrAction int

const (
	graphErrContinue   graphErrAction = iota // 降级继续（= v2 现状语义）
	graphErrTerminate                        // 终止整图
	graphErrDefault                          // 用默认值继续
	graphErrFailBranch                       // 走 fail 端口
)

// graphAbortReason 终止原因取舍（批次四百三十六）。
//
// ⭐ 已有更具体的原因就**保留它**：人工闸门驳回/超时、预置处置被驳回时，节点
// 执行器已写了「人工闸门驳回，链终止（余下节点未执行）」这种**带语义**的原因；
// 而错误策略派发给的策略文案是**泛化**的「节点 X 失败并按 on_error=terminate
// 终止」⇒ 用它覆盖等于**把人工归因说成普通失败**（终报说「节点失败」，真实
// 原因是「审批被驳回」⇒ 用户按错方向查）。
//
// ⇒ 已有原因 ⇒ 保留；没有 ⇒ 用策略文案兜底（终止不能没有原因）。
//
// ⭐ 抽成纯函数是为了**判据够得着**：写在派发处内联的话，判据只能自己复刻一份
// ⇒ 改生产代码它不会红（假绿）。
func graphAbortReason(existing, policyReason string) string {
	if existing != "" {
		return existing
	}
	return policyReason
}

// graphErrPolicy 节点级错误策略裁决：返回（动作, 激活端口, 终止原因）。
//
// 生产路径（runGraphNode）与测试夹具共用这一条法律——夹具自己复刻一份策略逻辑，
// 就会出现「改了生产策略、判据却全绿」的假绿（AGENTS.md：夹具不得依赖被测实现，
// 也不得重实现被测实现）。
//
// hasFailEdge：本节点是否**真有** fail 出边（批次四百二十）。
// ⭐ 这个参数是「死分支」修复的落点：此前 fail-branch 恒返回 [fail] ⇒ 执行面的
// 「无 fail 边 ⇒ 退化为 terminate」分支**永不成立** ⇒ 忘连 fail 边的图会
// **静默截断**（没有 error、没有 abort、终报显示跑完了）。
// 现在按**实际有没有 fail 出边**裁决：没有 ⇒ 真的退化为 terminate。
func graphErrPolicy(node *agents.GraphNode, err error, hasFailEdge bool) (graphErrAction, []string, string) {
	switch node.EffectiveOnError() {
	case agents.ErrPolicyTerminate:
		return graphErrTerminate, nil, fmt.Sprintf("节点 %s 失败并按 on_error=terminate 终止：%v", node.ID, err)
	case agents.ErrPolicyDefaultValue:
		return graphErrDefault, nil, ""
	case agents.ErrPolicyFailBranch:
		if !hasFailEdge {
			// 无 fail 出边 ⇒ 退化为 terminate（DSL 承诺的语义；不留悬空语义）。
			return graphErrTerminate, nil, fmt.Sprintf("节点 %s 失败且无 fail 分支（on_error=fail-branch 但未连 fail 出边）：%v", node.ID, err)
		}
		return graphErrFailBranch, []string{agents.GraphPortFail}, ""
	default:
		return graphErrContinue, nil, ""
	}
}

// evalGraphCondition condition 节点判定：返回命中的 case id。
//
// 判定域两路：
//   - 含 "." ⇒ 变量路径（取自变量池，如 n1.output.confidence）；
//   - 不含 "." ⇒ v2 短名 sugar（confidence/has_exec_advice/keyword，按「最近一份
//     报告」判定）。
//
// 变量未解析 ⇒ 该 case 不命中（走 default），并留痕——不静默：拼错的变量路径
// 在保存期会被 ValidateGraph 拦（引用不存在的节点），运行期未解析说明上游没产出
// 那个值，留痕比静默走 default 强。
// evalGraphEdgeWhen 边级条件判定（#27）：与 condition 节点 case 同一判定域。
// 返回 (是否命中, 未解析路径)；未解析不 panic，按不命中处理并留痕。
func (e *Engine) evalGraphEdgeWhen(nst *contract.ChainRunState, vars *graphVars, w agents.ChainWhen) (bool, string) {
	if strings.Contains(w.Field, ".") {
		got, ok := vars.lookup(strings.Split(w.Field, "."))
		if !ok {
			return false, w.Field
		}
		if w.Pointer != "" {
			got, ok = agents.ResolveJSONPointer(got, w.Pointer)
			if !ok {
				return false, w.Field + w.Pointer
			}
		}
		return agents.CompareGraphValue(w.Op, got, w.Value), ""
	}
	return evalChainWhen(w, nst.Input, nst.Last), ""
}

func (e *Engine) evalGraphCondition(sess *model.Session, node *agents.GraphNode,
	nst *contract.ChainRunState, vars *graphVars) (string, []string) {
	var unresolved []string
	for _, c := range node.Cases {
		if c.ID == agents.GraphCaseDefault {
			continue
		}
		if c.When == nil {
			continue
		}
		if strings.Contains(c.When.Field, ".") {
			got, ok := vars.lookup(strings.Split(c.When.Field, "."))
			if !ok {
				unresolved = append(unresolved, c.When.Field)
				continue
			}
			// JSON Pointer 下钻（ChainWhen.Pointer）：判定对象可以是输出整包
			// （field=n1.output.json + pointer=/severity）。路径不存在按
			// 「未解析」留痕并走 default，不 panic。
			if c.When.Pointer != "" {
				got, ok = agents.ResolveJSONPointer(got, c.When.Pointer)
				if !ok {
					unresolved = append(unresolved, c.When.Field+c.When.Pointer)
					continue
				}
			}
			if agents.CompareGraphValue(c.When.Op, got, c.When.Value) {
				e.pubGraphCondition(sess, nst, node, c, c.When.Field, c.When.Op, c.When.Value)
				return c.ID, unresolved
			}
			continue
		}
		if evalChainWhen(*c.When, nst.Input, nst.Last) {
			e.pubGraphCondition(sess, nst, node, c, c.When.Field, c.When.Op, c.When.Value)
			return c.ID, unresolved
		}
	}
	return agents.GraphCaseDefault, unresolved
}

// pubGraphCondition condition 节点判定留痕（与 v2 chain_condition 事件同款载荷）。
func (e *Engine) pubGraphCondition(sess *model.Session, nst *contract.ChainRunState,
	node *agents.GraphNode, c agents.GraphCase, field, op string, value any) {
	e.c.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventChainCondition, "info",
		map[string]any{"chain": nst.ChainSlug, "node_id": node.ID, "case": c.ID,
			"field": field, "op": op, "value": value, "branch": c.ID,
			"pointer": c.When.Pointer})
}

// skipGraphNode 未执行节点的 skip 留痕行。
func (e *Engine) skipGraphNode(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode, vars *graphVars) {
	step := node.GraphNodeToStep()
	e.skipChainNode(ctx, sess, topID, nst, step, node.ID)
}

// sessionEventID 会话当前最大事件 ID（节点执行窗口快照；best-effort：失败返回 0，
// 前端回落近似窗口，不阻断节点执行）。
func (e *Engine) sessionEventID(sessionID string) uint64 {
	v, err := repo.MaxSessionEventID(context.Background(), e.c.Deps().DB, sessionID)
	if err != nil {
		return 0
	}
	return v
}
