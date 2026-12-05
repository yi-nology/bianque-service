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

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// SessionNodes 会话节点产物清单（node_id 升序）。report 全文不随列表下发——
// 链长时报告总量可观，列表只出元数据，详情端点按需取。
func (s *SessionSvc) SessionNodes(ctx context.Context, sessionID string) ([]model.ChainNodeResult, error) {
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	return repo.ListChainNodeResults(ctx, s.db, sessionID)
}

// SessionNode 单节点产物全文。无产物 ⇒ 404（未执行/非产出节点/运行未收尾），
// 不返回空壳 200——前端据此区分「该节点没有报告」与「接口坏了」。
func (s *SessionSvc) SessionNode(ctx context.Context, sessionID, nodeID string) (*model.ChainNodeResult, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		return nil, ekiterrors.NewBadRequestError("node_id 必填")
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	row, err := repo.GetChainNodeResult(ctx, s.db, sessionID, nodeID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.NewNotFoundError("节点无持久产物（未执行、非产出节点，或运行尚未收尾）")
	}
	return row, nil
}
