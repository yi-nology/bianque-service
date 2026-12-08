package repo

// tenant_scope_test.go —— creator 隔离契约（批733）：谓词注入 / WithoutScope /
// default 桶 / Create 回填 / 迁移 0006 rename / 强制面普查。
//
// 夹具挂 EnableCreatorScope（真实回调），判据打在**注入后的行为**上，不是
// 「手挂过滤还对不对」。

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// tenantFixture 内存库 + 全量建表 + creator 谓词回调（Migrate 幂等：新库 0006 探测
// creator 列已存在即跳过，顺带钉死 0006 的 fresh 路径）。
func tenantFixture(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ctx := context.Background()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	EnableCreatorScope(db)
	return db, ctx
}

// TestApprovalTenantContract 审批单隔离三面：用户只见己单 / WithoutScope 全量 /
// 裸 ctx=default 桶。详细分档判据见 TestListAndCountApprovalsSameFilters
// （repo_approval_test.go，同一夹具），这里钉**跨用户 Update 的强制面**：
// 用户 ctx 下按他方单 ID 走 Update 必须零行（防「知道 approval_id 即可改他单」）。
func TestApprovalTenantContract(t *testing.T) {
	db, base := tenantFixture(t)
	aliceCtx := tenant.NewContext(base, "alice")
	bobCtx := tenant.NewContext(base, "bob")
	a := seedApproval(t, bobCtx, db, "ap-x", "s1", "bob", model.ApprovalPending, time.Now().Add(time.Hour))

	// alice 越权改 bob 的单：谓词拦下（creator=alice AND approval_id=ap-x 零命中）
	res := db.WithContext(aliceCtx).Model(&model.Approval{}).
		Where("approval_id = ?", a.ApprovalID).Update("status", model.ApprovalApproved)
	if err := res.Error; err != nil {
		t.Fatal(err)
	}
	if res.RowsAffected != 0 {
		t.Fatalf("alice 不得改动 bob 的审批单（越权 %d 行）", res.RowsAffected)
	}

	// bob 改自己的单：放行
	res = db.WithContext(bobCtx).Model(&model.Approval{}).
		Where("approval_id = ?", a.ApprovalID).Update("decision_note", "ok")
	if err := res.Error; err != nil {
		t.Fatal(err)
	}
	if res.RowsAffected != 1 {
		t.Fatalf("属主更新应命中 1 行: %d", res.RowsAffected)
	}

	// WithoutScope 后台治理：可跨用户改（显式逃生门语义）
	res = db.WithContext(tenant.WithoutScope(base)).Model(&model.Approval{}).
		Where("approval_id = ?", a.ApprovalID).Update("decision_note", "swept")
	if err := res.Error; err != nil {
		t.Fatal(err)
	}
	if res.RowsAffected != 1 {
		t.Fatalf("WithoutScope 应命中 1 行: %d", res.RowsAffected)
	}
}

// TestSessionTenantContract 会话域四钉：隔离读取 / 越权 Update 拦截 / Create 回填 /
// 显式写入优先（机器身份路径依赖后者）。
func TestSessionTenantContract(t *testing.T) {
	db, base := tenantFixture(t)
	aliceCtx := tenant.NewContext(base, "alice")
	bobCtx := tenant.NewContext(base, "bob")

	mk := func(ctx context.Context, creator, sid string) {
		t.Helper()
		s := &model.Session{SessionID: sid, CaseID: "c-" + sid, Status: "running", Creator: creator}
		if err := db.WithContext(ctx).Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk(aliceCtx, "alice", "sess-a")
	mk(bobCtx, "bob", "sess-b")

	// 隔离读取：alice 只见己行
	var mine []model.Session
	if err := db.WithContext(aliceCtx).Find(&mine).Error; err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].SessionID != "sess-a" {
		t.Fatalf("alice 应只见 sess-a: %d", len(mine))
	}

	// 越权 Update 拦截（非 by-ID 写：无谓词会命中他方行）
	res := db.WithContext(aliceCtx).Model(&model.Session{}).
		Where("session_id = ?", "sess-b").Update("title", "hijack")
	if err := res.Error; err != nil {
		t.Fatal(err)
	}
	if res.RowsAffected != 0 {
		t.Fatalf("alice 不得改 bob 的会话（越权 %d 行）", res.RowsAffected)
	}

	// Create 回填：Creator 零值 → ctx 身份回填；显式写入优先（机器身份路径）
	auto := &model.Session{SessionID: "sess-auto", CaseID: "c-auto", Status: "running"}
	if err := db.WithContext(aliceCtx).Create(auto).Error; err != nil {
		t.Fatal(err)
	}
	if auto.Creator != "alice" {
		t.Fatalf("零值 Creator 应回填 ctx 身份: %q", auto.Creator)
	}
	machine := &model.Session{SessionID: "sess-machine", CaseID: "c-m", Status: "running", Creator: "automation:xyz"}
	if err := db.WithContext(aliceCtx).Create(machine).Error; err != nil {
		t.Fatal(err)
	}
	if machine.Creator != "automation:xyz" {
		t.Fatalf("显式机器身份不得被覆盖: %q", machine.Creator)
	}

	// WithoutScope 后台面见全部
	var all []model.Session
	if err := db.WithContext(tenant.WithoutScope(base)).Find(&all).Error; err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("WithoutScope 应见 4 行: %d", len(all))
	}
}

