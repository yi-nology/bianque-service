// Event 聚合数据访问（append-only：只 INSERT，不提供任何 UPDATE 路径；MarkEventNotified
// 的推送标记列除外，见 repo_notify.go）。含恢复扫描用的事件静默时间口径（双方言同构）。
package repo

import (
	"context"
	"strings"
	"time"

	"github.com/oekit/gormx"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/oekit/pkg/timex"
	"gorm.io/gorm"
)

// InsertEvent 落一条审计事件。
func InsertEvent(ctx context.Context, db *gorm.DB, e *model.Event) error {
	return db.WithContext(ctx).Create(e).Error
}

// MaxEventID 全表最大事件 ID（SSE 全局尾随游标初始化；空表=0）。
func MaxEventID(ctx context.Context, db *gorm.DB) (uint64, error) {
	var max any
	err := db.WithContext(ctx).Raw("SELECT MAX(id) FROM " + model.Event{}.TableName()).Row().Scan(&max)
	if err != nil || max == nil {
		return 0, err
	}
	switch v := max.(type) {
	case int64:
		return uint64(v), nil
	case uint64:
		return v, nil
	default:
		return 0, ekiterrors.Newf("MaxEventID: 未知的 MAX(id) 类型 %T", max)
	}
}

// MaxSessionEventID 会话当前最大事件 ID（无事件返回 0）。会话首屏快照的增量游标来源：
// 前端拿它作 SSE 起点（after=此值），因此**不依赖事件回放**即可渲染首屏。
// 与 MaxEventID 的区别是带 session_id 过滤——契约是「该会话的最后一条」，
// 用全表最大 id 会把别的会话的进度算进来（语义错，虽然不会丢事件）。
// 单列聚合不读事件行：长会话（万级事件）下与 ListEvents 的代价差两个数量级。
func MaxSessionEventID(ctx context.Context, db *gorm.DB, sessionID string) (uint64, error) {
	var max any
	err := db.WithContext(ctx).Raw(
		"SELECT MAX(id) FROM "+model.Event{}.TableName()+" WHERE session_id = ?", sessionID,
	).Row().Scan(&max)
	if err != nil || max == nil {
		return 0, err
	}
	switch v := max.(type) {
	case int64:
		return uint64(v), nil
	case uint64:
		return v, nil
	default:
		return 0, ekiterrors.Newf("MaxSessionEventID: 未知的 MAX(id) 类型 %T", max)
	}
}

// ListEventsGtID 全局按 ID 尾随（跨副本 SSE 桥接用）：id 升序取 afterID 之后的新事件。
// bq_event 自增 ID 是唯一单调空间（pub 落库取号），全局尾随即跨副本事件流的补齐路径。
func ListEventsGtID(ctx context.Context, db *gorm.DB, afterID uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).
		Where("id > ?", afterID).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// PruneOldEvents 保留窗口外事件批量清扫（bq_event 无界膨胀治理）：按 id 分批删除
// （大批量单 DELETE 长事务锁表/拖垮复制），返回累计删除行数。只清过程留痕——
// 会话行/FinalReport/用量台账不动。
func PruneOldEvents(ctx context.Context, db *gorm.DB, olderThan time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 5000
	}
	var total int64
	for {
		res := db.WithContext(ctx).Exec(
			"DELETE FROM "+model.Event{}.TableName()+" WHERE id IN (?)",
			db.Model(&model.Event{}).Select("id").Where("created_at < ?", olderThan).Limit(batch),
		)
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < int64(batch) {
			return total, nil
		}
	}
}

// ListEvents 会话事件（SSE 断线续看按 afterID）。
func ListEvents(ctx context.Context, db *gorm.DB, sessionID string, afterID uint64, limit int) ([]model.Event, error) {
	return ListEventsKinds(ctx, db, sessionID, afterID, limit, nil)
}

// ListEventsKinds 会话事件的帧类型下推形态（批740，C1 评审 I-1 清偿）：kinds 非空 ⇒
// 追加 WHERE type IN (kinds)——取页即在类型子集上执行。报告档（frames=report）据此
// 把白名单四帧收窄推到 SQL 侧：密集单类型带（数百行连续 text_delta）不再把白名单帧
// 挤出取页窗口——取页后过滤形态下 before= 翻页遇带空页假放尽（无游标可续、中段
// 白名单帧永远到不了）、after= 续传恒空且游标无法越带。
//
// kinds 为 nil/空集 ⇒ 不加 type 条件（缺省全量语义不变：无 frames 参数的查询零变化，
// NULL/空集参数=不推下）。repo 不 import engine/events（architecture-policy
// repo-no-upward 禁数据层上溯编排层）：kind 集合由调用方从 events.ReportFrameKinds()
// 搬运，repo 只认 []string。
func ListEventsKinds(ctx context.Context, db *gorm.DB, sessionID string, afterID uint64, limit int, kinds []string) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Where("session_id = ?", sessionID)
	if len(kinds) > 0 {
		q = q.Where("type IN ?", kinds)
	}
	if afterID > 0 {
		q = q.Where("id > ?", afterID)
	}
	err := q.Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListEventsBefore 向后翻页（批次二百九十三，前端「加载更早」补拉）：id<beforeID 的
// 最近 limit 条，升序返回（与 ListEvents 同线序契约）——DESC 取尾再反转（ASC+Limit
// 只会拿到最早 N 条，同 ListEventsByType 打法）。beforeID=0 当全量头部（id 下无界）。
func ListEventsBefore(ctx context.Context, db *gorm.DB, sessionID string, beforeID uint64, limit int) ([]model.Event, error) {
	return ListEventsKindsBefore(ctx, db, sessionID, beforeID, limit, nil)
}

