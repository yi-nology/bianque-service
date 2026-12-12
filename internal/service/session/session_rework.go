package session

// 审批节点级退回重跑（#26，对标 LoopForge 人工 gate「send back to a step」）。
//
// 语义：审批卡在链内人工闸门（request_type=chain_gate）上给出 target_node + 说明时，
// 本服务做三件事（顺序是正确性的一部分）：
//
//  1. 种子续跑锚点：按内核重跑计划把「复用集（Plan.Skip ∩ 已完成节点产物）」写进
//     bq_chain_resume，InputSHA = 新输入（原文 + 退回说明）——下一轮同输入才能命中；
//  2. 排队新输入：结算旧排队 → 准入新输入（必须在驳回之前：引擎收尾读队列决定
//     「成功续跑」还是落终态）；
//  3. 驳回当前审批单：闸门收口 → 链终止 → 收尾看到排队输入 → 回 created → 派发面
//     认领下一轮，loadChainResume 命中锚点 ⇒ 目标节点及下游重跑、上游产物复用。
//
// 驳回失败（已被他方决策/过期）时把 1/2 的前置写入回滚，不制造孤儿锚点与幽灵输入。

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/oekit/gormx/tenant"
	"github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// requestTypeChainGate 链内人工闸门（approval.thrift/plan 提交面同字面量；本包只读判据）。
const requestTypeChainGate = "chain_gate"

// ChainNodeTarget 会话已执行链节点（#26 退回重跑目标候选）。
type ChainNodeTarget struct {
	NodeID string
	Status string
}

// ChainNodeTargets 会话已执行链节点（chain_node 事件投影，node_id 字典序）。
func (s *SessionSvc) ChainNodeTargets(ctx context.Context, sessionID string) ([]ChainNodeTarget, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	states, _, err := repo.LatestChainNodeStates(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]ChainNodeTarget, 0, len(states))
	for id, status := range states {
		out = append(out, ChainNodeTarget{NodeID: id, Status: status})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out, nil
}

