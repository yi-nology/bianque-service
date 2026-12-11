// repo_accesslog 访问行为日志聚合数据访问（批量落库/查询/保留期清扫）。
package repo

import (
	"context"
	"time"

	"github.com/oekit/gormx"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// InsertAccessLogs 批量落库（异步 worker 的唯一写入口；空批 no-op）。
func InsertAccessLogs(ctx context.Context, db *gorm.DB, rows []model.AccessLog) error {
	if len(rows) == 0 {
		return nil
	}
	return db.WithContext(ctx).Create(&rows).Error
}

// AccessLogFilter 查询过滤（identity/ip 精确匹配，pathPrefix 前缀匹配，时间窗闭区间；
// 均零值=不过滤）。
type AccessLogFilter struct {
	Identity   string
	IP         string
	PathPrefix string
	From       time.Time
	To         time.Time
	Limit      int
	Offset     int
}

// ListAccessLogs 行为日志分页查询（新→旧；管理面 admin-only）。
func ListAccessLogs(ctx context.Context, db *gorm.DB, f AccessLogFilter) ([]model.AccessLog, error) {
	q := db.WithContext(ctx).Model(&model.AccessLog{})
	if !f.From.IsZero() {
		q = q.Where("ts >= ?", f.From)
	}
	if !f.To.IsZero() {
		q = q.Where("ts <= ?", f.To)
	}
	if f.Identity != "" {
		q = q.Where("identity = ?", f.Identity)
	}
	if f.IP != "" {
		q = q.Where("ip = ?", f.IP)
	}
	if f.PathPrefix != "" {
		q = q.Where(`path LIKE ? ESCAPE '\'`, gormx.LikePrefix(f.PathPrefix))
	}
	if f.Offset > 0 {
		q = q.Offset(f.Offset)
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	var out []model.AccessLog
	err := q.Order("id DESC").Limit(f.Limit).Find(&out).Error
	return out, err
}

// DeleteAccessLogsBefore 保留期清扫，返回删除行数。
func DeleteAccessLogsBefore(ctx context.Context, db *gorm.DB, t time.Time) (int64, error) {
	res := db.WithContext(ctx).Where("ts < ?", t).Delete(&model.AccessLog{})
	return res.RowsAffected, res.Error
}
