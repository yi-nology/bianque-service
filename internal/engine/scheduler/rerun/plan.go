// Package rerun —— 节点级重跑的计划面（M3-C1，kernel#561：checkpoint 的
// Reopen/ForceRun 决定出口）。
//
// 职责边界：本包只做「该重跑哪些节点」的**纯计划**——宿主侧图 → StepDef、
// 事件面完成态 → Snapshot.Done、宿主决定 → BuildPlanOptions，然后调用
// checkpoint.BuildPlanWithOptions。不触碰执行、不读写 DB（纯函数，可全量单测）。
// 执行面（按计划重开会话 / 复用已完成节点产物）由 C2 接线。
//
// 与既有 chain_resume 的关系：bq_chain_resume 是「同链同输入重跑复用只读节点
// 报告」的既有机制；本包是它的**决定单源**——Reopen 的级联由内核依赖闭包一次
// 算清，宿主不手算后继清单（issue #561 的立包动机）。C2 把 Plan.Skip 映射为
// resume 复用集。
//
// 完成态口径（宿主节点状态词表 → 内核 Done）：
//   - succeeded / skipped = 已结算（可信完成）⇒ 计入 Done。skipped 是**条件分支
//     的确定性决策**（另一条分支不跑），不是「没做完」——不计入会让另一条分支上
//     的节点全部被判失序而整体重跑；
//   - failed / rejected / expired / blocked / running / waiting / approved… =
//     未结算 ⇒ 不在 Done，本次必然进 Run（failed 节点重跑正是入口场景）。
//
// 与内核词表的对齐：Done 只装「完成且可信」；内核对图内声明依赖做传递闭包，
// 本包不另算可信边界。未知状态按内核口径**阻塞**（AnomalyUnknownStatus），
// 显式 Reopen/ForceRun 也不豁免——「判不了」不是放行的理由（issue #219）。
package rerun

import (
	"fmt"
	ekiterrors "github.com/oekit/pkg/errors"
	"strings"

	"github.com/yi-nology/goagent-kernel/checkpoint"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Mode 重跑模式（与 kernel BuildPlanOptions 的两字段一一对应）。
type Mode string

const (
	// ModeReopen 显式重开：目标节点重置为待执行，并按内核依赖闭包**级联重开
	// 其后继**（后继的可信完成建立在被重开节点之上）。产物在 Plan.Reopened 显形。
	ModeReopen Mode = "reopen"
	// ModeForce 显式重跑：目标节点重新纳入本次执行、**不级联**——后继的完成
	// 记录仍算可信、照旧跳过。典型场景：已终态运行上换参数重跑指定节点。
	ModeForce Mode = "force"
)

// 错误面（可判别，供上层映射 4xx）。
var (
	// ErrInvalidMode 重跑模式不在 reopen|force 内。
	ErrInvalidMode = ekiterrors.New("rerun: 重跑模式非法（reopen|force）")
	// ErrTargetNotInGraph 目标节点不在当前编排图内——声明无效必须显形，
	// 不能静默返回一份「什么都没重开」的计划。
	ErrTargetNotInGraph = ekiterrors.New("rerun: 目标节点不在编排图内")
)

// Node 宿主侧编排图的一个节点（从 agents.GraphDef 归一）。
type Node struct {
	ID string
	// DependsOn 全部直接前驱（图内入边的源节点）。
	DependsOn []string
}

// Request 计划输入。
type Request struct {
	// Nodes 当前编排图（顺序=图定义顺序；输出 Run/Skip 保持该顺序）。
	Nodes []Node
	// NodeStatus 各节点最近一次执行状态（chain_node 事件投影；缺失=未执行）。
	NodeStatus map[string]string
	// RunStatus 整次运行的状态（会话/链状态词表；空=按节点结算面推导）。
	RunStatus string
	Target    string
	Mode      Mode
}

// Anomaly 一条内核不一致报告（原样搬运，供观测面显形）。
type Anomaly struct {
	Kind   string
	Step   string
	Detail string
}

// Plan 计划结果（kernel Plan 的宿主视图）。
type Plan struct {
	// ChainSlug 计划所属链（调度层填充；纯 Build 不感知链名）。
	ChainSlug string
	Target    string
	Mode      Mode
	Run       []string // 本次要执行的节点（含目标；Reopen 含级联后继）
	Skip      []string // 本次不执行的节点（已完成且可信）
	Reopened  []string // 因显式重开被作废完成记录的节点（Reopen 目标+级联；Force 恒空）
	// Anomalies 编排图/快照不一致（内核报告原样，不吞）。
	Anomalies []Anomaly
	// Blocked 内核拒绝给出可执行计划（未知状态/终态闸未豁免等）。
	Blocked bool
}

// settled 已结算（可信完成）的节点状态。
func settled(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "succeeded", "skipped":
		return true
	default:
		return false
	}
}

