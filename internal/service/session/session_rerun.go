package session

// 节点级重跑执行面（M3-C2）：kernel 计划（C1）→ 种子续跑锚点 → 重开会话 → 同输入再跑。
//
// 语义：
//   - Reopen：目标 + 下游（内核依赖闭包级联）重跑；Force：仅目标重跑、其余复用产物。
//   - 复用集 = Plan.Skip ∩ bq_chain_node_result（只读节点产物）。condition/approval/
//     notify 不产节点产物 ⇒ 不种子 ⇒ 执行期重判/重提审——沿用 chain_resume 既有
//     「人工决策与副作用节点不复用」边界，不在这里放宽。
//   - 计一次提问配额（重跑也是执行；与 InjectInput 终态续跑同口径）。
import (
	"context"
	"strings"

	"github.com/oekit/gormx/tenant"
	"github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func (s *SessionSvc) RerunNode(ctx context.Context, sessionID, nodeID, mode string, v identity.Viewer) (*scheduler.RerunPlan, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if s.sched == nil {
		return nil, ekiterrors.NewBadRequestError("重跑面未装配（调度器缺失）")
	}
	sess, err := s.repos().Sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !model.IsSessionReopenable(sess.Status) {
		return nil, ekiterrors.NewConflictError("仅终态会话可节点重跑")
	}
	plan, err := s.sched.RerunPlan(ctx, sessionID, nodeID, mode)
	if err != nil {
		if ekiterrors.Is(err, scheduler.ErrRerunTargetNotInGraph) || ekiterrors.Is(err, scheduler.ErrRerunInvalidMode) ||
			ekiterrors.Is(err, scheduler.ErrNoChainRun) || ekiterrors.Is(err, scheduler.ErrChainNotReady) {
			return nil, ekiterrors.NewBadRequestError(err.Error())
		}
		return nil, err
	}
	if plan.Blocked {
		return nil, ekiterrors.NewBadRequestError("重跑计划被内核阻塞（编排图/快照不一致或状态未知），拒绝执行")
	}
	// 旧产物标 stale（#27）：目标+下游即将重跑，读面不得把上一轮产物当当前有效。
	// 排程失败（后续任一错误返回）由 defer 撤销标记。
	if err := repo.MarkChainNodeResultsStale(ctx, s.db, sessionID, plan.Run); err != nil {
		return nil, err
	}
	staleMarked := true
	defer func() {
		if staleMarked {
			_ = repo.ClearChainNodeResultsStale(context.Background(), s.db, sessionID, plan.Run)
		}
	}()
	raw, err := repo.LatestUserInput(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, ekiterrors.NewBadRequestError("会话无可重跑的原始输入")
	}
	if s.quotaGate != nil && v.Role != "" {
		if err := s.quotaGate(v); err != nil {
			return nil, err
		}
	}
	results, err := s.repos().Nodes.List(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	skip := make(map[string]bool, len(plan.Skip))
	for _, id := range plan.Skip {
		skip[id] = true
	}
	nodes := make([]repo.ChainResumeNode, 0, len(results))
	for _, r := range results {
		if !skip[r.NodeID] || r.Report == "" || r.Ref == "" {
			continue
		}
		nodes = append(nodes, repo.ChainResumeNode{Path: r.NodeID, Ref: r.Ref, Report: r.Report})
	}
	row := &model.ChainResume{SessionID: sessionID, ChainSlug: plan.ChainSlug, InputSHA: encoding.Sha256(raw)}
	repo.SetChainResumeNodes(row, nodes)
	if err := repo.SaveChainResume(ctx, s.db, row); err != nil {
		return nil, err
	}
	// 与 InjectInput 终态续跑同序：结算存量排队 → 准入 → 重开 → 折清旧终报 → 发布。
	if _, err := s.repos().Inputs.Settle(ctx, sessionID, repo.InputDiscarded, repo.InputReasonSuperseded); err != nil {
		return nil, err
	}
	if err := repo.AdmitSessionInput(ctx, s.db, &model.SessionInput{SessionID: sessionID, Content: raw, Author: inputAuthor(v)}); err != nil {
		return nil, err
	}
	ok, err := s.repos().Sessions.ReopenTerminal(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 状态在读写间隙被收敛：清掉本方法的前置写入（锚点/准入行），不制造假进度。
		_ = repo.DeleteChainResume(ctx, s.db, sessionID)
		_, _ = s.repos().Inputs.Settle(ctx, sessionID, repo.InputDiscarded, repo.InputReasonSuperseded)
		return nil, ekiterrors.NewConflictError("会话状态已变化，请刷新后重试")
	}
	s.foldAndClearStaleReport(ctx, sess)
	s.sched.PublishUserInput(sessionID, sess.CaseID, raw, inputAuthor(v), false, false, nil)
	staleMarked = false
	return plan, nil
}