// TestMigration0006Rename 存量库 rename 路径：手工造 created_by 形态的表 → Up 改名
// 且数据保留 → Down 反向恢复（二进制回滚安全）。幂等：Up 连跑两次无害。
func TestMigration0006Rename(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ctx := context.Background()
	for _, tbl := range []string{
		"bq_approval", "bq_session_share", "bq_artifact", "bq_eval_set", "bq_eval_run", "bq_automation",
	} {
		if err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY AUTOINCREMENT, created_by TEXT)").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO bq_approval (id, created_by) VALUES (1, 'alice')`).Error; err != nil {
		t.Fatal(err)
	}

	if err := unifyCreatedByToCreator(ctx, db); err != nil {
		t.Fatalf("Up: %v", err)
	}
	if err := unifyCreatedByToCreator(ctx, db); err != nil {
		t.Fatalf("Up 幂等重跑: %v", err)
	}
	var v string
	if err := db.Raw(`SELECT creator FROM bq_approval WHERE id = 1`).Scan(&v).Error; err != nil {
		t.Fatalf("creator 列应存在且数据保留: %v", err)
	}
	if v != "alice" {
		t.Fatalf("数据应保留: %q", v)
	}

	if err := splitCreatorToCreatedBy(ctx, db); err != nil {
		t.Fatalf("Down: %v", err)
	}
	if err := db.Raw(`SELECT created_by FROM bq_approval WHERE id = 1`).Scan(&v).Error; err != nil {
		t.Fatalf("Down 应恢复 created_by: %v", err)
	}
}

// TestMigration0006DualColumnConverge 双列中间态收敛（rev48 首滚实弹形态）：
// AutoMigrate 先加空 creator 列 + created_by 带数据 ⇒ Up 必须收敛成单 creator 列
// 且数据完整（rev48 二滚的解锁路径）。creator 已有值（半程重入）不覆盖。
func TestMigration0006DualColumnConverge(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	ctx := context.Background()
	for _, tbl := range []string{
		"bq_approval", "bq_session_share", "bq_artifact", "bq_eval_set", "bq_eval_run", "bq_automation",
	} {
		if err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY AUTOINCREMENT, created_by TEXT, creator TEXT)").Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO bq_approval (id, created_by, creator) VALUES (1, 'alice', NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO bq_approval (id, created_by, creator) VALUES (2, 'bob', 'half-done')`).Error; err != nil {
		t.Fatal(err)
	}

	if err := unifyCreatedByToCreator(ctx, db); err != nil {
		t.Fatalf("Up 收敛: %v", err)
	}
	var nOld int
	if err := db.Raw(`SELECT count(*) FROM pragma_table_info('bq_approval') WHERE name = 'created_by'`).Scan(&nOld).Error; err != nil {
		t.Fatal(err)
	}
	if nOld != 0 {
		t.Fatalf("收敛后旧列应已删除，实得 %d", nOld)
	}
	var got []string
	if err := db.Raw(`SELECT creator FROM bq_approval ORDER BY id`).Scan(&got).Error; err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "alice" || got[1] != "half-done" {
		t.Fatalf("数据应补齐且半程值不覆盖: %v", got)
	}
}