// NodesFromGraph 图模型 → 计划节点（前驱=入边源；悬空边端点忽略——图的连通性
// 已在保存/编译期校验，这里只服务计划面，不重复裁决）。
func NodesFromGraph(g *agents.GraphDef) []Node {
	if g == nil {
		return nil
	}
	preds := make(map[string][]string, len(g.Nodes))
	inGraph := make(map[string]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.ID == "" {
			continue
		}
		inGraph[n.ID] = true
	}
	for _, e := range g.Edges {
		if !inGraph[e.From] || !inGraph[e.To] || e.From == e.To {
			continue
		}
		preds[e.To] = append(preds[e.To], e.From)
	}
	out := make([]Node, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.ID == "" {
			continue
		}
		out = append(out, Node{ID: n.ID, DependsOn: preds[n.ID]})
	}
	return out
}

// Build 计算重跑计划。纯函数：同样的入参必得同样的计划。
func Build(req Request) (*Plan, error) {
	mode := Mode(strings.ToLower(strings.TrimSpace(string(req.Mode))))
	if mode != ModeReopen && mode != ModeForce {
		return nil, fmt.Errorf("%w: %q", ErrInvalidMode, req.Mode)
	}
	target := strings.TrimSpace(req.Target)
	if target == "" {
		return nil, fmt.Errorf("%w: 目标节点为空", ErrTargetNotInGraph)
	}
	inGraph := make(map[string]bool, len(req.Nodes))
	for _, n := range req.Nodes {
		inGraph[n.ID] = true
	}
	if !inGraph[target] {
		return nil, fmt.Errorf("%w: %s", ErrTargetNotInGraph, target)
	}

	// 宿主图 → 内核 StepDef：根节点必须显式 Isolated（空 DependsOn 会被当作
	// 位置隐含前驱=依赖图内更早的全部节点，混图下会造出假依赖）。
	defs := make([]checkpoint.StepDef, 0, len(req.Nodes))
	done := make([]string, 0, len(req.Nodes))
	for _, n := range req.Nodes {
		def := checkpoint.StepDef{ID: n.ID}
		if len(n.DependsOn) == 0 {
			def.Isolated = true
		} else {
			def.DependsOn = append([]string(nil), n.DependsOn...)
		}
		defs = append(defs, def)
		if settled(req.NodeStatus[n.ID]) {
			done = append(done, n.ID)
		}
	}

	runStatus := strings.ToLower(strings.TrimSpace(req.RunStatus))
	if runStatus == "" {
		// 未给运行态：全图结算且至少有一个 Done ⇒ 视作已成功终结；否则在途。
		if len(done) == len(defs) && len(done) > 0 {
			runStatus = "succeeded"
		} else {
			runStatus = "running"
		}
	}
	snap := &checkpoint.Snapshot{RunID: "rerun-plan", Status: runStatus, Done: done}
	opts := checkpoint.BuildPlanOptions{}
	if mode == ModeReopen {
		opts.Reopen = []string{target}
	} else {
		opts.ForceRun = []string{target}
	}
	kp := checkpoint.BuildPlanWithOptions(defs, snap, opts)

	p := &Plan{
		Target: target, Mode: mode,
		Run: append([]string(nil), kp.Run...), Skip: append([]string(nil), kp.Skip...),
		Reopened: append([]string(nil), kp.Reopened...),
		Blocked:  kp.Blocked(),
	}
	for _, a := range kp.Anomalies {
		p.Anomalies = append(p.Anomalies, Anomaly{Kind: string(a.Kind), Step: a.Step, Detail: a.Detail})
	}
	return p, nil
}
