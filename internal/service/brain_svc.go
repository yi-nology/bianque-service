// 诊断大脑横向参照面 service（批次二百二十三，P2 参照系）：基线桶读写校验 +
// 会话直方图查询编排。解剖语义（事件→脑区映射）单源在前端 utils/brain.ts，
// 这里只做存储形状校验与聚合查询——分布的「意思」不进后端。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// BrainSvc 诊断大脑参照面（nil DB 场景只在直构测试出现，方法返回原始错误）。
type BrainSvc struct {
	db *gorm.DB
}

func NewBrainSvc(db *gorm.DB) *BrainSvc { return &BrainSvc{db: db} }

// distMaxLen 分布数组长度上限（现役 9 区；留余量防前端口径漂移打爆列）。
const distMaxLen = 64

// BaselineSample 单条基线样本（出参形态与 IDL BrainBaselineSample 对齐）。
type BaselineSample struct {
	SessionID string    `json:"session_id"`
	Dist      []int64   `json:"dist"`
	UpdatedAt time.Time `json:"updated_at"`
}

// GetBaselines 桶内样本升序（≤20）。dist 列解析失败的样本跳过不炸桶（脏行不挡面）。
func (s *BrainSvc) GetBaselines(ctx context.Context, target string) ([]BaselineSample, error) {
	rows, err := repo.ListBrainBaselines(ctx, s.db, target)
	if err != nil {
		return nil, err
	}
	out := make([]BaselineSample, 0, len(rows))
	for _, r := range rows {
		var dist []int64
		if err := json.Unmarshal([]byte(r.Dist), &dist); err != nil {
			continue
		}
		out = append(out, BaselineSample{SessionID: r.SessionID, Dist: dist, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// SaveBaseline 校验并 upsert 分布快照（dist 长度 1~64、值非负、target/session_id 非空）。
// 返回桶内当前样本数。
func (s *BrainSvc) SaveBaseline(ctx context.Context, target, sessionID string, dist []int64) (int64, error) {
	target = strings.TrimSpace(target)
	sessionID = strings.TrimSpace(sessionID)
	if target == "" || sessionID == "" {
		return 0, ekiterrors.NewBadRequestError("target 与 session_id 均必填")
	}
	if len(dist) == 0 || len(dist) > distMaxLen {
		return 0, ekiterrors.NewBadRequestError(fmt.Sprintf("dist 长度须在 1~%d", distMaxLen))
	}
	for _, v := range dist {
		if v < 0 {
			return 0, ekiterrors.NewBadRequestError("dist 计数须非负")
		}
	}
	return repo.UpsertBrainBaseline(ctx, s.db, target, sessionID, dist)
}

// SessionHistogram 单会话事件类型直方图（session_id 空=全局聚合口径）。
type SessionHistogram struct {
	SessionID string           `json:"session_id"`
	Counts    map[string]int64 `json:"counts"`
}

// CompareSessions 逐会话事件类型计数。ids 已由 handler 去重截断；零事件会话=
// 空 counts 行（与请求等长，前端按位对齐不报错）。
func (s *BrainSvc) CompareSessions(ctx context.Context, ids []string) ([]SessionHistogram, error) {
	hist, err := repo.EventHistogramForSessions(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	out := make([]SessionHistogram, 0, len(ids))
	for _, id := range ids {
		counts := make(map[string]int64)
		for _, r := range hist[id] {
			counts[r.Type] = r.Count
		}
		out = append(out, SessionHistogram{SessionID: id, Counts: counts})
	}
	return out, nil
}

// GlobalHistogram 全局事件类型计数（总览「科室脑区」聚合卡，时间窗下限）。
func (s *BrainSvc) GlobalHistogram(ctx context.Context, since time.Time) (map[string]int64, error) {
	rows, err := repo.EventHistogramSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.Type] = r.Count
	}
	return counts, nil
}
