package flow

// 子链节点执行（M4-C）：图里的一步 = 嵌套跑另一条图模型链。
//
// 语义边界：
//   - 子链在**同一会话**内执行（事件/审批/审计同一时间线），节点命名空间用
//     ChainRunState.PathPrefix 前缀隔离（"sub1/"），避免与父图 node_id 互踩；
//   - 子链内部**不再跑**自身聚合的 verdict/plan 收口（那是顶层 RunPackChain 的职责）：
//     本执行器只跑 child 图，把其节点报告聚合成**一份**父节点报告；
//   - 子链被人工闸门终止（Aborted）⇒ 父节点失败（由错误策略处置：terminate/fail-branch…）；
//   - 保存期已阻断环/深度/未装配（agents.ValidateChainRefs）；运行期再守一道
//     （防 DB 直改/遗留行绕过校验）。
import (
	"context"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/report"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func (e *Engine) runChainNode(ctx context.Context, sess *model.Session, topID *uint64,
	nst *contract.ChainRunState, node *agents.GraphNode) (*protocol.Report, error) {
	childSlug := strings.TrimSpace(node.Chain)

	// 运行期守卫：递归环 + 深度（保存期同一法律的服务侧兜底）。
	for _, s := range nst.ChainStack {
		if s == childSlug {
			err := ekiterrors.Newf("子链递归环：%s → %s", strings.Join(nst.ChainStack, " → "), childSlug)
			e.pubChainNode(sess, nst, node.ID, "chain", "failed", map[string]any{"child_chain": childSlug, "error": err.Error()})
			return nil, err
		}
	}
	if len(nst.ChainStack) >= agents.GraphSubChainMaxDepth {
		err := ekiterrors.Newf("子链嵌套深度超上限（%d 层）", agents.GraphSubChainMaxDepth)
		e.pubChainNode(sess, nst, node.ID, "chain", "failed", map[string]any{"child_chain": childSlug, "error": err.Error()})
		return nil, err
	}
	var child *agents.ChainDef
	if dep := e.c.Deps(); dep != nil && dep.Chains != nil {
		child = dep.Chains[childSlug]
	}
	if child == nil || child.Graph == nil {
		err := ekiterrors.Newf("子链 %s 不在当前装配或非图模型", childSlug)
		e.pubChainNode(sess, nst, node.ID, "chain", "failed", map[string]any{"child_chain": childSlug, "error": err.Error()})
		return nil, err
	}

	e.pubChainNode(sess, nst, node.ID, "chain", "running", map[string]any{"child_chain": childSlug})
	stack := append(append([]string{}, nst.ChainStack...), nst.ChainSlug)
	childSt := &contract.ChainRunState{
		ChainSlug:  child.Slug,
		Input:      nst.Input,
		Seq:        nst.Seq,
		Graph:      true,
		Resume:     nst.Resume,
		ResumeRow:  nst.ResumeRow,
		PathPrefix: nst.PathPrefix + node.ID + "/",
		ChainStack: stack,
	}
	if err := e.execGraph(ctx, sess, topID, child, childSt); err != nil {
		e.pubChainNode(sess, nst, node.ID, "chain", "failed", map[string]any{"child_chain": childSlug, "error": err.Error()})
		return nil, err
	}
	nst.Seq = childSt.Seq
	if childSt.Aborted != "" {
		err := ekiterrors.Newf("子链 %s 终止：%s", childSlug, childSt.Aborted)
		e.pubChainNode(sess, nst, node.ID, "chain", "failed", map[string]any{"child_chain": childSlug, "error": err.Error()})
		return nil, err
	}
	agg, _ := report.Aggregate(child.Slug, childSt.Chain)
	nst.Append(&agg)
	e.pubChainNode(sess, nst, node.ID, "chain", "succeeded", map[string]any{
		"child_chain": childSlug, "child_nodes": len(child.Graph.Nodes), "child_reports": len(childSt.Chain),
	})
	metrics.ObserveChainNode("chain", "succeeded")
	return &agg, nil
}
