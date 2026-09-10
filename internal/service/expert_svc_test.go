package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// svcFor 内存库 + 真实 seed 快照的 ExpertSvc 测试装配（Loader 正确性已在 agents 包测过）。
func svcFor(t *testing.T) (*ExpertSvc, *agents.SnapshotStore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ExpertToggle{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	seedDir, err := filepath.Abs(filepath.Join("..", "agents", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	reg, tbl, metas, _, err := agents.LoadExperts(os.DirFS(seedDir), 8)
	if err != nil {
		t.Fatalf("seed 加载: %v", err)
	}
	store := &agents.SnapshotStore{}
	store.Store(&agents.Snapshot{Reg: reg, Table: tbl, Metas: metas})
	return NewExpertSvc(db, nil, store, seedDir, 8), store
}

func TestSetEnabledPersistsAndSwaps(t *testing.T) {
	svc, store := svcFor(t)
	rebuilt := 0
	svc.SetRebuild(func(*agents.Snapshot) error { rebuilt++; return nil })

	if err := svc.SetEnabled(context.Background(), "specialists/io-analysis", false, "tester"); err != nil {
		t.Fatal(err)
	}
	if store.Load().Plug.Enabled("specialists/io-analysis") {
		t.Fatal("视图未换新：被禁专家仍视为启用")
	}
	if !store.Load().Plug.Enabled("specialists/memory-analysis") {
		t.Fatal("未禁用的专家不应受影响")
	}
	if rebuilt != 1 {
		t.Fatalf("rebuild 钩子应回调 1 次: %d", rebuilt)
	}
	// 重新启用。
	if err := svc.SetEnabled(context.Background(), "specialists/io-analysis", true, "tester"); err != nil {
		t.Fatal(err)
	}
	if !store.Load().Plug.Enabled("specialists/io-analysis") {
		t.Fatal("重新启用未生效")
	}
}

func TestSetEnabledLockedRejected(t *testing.T) {
	svc, store := svcFor(t)
	for _, slug := range []string{"platform/ask-ops", "workflow/fault-diagnosis", "specialists/security-assistant",
		"compliance/change-control", "compliance/post-verify", "workflow/heal-plan", "workflow/heal-execute"} {
		if err := svc.SetEnabled(context.Background(), slug, false, "tester"); !errors.Is(err, ErrLocked) {
			t.Fatalf("%s 未被锁定拦截: %v", slug, err)
		}
	}
	if !store.Load().Plug.Enabled("platform/ask-ops") {
		t.Fatal("锁定拒绝后视图不应变化")
	}
}

func TestSetEnabledUnknownSlug(t *testing.T) {
	svc, _ := svcFor(t)
	if err := svc.SetEnabled(context.Background(), "specialists/ghost", false, "tester"); err == nil {
		t.Fatal("未注册 slug 应报错")
	}
}

func TestReloadDriftCleanup(t *testing.T) {
	svc, _ := svcFor(t)
	// 伪造漂移行（包里不存在的 slug），reload 后应被清理。
	if err := svc.db.Create(&model.ExpertToggle{Slug: "specialists/ghost", Disabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.listToggles()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Slug == "specialists/ghost" {
			t.Fatal("漂移行未清理")
		}
	}
}

func TestListRosterShape(t *testing.T) {
	svc, _ := svcFor(t)
	rows, groups, err := svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 19 {
		t.Fatalf("名册行数异常: %d", len(rows))
	}
	if len(groups) == 0 {
		t.Fatal("分组清单为空")
	}
	var sec, disk *ExpertRow
	for i := range rows {
		switch rows[i].Slug {
		case "specialists/security-assistant":
			sec = &rows[i]
		case "specialists/io-analysis":
			disk = &rows[i]
		}
	}
	if sec == nil || !sec.Locked || sec.Priority != "P0" {
		t.Fatalf("security-assistant 名册行异常: %+v", sec)
	}
	if disk == nil || disk.Locked || !disk.Enabled || disk.Pack != "os-basics" {
		t.Fatalf("io-analysis 名册行异常: %+v", disk)
	}
}
