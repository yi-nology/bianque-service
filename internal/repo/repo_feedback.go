// 诊断质量反馈数据访问（批次四十七，bq_feedback）：创建 + 管理列表 + 治理（0.11.0）。
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// ErrFeedbackNotFound 反馈不存在（handler 映射 404）。
var ErrFeedbackNotFound = errors.New("feedback not found")

// ErrFeedbackStatusInvalid 治理态不在闭集（handler 映射 400；不能落 500）。
var ErrFeedbackStatusInvalid = errors.New("feedback status invalid")

// feedbackStatuses 治理态闭集（与 IDL/前端同源；空=open 兼容存量行）。
var feedbackStatuses = map[string]bool{"open": true, "resolved": true, "dismissed": true}

// CreateFeedback 插入反馈（status 缺省 open）。
func CreateFeedback(ctx context.Context, db *gorm.DB, f *model.Feedback) error {
	if f.Status == "" {
		f.Status = "open"
	}
	return db.WithContext(ctx).Create(f).Error
}

// ListFeedback 管理列表（新→旧；limit 钳制语义同审批列表；status 空=全部）。
// status=snoozed 为派生过滤（status=open 且 snooze_until 在未来）；open 反向排除稍后行。
func ListFeedback(ctx context.Context, db *gorm.DB, limit int, status string) ([]model.Feedback, error) {
	limit = ClampLimitFallback(limit)
	now := time.Now()
	q := db.WithContext(ctx).Model(&model.Feedback{})
	switch status {
	case "":
	case "open":
		// 存量行 status 列为空串，语义等同 open；稍后行不算待处理。
		q = q.Where("(status = ? OR status = '') AND (snooze_until IS NULL OR snooze_until <= ?)", "open", now)
	case "snoozed":
		q = q.Where("(status = ? OR status = '') AND snooze_until IS NOT NULL AND snooze_until > ?", "open", now)
	default:
		if !feedbackStatuses[status] {
			return nil, fmt.Errorf("%w: %q", ErrFeedbackStatusInvalid, status)
		}
		q = q.Where("status = ?", status)
	}
	var out []model.Feedback
	err := q.Order("id DESC").Limit(limit).Find(&out).Error
	return out, err
}

// TriageFeedback 治理更新（status/assignee/note 全量替换；空串=清空）。
// snoozeHours>0 且 status=open → 稍后到 now+N 小时；否则清空稍后（resolved/dismissed 必清）。
func TriageFeedback(ctx context.Context, db *gorm.DB, id uint64, status, assignee, note string, snoozeHours int) (*model.Feedback, error) {
	if !feedbackStatuses[status] {
		return nil, fmt.Errorf("%w: %q", ErrFeedbackStatusInvalid, status)
	}
	var snooze *time.Time
	if status == "open" && snoozeHours > 0 {
		t := time.Now().Add(time.Duration(snoozeHours) * time.Hour)
		snooze = &t
	}
	res := db.WithContext(ctx).Model(&model.Feedback{}).Where("id = ?", id).Updates(map[string]any{
		"status": status, "assignee": assignee, "triage_note": note,
		"snooze_until": snooze, "updated_at": time.Now(),
	})
	if res.Error != nil {
		return nil, res.Error
	}
	var out model.Feedback
	if err := db.WithContext(ctx).First(&out, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFeedbackNotFound
		}
		return nil, err
	}
	return &out, nil
}

// ── 会话任务清单跨副本存储（批次四十九）──

// GetSessionTodoRow 取会话任务清单行；无行返回 (nil, nil)。
func GetSessionTodoRow(ctx context.Context, db *gorm.DB, sessionID string) (*model.SessionTodo, error) {
	return firstOrNil[model.SessionTodo](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("session_id = ?", sessionID)
	})
}

// SaveSessionTodoRow 保存任务清单行（upsert）。
func SaveSessionTodoRow(ctx context.Context, db *gorm.DB, row *model.SessionTodo) error {
	return db.WithContext(ctx).Save(row).Error
}

// ── 会话同类授权（批次五十一）──

// CreateSessionGrant 写会话同类授权（同会话同 grant_key 唯一，重复授予幂等保留首任
// 操作者——命中唯一索引时查回既有行静默成功：决策已落库的路径上授权写失败会把
// 已放行的审批回滚成 500，审查 P1-4）。
func CreateSessionGrant(ctx context.Context, db *gorm.DB, g *model.SessionGrant) error {
	if err := db.WithContext(ctx).Create(g).Error; err != nil {
		if exist, gerr := GetSessionGrant(ctx, db, g.SessionID, g.GrantKey); gerr == nil && exist != nil {
			return nil // 幂等命中首任
		}
		return err
	}
	return nil
}

// GetSessionGrant 取会话同类授权；无 → (nil, nil)。
func GetSessionGrant(ctx context.Context, db *gorm.DB, sessionID, grantKey string) (*model.SessionGrant, error) {
	return firstOrNil[model.SessionGrant](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("session_id = ? AND grant_key = ?", sessionID, grantKey)
	})
}
