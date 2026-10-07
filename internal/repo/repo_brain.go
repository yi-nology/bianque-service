// 诊断大脑横向参照面 repo（批次二百二十三，P2 参照系）：基线桶 upsert/裁剪/读取 +
// 事件类型直方图（同类失败对比/总览脑区聚合共用）。脑区映射语义单源在前端
// utils/brain.ts——这里只存取与 GROUP BY，不做解剖判断。
package repo

import (
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// BrainBaselineCap 每桶保留最近样本数（与前端 BASELINE_CAP 同值——两处是同一语义
// 的两端：前端本地桶、服务端共享桶）。
const BrainBaselineCap = 20

// UpsertBrainBaseline 按 (target, session_id) 键 upsert 分布快照，随后把桶裁回
// 最近 BrainBaselineCap 条（超出按 updated_at 淘汰最旧）。返回桶内当前样本数。
func UpsertBrainBaseline(ctx context.Context, db *gorm.DB, target, sessionID string, dist []int64) (int64, error) {
	raw, err := json.Marshal(dist)
	if err != nil {
		return 0, err
	}
	row := model.BrainBaseline{Target: target, SessionID: sessionID, Dist: string(raw)}
	if err := db.WithContext(ctx).Where("target = ? AND session_id = ?", target, sessionID).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "target"}, {Name: "session_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"dist", "updated_at"}),
		}).Create(&row).Error; err != nil {
		return 0, err
	}
	// 裁剪：保留该 target 最近 N 条。子查询取第 N 新的 updated_at 作水位，删更旧者
	//（同刻并发写最坏多留几条，下轮写入再收敛——非精确线但单调不涨）。
	var cutoff model.BrainBaseline
	if err := db.WithContext(ctx).Where("target = ?", target).
		Order("updated_at DESC").Offset(BrainBaselineCap - 1).First(&cutoff).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return countBrainBaselines(ctx, db, target)
		}
		return 0, err
	}
	if err := db.WithContext(ctx).Where("target = ? AND updated_at < ?", target, cutoff.UpdatedAt).
		Delete(&model.BrainBaseline{}).Error; err != nil {
		return 0, err
	}
	return countBrainBaselines(ctx, db, target)
}

func countBrainBaselines(ctx context.Context, db *gorm.DB, target string) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.BrainBaseline{}).Where("target = ?", target).Count(&n).Error
	return n, err
}

// ListBrainBaselines 桶内样本按 updated_at 升序（≤BrainBaselineCap 条）。
func ListBrainBaselines(ctx context.Context, db *gorm.DB, target string) ([]model.BrainBaseline, error) {
	var out []model.BrainBaseline
	// Model 必挂：无 Model 时 Order/Limit 会在 clause 构建期立即 Parse(nil) 报
	// unsupported data type（gorm 1.31 实测；无排序链则延迟到 Dest 解析没事）
	err := db.WithContext(ctx).Model(&model.BrainBaseline{}).Where("target = ?", target).
		Order("updated_at ASC").Limit(BrainBaselineCap).Scan(&out).Error
	return out, err
}

// EventTypeCount 单类型计数行（直方图 GROUP BY 投影）。
type EventTypeCount struct {
	Type  string `json:"type"`
	Count int64  `json:"count"`
}

// EventHistogramForSessions 逐会话事件类型计数（同类失败对比）。sessionIDs 为空
// 返回空；单会话零事件=不出行（消费端按缺省空 counts 处理）。
func EventHistogramForSessions(ctx context.Context, db *gorm.DB, sessionIDs []string) (map[string][]EventTypeCount, error) {
	out := make(map[string][]EventTypeCount, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		SessionID string `json:"session_id"`
		Type      string `json:"type"`
		N         int64  `json:"n"`
	}
	err := db.WithContext(ctx).Model(&model.Event{}).
		Where("session_id IN ?", sessionIDs).
		Select("session_id", "type", "COUNT(*) as n").
		Group("session_id, type").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.SessionID] = append(out[r.SessionID], EventTypeCount{Type: r.Type, Count: r.N})
	}
	return out, nil
}

// EventHistogramSince 全局事件类型计数（总览「科室脑区」聚合卡；时间窗下限）。
func EventHistogramSince(ctx context.Context, db *gorm.DB, since time.Time) ([]EventTypeCount, error) {
	var out []EventTypeCount
	err := db.WithContext(ctx).Model(&model.Event{}).
		Where("created_at >= ?", since).
		Select("type", "COUNT(*) as count").
		Group("type").
		Scan(&out).Error
	return out, err
}
