// repo_efficiency.go -- 效能报表取数（M5-B，spec §7.2）。
//
// 口径：
//   - 会话行复用 ListUsageSessionsSince（按 created_at 窗口；status/耗时/token/cost 列）；
//   - 人工决策 = bq_approval 中 decided_at 落在窗口且 decided_by 非空、非 system_policy
//     （系统代批不计人工）。
//   - 治理报表是平台面：查询走 tenant.WithoutScope（admin 报表不被 creator 谓词收窄）。
package repo

import (
	"context"
	"time"

	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ApprovalDecisionRow 一条已决策审批（时间/决策人）。
type ApprovalDecisionRow struct {
	DecidedAt time.Time
	DecidedBy string
}

// ListApprovalDecisionsSince 窗口内已决策审批（decided_at >= since；按时间升序）。
func ListApprovalDecisionsSince(ctx context.Context, db *gorm.DB, since time.Time) ([]ApprovalDecisionRow, error) {
	var rows []ApprovalDecisionRow
	err := db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Approval{}).
		Select("decided_at, decided_by").
		Where("decided_at IS NOT NULL AND decided_at >= ? AND decided_by <> ''", since).
		Order("decided_at ASC").Find(&rows).Error
	return rows, err
}
