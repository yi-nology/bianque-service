package project

// 项目空间判据（0.23）：可见性（creator/团队/admin）、写面守卫、删除解绑会话。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func openProjectDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Project{}, &model.Session{}, &model.TeamMember{}, &model.Team{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

var (
	vAlice = identity.Viewer{Identity: "alice", Role: "user"}
	vBob   = identity.Viewer{Identity: "bob", Role: "user"}
	vRoot  = identity.Viewer{Identity: "root", Role: "admin"}
)

func TestProjectVisibilityAndGuards(t *testing.T) {
	ctx := context.Background()
	svc := New(openProjectDB(t))

	p, err := svc.Create(ctx, "支付网关", "核心支付", "#526ce8", "", vAlice)
	if err != nil {
		t.Fatalf("创建: %v", err)
	}
	// 创建者可读；他人 404；admin 可读。
	if _, err := svc.Get(ctx, p.ID, vAlice); err != nil {
		t.Fatalf("创建者应可见: %v", err)
	}
	if _, err := svc.Get(ctx, p.ID, vBob); err == nil {
		t.Fatal("他人不可见")
	}
	if _, err := svc.Get(ctx, p.ID, vRoot); err != nil {
		t.Fatalf("admin 应可见: %v", err)
	}
	// 他人不可改/删；创建者可改。
	if _, err := svc.Update(ctx, p.ID, "改名", "", "", vBob); err == nil {
		t.Fatal("他人不可改")
	}
	upd, err := svc.Update(ctx, p.ID, "支付网关V2", "", "#10b981", vAlice)
	if err != nil || upd.Name != "支付网关V2" {
		t.Fatalf("创建者改名失败: %+v err=%v", upd, err)
	}
	// 列表作用域：alice 见 1，bob 见 0。
	if list, err := svc.List(ctx, vAlice); err != nil || len(list) != 1 {
		t.Fatalf("alice 列表应为 1: %d err=%v", len(list), err)
	}
	if list, err := svc.List(ctx, vBob); err != nil || len(list) != 0 {
		t.Fatalf("bob 列表应为 0: %d err=%v", len(list), err)
	}
}

func TestProjectTeamScope(t *testing.T) {
	ctx := context.Background()
	db := openProjectDB(t)
	svc := New(db)
	for _, row := range []model.TeamMember{
		{TeamSlug: "ops", Username: "alice", Role: "owner", Source: "manual"},
		{TeamSlug: "ops", Username: "bob", Role: "member", Source: "manual"},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("team fixture: %v", err)
		}
	}
	p, err := svc.Create(ctx, "团队项目", "", "", "ops", vAlice)
	if err != nil {
		t.Fatalf("创建团队项目: %v", err)
	}
	if p.TeamID != "ops" {
		t.Fatalf("team_id 未落: %+v", p)
	}
	// 团队成员可见；非成员不可见。
	if _, err := svc.Get(ctx, p.ID, vBob); err != nil {
		t.Fatalf("团队成员应可见: %v", err)
	}
	if _, err := svc.Get(ctx, p.ID, identity.Viewer{Identity: "carol", Role: "user"}); err == nil {
		t.Fatal("非成员不可见")
	}
	// 非成员不能把项目挂到别人的团队。
	if _, err := svc.Create(ctx, "越权", "", "", "ops", identity.Viewer{Identity: "carol", Role: "user"}); err == nil {
		t.Fatal("非成员不得创建团队项目")
	}
}

func TestProjectDeleteUnassignsSessions(t *testing.T) {
	ctx := context.Background()
	svc := New(openProjectDB(t))
	p, err := svc.Create(ctx, "项目", "", "", "", vAlice)
	if err != nil {
		t.Fatalf("创建: %v", err)
	}
	if err := svc.db.Create(&model.Session{SessionID: "s1", ProjectID: p.ID, Creator: "alice"}).Error; err != nil {
		t.Fatalf("session fixture: %v", err)
	}
	n, err := svc.Delete(ctx, p.ID, vAlice)
	if err != nil || n != 1 {
		t.Fatalf("删除应解绑 1 会话: n=%d err=%v", n, err)
	}
	if _, err := svc.Get(ctx, p.ID, vAlice); err == nil {
		t.Fatal("删除后应不可见")
	}
	var sess model.Session
	if err := svc.db.Where("session_id = ?", "s1").First(&sess).Error; err != nil || sess.ProjectID != "" {
		t.Fatalf("会话应解绑但保留: %+v err=%v", sess, err)
	}
}
