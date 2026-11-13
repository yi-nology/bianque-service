package session

// 批次二百五十二 SetModel 写面单测：探针校验拒写/放行、清除回落、留痕事件、
// 探针未接线（测试直构）从宽放行。

import (
	"context"
	"strings"
	"testing"

	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func openSetModelDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSetModelProbeAndClear(t *testing.T) {
	db := openSetModelDB(t)
	s := NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	db.Create(&model.Session{SessionID: "sm1", CaseID: "c1", Status: "succeeded", ModelProfile: "gold"})

	// 探针未接线：从宽放行（测试直构/未配路由器环境零炸）。
	fresh, err := s.SetModel(t.Context(), "sm1", "any", identity.Viewer{Identity: "u1", Role: "user"})
	if err != nil || fresh.ModelProfile != "any" {
		t.Fatalf("无探针应放行: %+v err=%v", fresh, err)
	}

	// 接探针后：未知档案 400 拒写且库不动。
	s.WithModelProbe(func(ctx context.Context, name string, v identity.Viewer) bool {
		return name == "gold" || name == "silver"
	})
	if _, err := s.SetModel(t.Context(), "sm1", "ghost", identity.Viewer{Identity: "u1", Role: "user"}); err == nil || !strings.Contains(err.Error(), "不可用") {
		t.Fatalf("悬空档案应拒写: %v", err)
	}
	fresh, _ = repo.GetSession(t.Context(), db, "sm1")
	if fresh.ModelProfile != "any" {
		t.Fatalf("拒写不得改库: %q", fresh.ModelProfile)
	}

	// 已知档案：写入+留痕（档案名非枚举，大小写保真——与设置页档案名一致为准）。
	fresh, err = s.SetModel(t.Context(), "sm1", " silver ", identity.Viewer{Identity: "u1", Role: "user"})
	if err != nil || fresh.ModelProfile != "silver" {
		t.Fatalf("已知档案应写入: %+v err=%v", fresh, err)
	}
	// 空串清除。
	fresh, err = s.SetModel(t.Context(), "sm1", "  ", identity.Viewer{Identity: "u1", Role: "user"})
	if err != nil || fresh.ModelProfile != "" {
		t.Fatalf("空串应清除: %+v err=%v", fresh, err)
	}
	var evs []model.Event
	db.Where("session_id = ?", "sm1").Find(&evs)
	n := 0
	for _, e := range evs {
		if strings.Contains(string(e.Payload), "model_profile_switch") {
			n++
		}
	}
	if n != 3 { // 无探针放行 any + 写入 silver + 清除各一条（ghost 拒写零事件）
		t.Fatalf("切换留痕应 3 条: %d", n)
	}
}
