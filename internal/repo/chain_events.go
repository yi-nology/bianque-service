package repo

// 链节点状态事件投影（M3-C1 节点级重跑计划的事件面输入）。
//
// 数据源=bq_event 的 chain_node 事件（Publisher 落库，与流式/回放同源；**不是**
// bq_engine_event——后者是 runtime 引擎自己的事件面，chain_node 不走那里）。
// 口径：按事件 id 升序回放，同 node_id 后写覆盖先写（取最近一次执行状态）；
// node_id 缺失回落 path（v2 树模型路径；图模型 payload 必带 node_id）。
// chain 取最后一条非空——同一会话可能先后跑过多条链，重跑计划以最后一条为当前图。
import (
	"context"
	"encoding/json"
	stderrors "errors"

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
	var rows []model.Event
	if err := db.WithContext(ctx).
		Where("session_id = ? AND type = ?", sessionID, eventbus.EventChainNode).
		Order("id asc").Find(&rows).Error; err != nil {
		return nil, "", errors.Wrap(err, "读取链节点事件失败", "session", sessionID)
	}
	states := make(map[string]string, len(rows))
	chain := ""
	for _, r := range rows {
		var p map[string]any
		if json.Unmarshal(r.Payload, &p) != nil {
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

// FirstUserInput 会话**首条** user_input 原文（历史运行回放用：复现最初诉求，
// 不是最后一轮追问）。无记录返回空串。
func FirstUserInput(ctx context.Context, db *gorm.DB, sessionID string) (string, error) {
	var ev model.Event
	err := db.WithContext(ctx).Where("session_id = ? AND type = ?", sessionID, eventbus.EventUserInput).
		Order("id ASC").First(&ev).Error
	if stderrors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", errors.Wrap(err, "读取首条用户输入失败", "session", sessionID)
	}
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(ev.Payload, &p)
	return p.Text, nil
}

// LatestUserInput 会话最近一次 user_input 原文（重跑以同输入触发，续跑锚点的
// InputSHA 必须与它一致，否则 loadChainResume 会把锚点当「换输入」重置）。
// 无记录返回空串（调用方自行判错）。
func LatestUserInput(ctx context.Context, db *gorm.DB, sessionID string) (string, error) {
	evs, err := ListEventsByType(ctx, db, sessionID, eventbus.EventUserInput, 1)
	if err != nil {
		return "", errors.Wrap(err, "读取用户输入事件失败", "session", sessionID)
	}
	if len(evs) == 0 {
		return "", nil
	}
	var p struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(evs[0].Payload, &p)
	return p.Text, nil
}
