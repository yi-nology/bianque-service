package session

// 批次二百五十五 运行中钉/解钉（SessionSvc.SetSessionPinned，@提及通道）单测：
// 在册专家钉扎落库+留痕、未知专家 400 拒写锚点不动、空 slug 解钉、留痕计数
// （被拒切换零事件）。既有 session_pinned_test.go 测的是 repo 层单列写，本文件
// 测服务层（含创建面校验缝复用）——同名方法不同层，函数名错开防混淆。

import (
	"strings"
	"testing"

	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func openPinnedRuntimeSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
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
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	sched := scheduler.New(contract.Deps{DB: db, Bus: eventbus.New(), Reg: out.Reg}) // Plug nil=全启用
	return NewSessionSvc(db, sched, nil), db
}

func TestSetSessionPinnedRuntime(t *testing.T) {
	s, db := openPinnedRuntimeSvc(t)
	db.Create(&model.Session{SessionID: "pn2", CaseID: "c2", Status: "running", Creator: "zhangyi"})
	v := identity.Viewer{Identity: "zhangyi", Role: "user"}

	fresh, err := s.SetSessionPinned(t.Context(), "pn2", "platform/ask-ops", v)
	if err != nil || fresh.PinnedExpert != "platform/ask-ops" {
		t.Fatalf("钉扎在册专家应成功: %+v err=%v", fresh, err)
	}
	if _, err := s.SetSessionPinned(t.Context(), "pn2", "specialists/ghost-not-here", v); err == nil {
		t.Fatal("未知专家应拒绝（创建面校验缝单源）")
	}
	fresh, _ = repo.GetSession(t.Context(), db, "pn2")
	if fresh.PinnedExpert != "platform/ask-ops" {
		t.Fatalf("拒写不得改锚点: %q", fresh.PinnedExpert)
	}
	fresh, err = s.SetSessionPinned(t.Context(), "pn2", "   ", v)
	if err != nil || fresh.PinnedExpert != "" {
		t.Fatalf("空 slug 应解钉: %+v err=%v", fresh, err)
	}
	var evs []model.Event
	db.Where("session_id = ?", "pn2").Find(&evs)
	n := 0
	for _, e := range evs {
		if strings.Contains(string(e.Payload), "pinned_expert_switch") {
			n++
		}
	}
	if n != 2 { // 钉+解各一条；被拒那次在写库前返回零事件
		t.Fatalf("留痕应 2 条: %d", n)
	}
}