// ListEventsKindsBefore 向后翻页的帧类型下推形态（批740，同 ListEventsKinds 口径）：
// kinds 非空 ⇒ WHERE type IN (kinds)——DESC 取尾在**类型子集**上执行（每页必含
// kinds 内帧、游标可越密集单类型带推进），不是取页后过滤。kinds 为 nil/空集 ⇒ 语义
// 与 ListEventsBefore 全等（缺省全量零变化）。
func ListEventsKindsBefore(ctx context.Context, db *gorm.DB, sessionID string, beforeID uint64, limit int, kinds []string) ([]model.Event, error) {
	var out []model.Event
	q := db.WithContext(ctx).Where("session_id = ?", sessionID)
	if len(kinds) > 0 {
		q = q.Where("type IN ?", kinds)
	}
	if beforeID > 0 {
		q = q.Where("id < ?", beforeID)
	}
	if err := q.Order("id DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// ListEventsByType 最近 limit 条指定类型事件（id 升序返回；多轮对话历史构建用，
// DESC 取尾再反转——ASC+Limit 只会拿到最早的 N 条）。
func ListEventsByType(ctx context.Context, db *gorm.DB, sessionID, typ string, limit int) ([]model.Event, error) {
	var out []model.Event
	err := db.WithContext(ctx).Where("session_id = ? AND type = ?", sessionID, typ).
		Order("id DESC").Limit(limit).Find(&out).Error
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// ListAuditEvents 系统级审计分页查询（type 前缀过滤；id 倒序=时间倒序，limit≤200 缺省 50）。
// 凭证平面审计轨迹页与后续系统审计端点共用（spec 2026-09-11 §10）。
// auditSessionFlowTypes 会话流水事件（实弹审计）：无 type_prefix 时会混入审计口径刷屏
// （payload 原文直出超出 audit.go「系统级审计」契约）——按类型黑名单排除，保留
// automation_*/credential_*/approval_*/expert_* 等系统级事件。
var auditSessionFlowTypes = []string{
	"user_input", "reasoning", "text", "tool_call", "tool_result",
	"step_started", "step_finished", "session_created", "session_finished",
	"llm_usage", "report_validated", "report_violation", "intent_routed",
	"session_status", "execution_result", "approval_decided",
	"report_delta", // 报告增量流（SSE 真打字机）单会话数十条，不入会刷屏系统审计列表
}

func ListAuditEvents(ctx context.Context, db *gorm.DB, typePrefix string, limit, offset int) ([]model.Event, error) {
	limit = ClampLimitFallback(limit)
	offset = ClampOffset(offset)
	q := db.WithContext(ctx).Model(&model.Event{})
	if typePrefix != "" {
		q = q.Where(`type LIKE ? ESCAPE '\'`, gormx.LikePrefix(typePrefix))
	} else {
		q = q.Where("type NOT IN ?", auditSessionFlowTypes)
	}
	var out []model.Event
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}

// LastEventAt 会话最近一条事件时间（无事件返回零值）。恢复扫描以事件静默判"编排已死"：
// 活跃编排即便长步骤期间无状态写入，reasoning/tool_call/执行进度事件也在持续产生。
// SQLite 聚合函数绕过驱动的时间转换，MAX(created_at) 以字符串返回——直接 Scan *time.Time
// 会 unsupported Scan（实弹 2026-09-10：恢复循环因此永远 continue 跳过，搁浅会话永不
// 回收）。Raw+Row 按 driver.Value 原样承接（PG=time.Time，SQLite glebarez=string），
// 双方言同构。
func LastEventAt(ctx context.Context, db *gorm.DB, sessionID string) (time.Time, error) {
	var last any
	err := db.WithContext(ctx).Raw(
		"SELECT MAX(created_at) FROM "+model.Event{}.TableName()+" WHERE session_id = ?",
		sessionID,
	).Row().Scan(&last)
	if err != nil || last == nil {
		return time.Time{}, err
	}
	switch v := last.(type) {
	case time.Time:
		return v, nil
	case string:
		return ParseEventTime(v)
	case []byte:
		return ParseEventTime(string(v))
	default:
		return time.Time{}, ekiterrors.Newf("LastEventAt: 未知的 MAX(created_at) 类型 %T", last)
	}
}

func ParseEventTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	// 多 layout 容错归一（oekit/pkg v0.37.0 timex.ParseFirst，first-match）：方言记录
	// 即优先序，无值/坏值统一 (零值, false)，包装留调用方。
	if t, ok := timex.ParseFirst(s,
		"2006-01-02 15:04:05.999999999-07:00", // GORM/glebarez 写入形如 2026-09-10 01:12:09.79612+08:00
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		time.RFC3339Nano,
	); ok {
		return t, nil
	}
	return time.Time{}, ekiterrors.Newf("LastEventAt: 无法解析事件时间 %q", s)
}

// ListEventsBetween 节点事件区间读取（LoopForge 节点日志面）：id ∈ [start,end] 且
// id>after 的前向分页。区间来自 bq_chain_node_result 的执行窗口快照（并行波次重叠
// 是拓扑事实）；start/end 为 0 视为无效区间由调用方先行拒绝。
func ListEventsBetween(ctx context.Context, db *gorm.DB, sessionID string, start, end, after uint64, limit int) ([]model.Event, error) {
	var out []model.Event
	limit = clampLimitDefault(limit, 500)
	err := db.WithContext(ctx).
		Where("session_id = ? AND id >= ? AND id <= ? AND id > ?", sessionID, start, end, after).
		Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}
