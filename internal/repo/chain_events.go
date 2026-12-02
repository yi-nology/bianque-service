package repo

// 链节点状态事件投影（M3-C1 节点级重跑计划的事件面输入）。
//
// 数据源=bq_engine_event 的 chain_node 事件（引擎逐事件持久，与流式/回放同源）。
// 口径：按事件 id 升序回放，同 node_id 后写覆盖先写（取最近一次执行状态）；
// node_id 缺失回落 path（v2 树模型路径；图模型 payload 必带 node_id）。
// chain 取最后一条非空——同一会话可能先后跑过多条链，重跑计划以最后一条为当前图。
import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// LatestChainNodeStates 返回 (node_id→最近状态, 链 slug, error)。
//
// 事件面读失败必须原样返回（不能当成「无完成记录」——那会让计划把已完成节点
// 全判待执行，与账本不一致）。
func LatestChainNodeStates(ctx context.Context, db *gorm.DB, sessionID string) (map[string]string, string, error) {
	var rows []model.EngineEvent
	if err := db.WithContext(ctx).
		Where("session_id = ? AND type = ?", sessionID, eventbus.EventChainNode).
		Order("id asc").Find(&rows).Error; err != nil {
		return nil, "", errors.Wrap(err, "读取链节点事件失败", "session", sessionID)
	}
	states := make(map[string]string, len(rows))
	chain := ""
	for _, r := range rows {
		var p map[string]any
		if json.Unmarshal([]byte(r.Payload), &p) != nil {
			// 坏载荷不阻断计划：缺记录=未执行（保守侧），与「事件没写成功」同处置。
			continue
		}
		id, _ := p["node_id"].(string)
		if id == "" {
			id, _ = p["path"].(string)
		}
		status, _ := p["status"].(string)
		if id != "" && status != "" {
			states[id] = status
		}
		if slug, _ := p["chain"].(string); slug != "" {
			chain = slug
		}
	}
	return states, chain, nil
}