// ReworkApproval 退回重跑（#26）：驳回当前闸门，并以 targetNode 为起点续跑同一链。
// 返回 true=已排程（驳回成功 + 新输入/锚点已落库，下一轮由派发面自动认领）。
func (s *SessionSvc) ReworkApproval(ctx context.Context, approvalID, targetNode, note, by string) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if s.sched == nil || s.approvals == nil {
		return false, ekiterrors.NewBadRequestError("退回重跑面未装配（调度器/审批面缺失）")
	}
	a, err := s.repos().Approvals.Get(ctx, approvalID)
	if err != nil {
		return false, err
	}
	if a.Status != model.ApprovalPending {
		return false, common.ErrNoPending("审批单已不在待决状态")
	}
	if a.RequestType != requestTypeChainGate {
		return false, ekiterrors.NewBadRequestError("仅链内人工闸门支持退回重跑（request_type=chain_gate）")
	}
	targetNode = strings.TrimSpace(targetNode)
	if targetNode == "" {
		return false, ekiterrors.NewBadRequestError("target_node 必填（退回重跑的起点节点）")
	}
	sess, err := repo.GetSession(ctx, s.db, a.SessionID)
	if err != nil {
		return false, err
	}
	if sess.Status != model.SessionWaitingApproval {
		return false, ekiterrors.NewConflictError("仅等待审批中的链运行可退回重跑，当前状态：" + sess.Status)
	}
	plan, err := s.sched.RerunPlan(ctx, a.SessionID, targetNode, "reopen")
	if err != nil {
		if ekiterrors.Is(err, scheduler.ErrRerunTargetNotInGraph) || ekiterrors.Is(err, scheduler.ErrRerunInvalidMode) ||
			ekiterrors.Is(err, scheduler.ErrNoChainRun) || ekiterrors.Is(err, scheduler.ErrChainNotReady) {
			return false, ekiterrors.NewBadRequestError(err.Error())
		}
		return false, err
	}
	if plan.Blocked {
		return false, ekiterrors.NewBadRequestError("退回重跑计划被内核阻塞（编排图/快照不一致或状态未知），拒绝执行")
	}
	// 旧产物标 stale（#27）：重开的节点旧结果不再代表当前有效产物；排程失败回滚标记。
	if err := repo.MarkChainNodeResultsStale(ctx, s.db, a.SessionID, plan.Run); err != nil {
		return false, err
	}
	staleMarked := true
	defer func() {
		if staleMarked {
			_ = repo.ClearChainNodeResultsStale(context.Background(), s.db, a.SessionID, plan.Run)
		}
	}()
	raw, err := repo.LatestUserInput(ctx, s.db, a.SessionID)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(raw) == "" {
		return false, ekiterrors.NewBadRequestError("会话无可退回的原始输入")
	}
	newInput := reworkInput(raw, targetNode, note)
	if len(newInput) > MaxInputLen {
		return false, ekiterrors.NewBadRequestError(fmt.Sprintf("退回说明过长（合并后 >%d 字节），请精简后重试", MaxInputLen))
	}
	// 复用集：计划内跳过（不重跑）且已有节点产物的节点；无产物者不种子，执行期重跑。
	results, err := repo.ListChainNodeResults(ctx, s.db, a.SessionID)
	if err != nil {
		return false, err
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
	row := &model.ChainResume{SessionID: a.SessionID, ChainSlug: plan.ChainSlug, InputSHA: encoding.Sha256(newInput), Pinned: true}
	repo.SetChainResumeNodes(row, nodes)
	if err := repo.SaveChainResume(ctx, s.db, row); err != nil {
		return false, err
	}
	// 排队新输入（先于驳回：收尾以队列存在为「回 created 续跑」判据）。
	if _, err := repo.SettleSessionInputs(ctx, s.db, a.SessionID, repo.InputDiscarded, repo.InputReasonSuperseded); err != nil {
		_ = repo.DeleteChainResume(ctx, s.db, a.SessionID)
		return false, err
	}
	if err := repo.AdmitSessionInput(ctx, s.db, &model.SessionInput{SessionID: a.SessionID, Content: newInput}); err != nil {
		_ = repo.DeleteChainResume(ctx, s.db, a.SessionID)
		return false, err
	}
	decisionNote := "退回重跑：" + targetNode
	if n := strings.TrimSpace(note); n != "" {
		decisionNote += "（" + n + "）"
	}
	ok, derr := s.approvals.Decide(ctx, approvalID, model.ApprovalRejected, by, decisionNote, "", nil)
	if derr != nil || !ok {
		// 驳回没落地：撤回前置写入，不留孤儿锚点/幽灵输入。
		_ = repo.DeleteChainResume(ctx, s.db, a.SessionID)
		_, _ = repo.SettleSessionInputs(ctx, s.db, a.SessionID, repo.InputDiscarded, repo.InputReasonSuperseded)
		if derr != nil {
			return false, derr
		}
		return false, ekiterrors.NewConflictError("审批单已被决策或已过期，退回重跑未排程")
	}
	// 退回重跑留痕（#26 审计/运行详情轮次）：approval 决策事件已记 rejected，这里补
	// 「从哪个节点重开、谁发起、原因」——事件是运行详情的单源，无需额外 DDL。
	s.sched.Publisher().PubEvent(a.SessionID, a.CaseID, nil,
		events.ApprovalReworkRequested(approvalID, targetNode, by, strings.TrimSpace(note)))
	staleMarked = false
	return true, nil
}

// reworkInput 构造下一轮输入：原文 + 退回说明（模型可见的目标节点与理由）。
func reworkInput(raw, targetNode, note string) string {
	var b strings.Builder
	b.WriteString(raw)
	b.WriteString("\n\n（人工退回重跑）")
	if n := strings.TrimSpace(note); n != "" {
		b.WriteString(n)
	} else {
		b.WriteString("审批人在人工闸门处退回，要求重做该节点及下游。")
	}
	b.WriteString("\n请从节点 ")
	b.WriteString(targetNode)
	b.WriteString(" 重新执行；上游已完成的节点产物已复用。")
	return b.String()
}
