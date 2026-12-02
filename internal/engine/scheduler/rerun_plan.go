package scheduler

// 节点级重跑计划（M3-C1）：把 kernel#561 的 Reopen/ForceRun 决定出口接到宿主
// 真图上——完成态取事件面投影，图取当前装配链定义。
//
// 只读、无副作用：本方法只算「该跑哪些节点」，不重开会话、不执行。
// 执行面（按 Plan 重开会话 + 复用 Plan.Skip 节点产物）是 C2 切片。

import (
	"context"

	"github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/rerun"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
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
		return nil, errors.Newf("rerun: 会话 %s 无链执行记录（chain_node 事件为空）", sessionID)
	}
	ch := s.d().Chains[chainSlug]
	if ch == nil || ch.Graph == nil {
		return nil, errors.Newf("rerun: 链 %s 不在当前装配或非图模型", chainSlug)
	}
	runStatus := ""
	if sess, err := repo.GetSession(ctx, db, sessionID); err == nil {
		runStatus = sess.Status
	}
	return rerun.Build(rerun.Request{
		Nodes:      rerun.NodesFromGraph(ch.Graph),
		NodeStatus: states,
		RunStatus:  runStatus,
		Target:     target,
		Mode:       rerun.Mode(mode),
	})
}
