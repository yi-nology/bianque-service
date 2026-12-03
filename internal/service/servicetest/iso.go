// Package servicetest 是 service 各子包**测试专用**的公共夹具（隔离内存库等）。
//
// # 为什么单独成包
//
// 2026-10-20 拆包前，openIsoDB 这类夹具住在 service 根包的 _test.go 里，同包
// 测试都能用。拆成 21 个子包后，各子包测试若各自复制一份，就会出现「同一夹具
// 22 份拷贝，改一处漏 21 处」。故提取成包。
//
// # 关键约束：本包**不得 import 任何 service 子包**
//
// 子包测试 import 本包 → 本包若 import 该子包 → **测试二进制内成环**（Go 不
// 允许）。因此本包只依赖 repo/model/第三方（纯夹具层），这是它能安全被所有
// 子包测试共用的前提。
package servicetest

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenIsoDB 隔离内存库（每个用例独立；单连接 + WAL 免 flaky）。
func OpenIsoDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	// SessionRead 未读游标（批六四八）：summary 子查询会碰该表，夹具必须跟数据契约走
	//（批六四四 CaseStep 同款教训）。
	if err := db.AutoMigrate(&model.Session{}, &model.SessionShare{}, &model.SessionRead{}, &model.QuotaUsage{},
		&model.SessionInput{}, &model.ChainResume{},
		// CaseStep：批六四四起列表 summary 的 expert_slug 走 bq_case_step 关联子查询
		// （身份位数据契约的一部分）——夹具缺表会让 ListSummaries 直接 SQL 报错。
		&model.CaseStep{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}
