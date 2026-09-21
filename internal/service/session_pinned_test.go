package service

// 专家粘性会话：粘性锚点落库与显式绑定校验的单测（spec 2026-09-13-expert-pinned-session）。
// 名册命中/停用分支依赖完整引擎装配（sched.Deps 的 Reg/Plug），在 service 层测试里
// 只覆盖防呆分支；真实名册语义由 scheduler 层路由测试与 e2e A35 覆盖。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func pinnedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.SessionInput{}, &model.SessionTarget{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// ValidateExpertSlug 装配防呆：sched 未注入时必须拒绝（不可静默放行未校验的绑定）。
func TestValidateExpertSlugNotAssembled(t *testing.T) {
	svc := &SessionSvc{}
	if err := svc.ValidateExpertSlug("specialists/security-assistant"); err == nil {
		t.Fatal("sched 未装配时应报错，不可放行")
	}
	if err := svc.ValidateExpertSlug(""); err != nil {
		t.Fatalf("空 slug = 不绑定，应放行: %v", err)
	}
}

func TestSetSessionPinned(t *testing.T) {
	db := pinnedTestDB(t)
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-x-1", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.SetSessionPinned(ctx, db, "sess-x-1", "specialists/security-assistant"); err != nil {
		t.Fatal(err)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "sess-x-1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.PinnedExpert != "specialists/security-assistant" {
		t.Fatalf("pinned 未落库: %q", got.PinnedExpert)
	}
	// 空 slug = 清空锚点（出域落非专家/self 时由编排侧回写清空）。
	if err := repo.SetSessionPinned(ctx, db, "sess-x-1", ""); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("session_id = ?", "sess-x-1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.PinnedExpert != "" {
		t.Fatalf("清空失败: %q", got.PinnedExpert)
	}
}
