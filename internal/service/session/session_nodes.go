package session

// 运行详情节点检查器（LoopForge 对标第二波）：bq_chain_node_result 的只读出口。
//
// 为什么单开读面：节点产物（protocol.Report）此前只有节点重跑内部消费者（种子
// 回灌），前端运行详情只能看 chain_node 事件的 status/附加字段——「这个节点到底
// 产出了什么结论/证据」不可见。LoopForge 的节点检查器把每节点日志/产物做成第一
// 等读面，这里补同样的最小面：清单（元数据）+ 单节点全文（report 原始 JSON）。
//
// 边界：事件型节点（condition/approval/notify 等）不产报告、不在清单内——节点表
// 仍以 chain_node 事件流为准，本读面只负责补「产物」，不假装清单=全图节点。
// 授权：读面与运行详情同口径（sessGuard / CanView，分享可见）；不做写判定。

import (
	"context"
	"strings"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SessionNodes 会话节点产物清单（node_id 升序）。report 全文不随列表下发——
// 链长时报告总量可观，列表只出元数据，详情端点按需取。
func (s *SessionSvc) SessionNodes(ctx context.Context, sessionID string) ([]model.ChainNodeResult, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if _, err := s.repos().Sessions.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.repos().Nodes.List(ctx, sessionID)
}

// SessionNode 单节点产物全文。无产物 ⇒ 404（未执行/非产出节点/运行未收尾），
// 不返回空壳 200——前端据此区分「该节点没有报告」与「接口坏了」。
func (s *SessionSvc) SessionNode(ctx context.Context, sessionID, nodeID string) (*model.ChainNodeResult, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return nil, ekiterrors.NewBadRequestError("node_id 必填")
	}
	if _, err := s.repos().Sessions.Get(ctx, sessionID); err != nil {
		return nil, err
	}
	row, err := s.repos().Nodes.Get(ctx, sessionID, nodeID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.NewNotFoundError("节点无持久产物（未执行、非产出节点，或运行尚未收尾）")
	}
	return row, nil
}

// SessionNodeEvents 节点执行窗口内的事件（LoopForge 节点日志面）：区间来自产物行
// 的执行前后 MAX(id) 快照；历史产物无区间 ⇒ 404（前端回落近似窗口，不伪造精确）。
// after 为区间内前向分页游标；limit 越界由 handler 钳制。
func (s *SessionSvc) SessionNodeEvents(ctx context.Context, sessionID, nodeID string, after uint64, limit int) ([]model.Event, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	row, err := s.SessionNode(ctx, sessionID, nodeID)
	if err != nil {
		return nil, err
	}
	if row.EventIDStart == 0 || row.EventIDEnd == 0 || row.EventIDEnd < row.EventIDStart {
		return nil, ekiterrors.NewNotFoundError("该节点无事件区间记录（历史产物或执行窗口未捕获）")
	}
	limit = pagination.Policy{DefaultPageSize: 500, MaxPageSize: 2000, OverMax: pagination.OverMaxFallback}.NormalizeLimit(limit)
	evs, qerr := s.repos().Events.Between(ctx, sessionID, row.EventIDStart, row.EventIDEnd, after, limit)
	if qerr != nil {
		return nil, ekiterrors.Wrap(qerr, "读取节点事件失败")
	}
	return evs, nil
}