// TestCrossUserByIDRead404 跨用户 by-ID 读=404「不存在」（批735 实测语义钉）：
// 谓词罩 by-ID 面 ⇒ 他人会话对查询者不可见且不泄露存在性（防枚举）；属主 200。
// admin（WithoutScope）可见。防止未来「守卫面豁免 by-ID」的重构悄悄改掉此语义。
func TestCrossUserByIDRead404(t *testing.T) {
	db, base := tenantFixture(t)
	aliceCtx := tenant.NewContext(base, "alice")
	bobCtx := tenant.NewContext(base, "bob")
	sess := map[string]string{"sess-a": "alice", "sess-b": "bob"}
	for sid, creator := range sess {
		s := &model.Session{SessionID: sid, CaseID: "c-" + sid, Status: "running",
			Creator: creator}
		if err := db.WithContext(tenant.NewContext(base, s.Creator)).Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	var got model.Session
	err := db.WithContext(bobCtx).Where("session_id = ?", "sess-a").First(&got).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("bob 读 alice 会话应 NotFound，实得 %v", err)
	}
	if err := db.WithContext(aliceCtx).Where("session_id = ?", "sess-a").First(&got).Error; err != nil {
		t.Fatalf("属主读应命中: %v", err)
	}
	if err := db.WithContext(tenant.WithoutScope(base)).Where("session_id = ?", "sess-a").First(&got).Error; err != nil {
		t.Fatalf("admin 面读应命中: %v", err)
	}
}

// TestCreatorScopeCensus 强制面普查：遍历 migrateModels 全清单，每个「带 creator 列」
// 的模型必须在受罩清单；每个「显式排除」模型必须仍带 created_by 原名且不在受罩清单。
// 新增模型带 creator 列而未分类 = 红（防静默隔离缺口）。
func TestCreatorScopeCensus(t *testing.T) {
	enforced := map[string]bool{
		// native creator 列
		"Session": true, "Feedback": true, "ArtifactVersion": true,
		"Attachment": true, "Credential": true, "ImBinding": true,
		// 迁移 0006 rename 后归入
		"Approval": true, "SessionShare": true, "Artifact": true,
		"EvalSet": true, "EvalRun": true, "Automation": true,
		// M1b：需求域（creator 隔离自动罩；ShapeOwnerOrTeam 读面形状）
		"Requirement": true,
		// 0.23：项目空间（creator 隔离自动罩；团队共享面走 WithoutScope+手挂 OR）
		"Project": true,
	}
	excluded := map[string]bool{
		"MemoryAtom": true, "MemoryAlias": true, // CreatedBy=枚举 provenance，永不进谓词
		"Team": true, "InviteCode": true, "AlertRoute": true,
		"ChainTemplate": true, // admin/目录型，service 守卫管辖
		"TicketSource":  true, // 机器 ticket:<slug> 行
		"Runner":        true, // M3-A 执行机器=目录型共享登记面（admin 守卫），created_by 仅审计
		"ChainRevision": true, // M4-A 链修订=目录型历史面（随链可见性守卫），created_by 仅审计
		"RSITask":       true, // M5-C1 改进任务=admin 治理目录面，created_by 仅审计
	}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	cache := &sync.Map{}
	for _, m := range migrateModels() {
		s, err := schema.Parse(m, cache, db.NamingStrategy)
		if err != nil {
			t.Fatalf("schema parse: %v", err)
		}
		name := s.ModelType.Name()
		hasCreator := s.LookUpField("creator") != nil
		hasCreatedBy := s.LookUpField("created_by") != nil
		switch {
		case hasCreator && !enforced[name]:
			t.Errorf("%s 带 creator 列但未登记受罩清单（新表须显式分类）", name)
		case !hasCreator && enforced[name]:
			t.Errorf("%s 登记在受罩清单但没有 creator 列（清单漂移）", name)
		case excluded[name]:
			if !hasCreatedBy {
				t.Errorf("%s 是排除面，应保留 created_by 原名", name)
			}
			if hasCreator {
				t.Errorf("%s 排除面不应带 creator 列", name)
			}
		case hasCreatedBy && !excluded[name]:
			t.Errorf("%s 带 created_by 列但未登记排除清单（新表须显式分类）", name)
		}
	}
	if len(enforced) != 14 {
		t.Fatalf("受罩清单应为 14 表: %d", len(enforced))
	}
	if len(excluded) != 10 {
		t.Fatalf("排除清单应为 10 表: %d", len(excluded))
	}
}
