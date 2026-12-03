// Runner 服务单测（M3-A）：登记/令牌一次性/心跳在线态/自动分配优先级与容量/
// 离线剔除/权限守卫。
package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func fixture(t *testing.T) (*RunnerSvc, *gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Runner{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewRunnerSvc(db), db, context.Background()
}

func admin() identity.Viewer  { return identity.Viewer{Identity: "admin", Role: "admin"} }
func normal() identity.Viewer { return identity.Viewer{Identity: "alice", Role: "user"} }

func TestCreateTokenOnceAndHidden(t *testing.T) {
	svc, db, ctx := fixture(t)
	v, token, err := svc.Create(ctx, admin(), CreateInput{Name: "runner-a", ConcurrencyLimit: 2, AutoAssign: true})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(token) != 64 {
		t.Fatalf("token len=%d want 64 hex", len(token))
	}
	if v.Runner.TokenHash == "" || v.Runner.TokenHash == token {
		t.Fatalf("库内应存 sha256 而非明文: %q", v.Runner.TokenHash)
	}
	if v.Runner.Kind != model.RunnerKindPlatform || !v.Runner.Enabled {
		t.Fatalf("缺省=platform+enabled: %+v", v.Runner)
	}
	if v.Online {
		t.Fatal("未心跳不应在线")
	}
	var row model.Runner
	if err := db.First(&row).Error; err != nil || row.TokenHash != v.Runner.TokenHash {
		t.Fatalf("落库令牌哈希不一致: %v", err)
	}
}

func TestGuardAdminOnly(t *testing.T) {
	svc, _, ctx := fixture(t)
	if _, _, err := svc.Create(ctx, normal(), CreateInput{Name: "x"}); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 建机应 403: %v", err)
	}
	if _, err := svc.List(ctx, normal()); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 列表应 403: %v", err)
	}
	v, token, _ := svc.Create(ctx, admin(), CreateInput{Name: "r1"})
	if _, err := svc.Heartbeat(ctx, token, 0); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	off := false
	if _, err := svc.Update(ctx, v.Runner.ID, normal(), UpdateInput{Enabled: &off}); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 改机应 403: %v", err)
	}
	if err := svc.Delete(ctx, v.Runner.ID, normal()); err == nil || !strings.Contains(err.Error(), "仅管理员") {
		t.Fatalf("非 admin 删机应 403: %v", err)
	}
}

func TestHeartbeatOnlineAndAuth(t *testing.T) {
	svc, db, ctx := fixture(t)
	v, token, _ := svc.Create(ctx, admin(), CreateInput{Name: "r1"})
	hb, err := svc.Heartbeat(ctx, token, 3)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if !hb.Online || hb.Runner.LoadRunning != 3 || hb.LastSeenAtString == "" {
		t.Fatalf("心跳后应在线且负载=3: %+v", hb)
	}
	if _, err := svc.Heartbeat(ctx, "deadbeef", 0); err == nil || !strings.Contains(err.Error(), "令牌无效") {
		t.Fatalf("错令牌应 401: %v", err)
	}
	// 超时离线（DB 时间戳派生）
	if err := db.Model(&model.Runner{}).Where("id = ?", v.Runner.ID).
		Update("last_seen_at", time.Now().Add(-model.RunnerOfflineAfter-time.Second)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}
	rows, _ := svc.List(ctx, admin())
	if len(rows) != 1 || rows[0].Online {
		t.Fatalf("超时后应离线: %+v", rows)
	}
	// 停用后心跳 403
	if _, err := svc.Update(ctx, v.Runner.ID, admin(), UpdateInput{Enabled: boolPtr(false)}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := svc.Heartbeat(ctx, token, 0); err == nil || !strings.Contains(err.Error(), "停用") {
		t.Fatalf("停用机心跳应 403: %v", err)
	}
}

func TestPickPriorityCapacityOffline(t *testing.T) {
	svc, db, ctx := fixture(t)
	// 无候选 → nil（调用方回落本机）
	if got, err := svc.PickForRun(ctx); err != nil || got != nil {
		t.Fatalf("空池应 nil: %v %v", got, err)
	}
	proj, pToken, _ := svc.Create(ctx, admin(), CreateInput{Name: "project-1", Kind: model.RunnerKindProject, TeamID: "t1", ConcurrencyLimit: 4, AutoAssign: true})
	plat, plToken, _ := svc.Create(ctx, admin(), CreateInput{Name: "platform-1", ConcurrencyLimit: 0, AutoAssign: true})
	pers := mustCreate(t, svc, ctx, CreateInput{Name: "personal-1", Kind: model.RunnerKindPersonal, Owner: "alice", AutoAssign: true})
	// 全部心跳上线
	for _, tok := range []string{pToken, plToken, pers.token} {
		if _, err := svc.Heartbeat(ctx, tok, 0); err != nil {
			t.Fatalf("heartbeat: %v", err)
		}
	}
	got, err := svc.PickForRun(ctx)
	if err != nil || got == nil || got.ID != proj.Runner.ID {
		t.Fatalf("应优先 project: %+v err=%v", got, err)
	}
	// project 满载 → platform
	if _, err := svc.Heartbeat(ctx, pToken, 4); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	got, _ = svc.PickForRun(ctx)
	if got == nil || got.ID != plat.Runner.ID {
		t.Fatalf("project 满载应回退 platform: %+v", got)
	}
	// platform 停用 → personal
	if _, err := svc.Update(ctx, plat.Runner.ID, admin(), UpdateInput{Enabled: boolPtr(false)}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	got, _ = svc.PickForRun(ctx)
	if got == nil || got.ID != pers.id {
		t.Fatalf("platform 停用应回退 personal: %+v", got)
	}
	// 全离线 → nil
	if err := db.Model(&model.Runner{}).Where("1 = 1").
		Update("last_seen_at", time.Now().Add(-model.RunnerOfflineAfter-time.Second)).Error; err != nil {
		t.Fatalf("backdate: %v", err)
	}
	if got, _ = svc.PickForRun(ctx); got != nil {
		t.Fatalf("全离线应 nil: %+v", got)
	}
}

func TestDeleteAndUpdateValidation(t *testing.T) {
	svc, _, ctx := fixture(t)
	v, token, _ := svc.Create(ctx, admin(), CreateInput{Name: "r1"})
	if _, err := svc.Update(ctx, v.Runner.ID, admin(), UpdateInput{ConcurrencyLimit: intPtr(-1)}); err == nil {
		t.Fatal("负并发上限应 400")
	}
	if _, err := svc.Update(ctx, v.Runner.ID, admin(), UpdateInput{Name: strPtr("r1-renamed")}); err != nil {
		t.Fatalf("改名: %v", err)
	}
	if err := svc.Delete(ctx, v.Runner.ID, admin()); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Heartbeat(ctx, token, 0); err == nil || !strings.Contains(err.Error(), "令牌无效") {
		t.Fatalf("删除后心跳应 401: %v", err)
	}
}

// ── 小工具 ──

type created struct {
	id    uint64
	token string
}

func mustCreate(t *testing.T, svc *RunnerSvc, ctx context.Context, in CreateInput) created {
	t.Helper()
	v, tok, err := svc.Create(ctx, admin(), in)
	if err != nil {
		t.Fatalf("create %s: %v", in.Name, err)
	}
	return created{id: v.Runner.ID, token: tok}
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func boolPtr(b bool) *bool    { return &b }
