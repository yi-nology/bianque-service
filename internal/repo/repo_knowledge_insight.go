// 知识检索观测数据访问（批次四百四十九 A1）。
//
// 为什么不用 payload LIKE 过滤 tool：payload 列在 SQLite 侧是 BLOB、PG 侧是
// bytea，文本匹配不可移植（本仓 repo_notify.go 同款判据：列标记优先于文本匹配）。
// ⇒ 取事件行、Go 侧解析 payload（双方言零 SQL 分叉，与总览洞察面同口径）。
//
// 为什么两个 type 一次取回而不是各自取：调用侧要做「声明↔结果」配对，两类
// 事件必须落在**同一条 id ASC 时序**里才能配对（配对键含 step——call_id 是
// **环节内**短 ID t1..，跨 step 会重复，见 engine/scheduler/flow/helpers.go 的
// toolPairer；配对域不匹配会把 A 环节的结果算到 B 环节的 query 上）。
package repo

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// KnowledgeSearchEventCap 检索观测单次读取的事件条数上限（tool_call +
// tool_result 合计量级 ~10^3~10^4；上限防单次拉取无界）。
const KnowledgeSearchEventCap = 20000

// ListKnowledgeToolEventsSince 自 since 起 tool_call / tool_result 两类事件
// （id ASC，limit 截断）。creator 非空经会话属主子查询（非 admin 只看自己会话的
// 检索行为）。Go 侧再按 payload.tool 过滤出 search_knowledge——SQL 侧不做
// payload 文本匹配（BLOB/bytea 不可移植）。
func ListKnowledgeToolEventsSince(ctx context.Context, db *gorm.DB, since time.Time, limit int, creator string) ([]model.Event, error) {
	limit = clampLimitDefault(limit, KnowledgeSearchEventCap)
	var out []model.Event
	q := db.WithContext(ctx).Model(&model.Event{}).
		Where("type IN ? AND created_at >= ?", []string{"tool_call", "tool_result"}, since)
	if creator != "" {
		q = q.Where("session_id IN (SELECT session_id FROM bq_session WHERE creator = ?)", creator)
	}
	err := q.Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}
