// repo_ticket_source.go — 工单取单源持久化（批次一百零二，G8 双向取单）。
package repo

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

var ErrTicketSourceNotFound = errors.New("工单取单源不存在")

func CreateTicketSource(ctx context.Context, db *gorm.DB, s *model.TicketSource) error {
	return db.WithContext(ctx).Create(s).Error
}

func GetTicketSource(ctx context.Context, db *gorm.DB, slug string) (*model.TicketSource, error) {
	var row model.TicketSource
	err := db.WithContext(ctx).Where(&model.TicketSource{Slug: slug}).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrTicketSourceNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func ListTicketSources(ctx context.Context, db *gorm.DB) ([]model.TicketSource, error) {
	var out []model.TicketSource
	err := db.WithContext(ctx).Order("id DESC").Find(&out).Error
	return out, err
}

func SaveTicketSource(ctx context.Context, db *gorm.DB, s *model.TicketSource) error {
	return db.WithContext(ctx).Save(s).Error
}

func DeleteTicketSource(ctx context.Context, db *gorm.DB, slug string) (bool, error) {
	res := db.WithContext(ctx).Where(&model.TicketSource{Slug: slug}).Delete(&model.TicketSource{})
	return res.RowsAffected > 0, res.Error
}

func EnabledTicketSources(ctx context.Context, db *gorm.DB) ([]model.TicketSource, error) {
	var out []model.TicketSource
	err := db.WithContext(ctx).Where(&model.TicketSource{Enabled: true}).Find(&out).Error
	return out, err
}

func TouchTicketSourcePoll(ctx context.Context, db *gorm.DB, slug string, at time.Time) error {
	return db.WithContext(ctx).Model(&model.TicketSource{}).Where(&model.TicketSource{Slug: slug}).
		Update("last_poll_at", at).Error
}

func CreateTicketLink(ctx context.Context, db *gorm.DB, l *model.TicketLink) error {
	return db.WithContext(ctx).Create(l).Error
}

// TicketLinkExists 该 issue 是否已建过链路（去重锚）。
func TicketLinkExists(ctx context.Context, db *gorm.DB, sourceSlug, issueKey string) (bool, error) {
	var cnt int64
	err := db.WithContext(ctx).Model(&model.TicketLink{}).
		Where(&model.TicketLink{SourceSlug: sourceSlug, IssueKey: issueKey}).Limit(1).Count(&cnt).Error
	return cnt > 0, err
}

// RunningTicketLinks 指定源下仍在途（running）的链路——回写 sweep 消费。
func RunningTicketLinks(ctx context.Context, db *gorm.DB, sourceSlug string) ([]model.TicketLink, error) {
	var out []model.TicketLink
	err := db.WithContext(ctx).Where(&model.TicketLink{SourceSlug: sourceSlug, Status: "running"}).
		Order("id ASC").Limit(50).Find(&out).Error
	return out, err
}

// SetTicketLinkStatus 链路状态推进（running→commented/failed）。
func SetTicketLinkStatus(ctx context.Context, db *gorm.DB, id uint64, status, errMsg string) error {
	return db.WithContext(ctx).Model(&model.TicketLink{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "error": errMsg, "updated_at": time.Now()}).Error
}
