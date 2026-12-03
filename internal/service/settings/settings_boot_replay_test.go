package settings

// 启动重放 DB 覆盖层（实弹缺陷，2026-10-20）。
//
// # 缺陷形态
//
// DB 覆盖层（llm.pricing 定价 / 编排与环节超时）**落库不随进程重启消失**，而执行侧
// 在 boot 时只拿到**文件基座**。此前：
//
//   - 定价覆盖只在「保存」那一刻热更一次（settings_llm.go 的 applyPricing），
//     **重启即静默回落** → 成本恒 0 且无任何痕迹；
//   - 超时覆盖因 boot 序「先 ApplyGovernance 后 AttachRuntimeAppliers」被直接跳过
//     （推超时时闭包尚未装上），同样只在保存时生效。
//
// # 判据
//
// 同一 DB 上造两个设置服务实例（= 同一部署的两个进程）：进程 A 写覆盖层，进程 B
// （重启后的新实例，文件基座为空）装配执行侧闭包 → 必须拿到 **DB 生效值**。
//
// 另钉两条边界：
//   - **顺序无关**：先 ApplyGovernance 再装闭包（旧 boot 序）也要重放到位；
//   - **精确时长**：文件基座是非整分钟时长时，推执行侧的值必须是精确值——
//     截断成整分钟会把「30s 上限」翻成「关闭」（0=关闭）。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// sharedSettingsDB 内存库（进程 A/B 共用，模拟「重启后同一份落库数据」）。
func sharedSettingsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// svcOverDB 在给定 DB 上造设置服务（文件基座由 mutate 决定）。
func svcOverDB(t *testing.T, db *gorm.DB, mutate func(*conf.Config)) *SettingsSvc {
	t.Helper()
	key, err := credentials.LoadMasterKey(strings.Repeat("ef", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &conf.Config{}
	if mutate != nil {
		mutate(cfg)
	}
	return NewSettingsSvc(db, cfg, key)
}

// 进程 A 写定价覆盖层（与设置页保存同键同面）。
func writePricingOverride(t *testing.T, db *gorm.DB, pm map[string]ModelPrice) {
	t.Helper()
	buf, err := json.Marshal(pm)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.PutSetting(context.Background(), db, settingKeyPricing, string(buf)); err != nil {
		t.Fatal(err)
	}
}

// 重启后必须把 DB 生效的定价与超时重放到执行侧。
func TestBootReplayRuntimeOverrides(t *testing.T) {
	ctx := context.Background()
	db := sharedSettingsDB(t)

	// ── 进程 A：设置页写覆盖层（定价 + 超时）──
	writePricingOverride(t, db, map[string]ModelPrice{
		"mimo-v2.5-pro": {InputPerM: 1.5, OutputPerM: 6},
	})
	svcA := svcOverDB(t, db, nil)
	if _, err := svcA.UpdateGovernance(ctx, UpdateGovReq{
		SessionTimeoutMinutes: pi(42),
		StepTimeoutSeconds:    pi(900),
	}); err != nil {
		t.Fatal(err)
	}

	// ── 进程 B：重启后的新实例（文件基座为空）——装配执行侧闭包 ──
	svcB := svcOverDB(t, db, nil)
	var gotPricing map[string]ModelPrice
	var gotSession, gotStep time.Duration
	svcB.AttachRuntimeAppliers(ctx,
		func(pm map[string]ModelPrice) { gotPricing = pm },
		func(session, step time.Duration) { gotSession, gotStep = session, step })

	if gotPricing == nil {
		t.Fatal("重启后定价覆盖未重放：执行侧闭包从未收到 DB 生效定价（成本将静默记 0）")
	}
	if p, ok := gotPricing["mimo-v2.5-pro"]; !ok || p.InputPerM != 1.5 || p.OutputPerM != 6 {
		t.Fatalf("重放定价异常: %+v", gotPricing)
	}
	if gotSession != 42*time.Minute || gotStep != 900*time.Second {
		t.Fatalf("重放超时异常: session=%v step=%v", gotSession, gotStep)
	}
}

// 顺序无关：先 ApplyGovernance 再装闭包（旧 boot 序）也必须重放到位。
// （旧 boot 序正是缺陷现场：推超时时闭包未装=推了个空。）
func TestBootReplayRuntimeOverridesOrderIndependent(t *testing.T) {
	ctx := context.Background()
	db := sharedSettingsDB(t)

	writePricingOverride(t, db, map[string]ModelPrice{
		"mimo-v2.5-pro": {InputPerM: 2, OutputPerM: 8},
	})

	svc := svcOverDB(t, db, nil)
	// 旧序：先推治理（此时闭包未装），再装闭包。
	svc.ApplyGovernance(ctx)
	var gotPricing map[string]ModelPrice
	svc.AttachRuntimeAppliers(ctx,
		func(pm map[string]ModelPrice) { gotPricing = pm },
		func(session, step time.Duration) {})

	if gotPricing == nil {
		t.Fatal("旧 boot 序（先推后装）下定价覆盖未重放")
	}
	if p, ok := gotPricing["mimo-v2.5-pro"]; !ok || p.InputPerM != 2 {
		t.Fatalf("重放定价异常: %+v", gotPricing)
	}
}

// 精确时长：文件基座是非整分钟时长时，推执行侧必须是精确值。
// 截断成整分钟会把「90s 上限」变成「60s」，把「30s 上限」变成「0=关闭」。
//
// 两条路径都要钉：boot 重放（AttachRuntimeAppliers）与 reload 重放（ApplyGovernance
// → applyGov）——后者此前推的是**整分钟视图**，是截断的实际来源。
func TestBootReplayTimeoutsKeepExactBaseDuration(t *testing.T) {
	ctx := context.Background()
	db := sharedSettingsDB(t)

	svc := svcOverDB(t, db, func(c *conf.Config) {
		c.Scheduler.SessionTimeout = conf.Duration(90 * time.Second)
		c.Scheduler.StepTimeout = conf.Duration(30 * time.Second)
	})
	var gotSession, gotStep time.Duration
	svc.AttachRuntimeAppliers(ctx,
		func(pm map[string]ModelPrice) {},
		func(session, step time.Duration) { gotSession, gotStep = session, step })

	if gotSession != 90*time.Second {
		t.Fatalf("boot 重放：会话墙钟被截断: 期望 90s，实际 %v", gotSession)
	}
	if gotStep != 30*time.Second {
		t.Fatalf("boot 重放：环节上限被截断: 期望 30s，实际 %v", gotStep)
	}

	// reload 路径（治理重放）：同样必须是精确值。
	svc.ApplyGovernance(ctx)
	if gotSession != 90*time.Second {
		t.Fatalf("reload 重放：会话墙钟被截断: 期望 90s，实际 %v", gotSession)
	}
	if gotStep != 30*time.Second {
		t.Fatalf("reload 重放：环节上限被截断: 期望 30s，实际 %v", gotStep)
	}
}
