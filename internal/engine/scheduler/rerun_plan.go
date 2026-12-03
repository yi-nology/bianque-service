package scheduler

// 节点级重跑计划（M3-C1）：把 kernel#561 的 Reopen/ForceRun 决定出口接到宿主
// 真图上——完成态取事件面投影，图取当前装配链定义。
//
// 只读、无副作用：本方法只算「该跑哪些节点」，不重开会话、不执行。
// 执行面（按 Plan 重开会话 + 复用 Plan.Skip 节点产物）是 C2 切片。

import (
	"context"

	"fmt"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/rerun"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 可判别错误面（服务层映射 4xx；其余按 500）。
var (
	ErrNoChainRun    = errors.New("rerun: 会话无链执行记录")
	ErrChainNotReady = errors.New("rerun: 链不在当前装配或非图模型")
)

// 服务层经 facade 消费（archcheck service-engine-facade-only）：重跑计划的类型与
// 可判别错误在此转出，服务层不直连 rerun 子包。
type RerunPlan = rerun.Plan

var (
	// ErrRerunInvalidMode 重跑模式非法（reopen|force）。
	ErrRerunInvalidMode = rerun.ErrInvalidMode
	// ErrRerunTargetNotInGraph 目标节点不在编排图内。
	ErrRerunTargetNotInGraph = rerun.ErrTargetNotInGraph
)

// RerunPlan 计算会话中某节点的重跑计划。
//
// 失败面（均显形，不返回空计划）：
//   - 会话无链执行记录（chain_node 事件为空）⇒ 不是链会话，无节点可重跑；
//   - 链不在当前装配（模板被删/包被卸）或非图模型 ⇒ 图不可用；
//   - 目标节点不在图内 / 模式非法 ⇒ rerun 包的可判别错误。
func (s *Scheduler) RerunPlan(ctx context.Context, sessionID, target, mode string) (*rerun.Plan, error) {
	db := s.d().DB
	if db == nil {
		return nil, errors.New("rerun: 数据库未装配")
	}
	states, chainSlug, err := repo.LatestChainNodeStates(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	if chainSlug == "" {
		return nil, fmt.Errorf("%w: session=%s", ErrNoChainRun, sessionID)
	}
	ch := s.d().Chains[chainSlug]
	if ch == nil || ch.Graph == nil {
		return nil, fmt.Errorf("%w: chain=%s", ErrChainNotReady, chainSlug)
	}
	runStatus := ""
	if sess, err := repo.GetSession(ctx, db, sessionID); err == nil {
		runStatus = sess.Status
	}
	nodes := rerun.NodesFromGraph(ch.Graph)
	// 子链节点事件带命名空间前缀（M4-C）：只把父图内节点的完成态喂给计划面——
	// 子链内部节点不是父图节点，混入会触发 done_not_in_graph 假异常。
	inGraph := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		inGraph[n.ID] = true
	}
	for id := range states {
		if !inGraph[id] {
			delete(states, id)
		}
	}
	plan, err := rerun.Build(rerun.Request{
		Nodes:      nodes,
		NodeStatus: states,
		RunStatus:  runStatus,
		Target:     target,
		Mode:       rerun.Mode(mode),
	})
	if err != nil {
		return nil, err
	}
	plan.ChainSlug = chainSlug
	return plan, nil
}
