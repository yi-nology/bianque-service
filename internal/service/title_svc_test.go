package service

// 会话标题自动生成单测（批次二百九十七）：sanitizeTitle 卫生面 + Generate 门控三态
//（用户改名/fork 不碰、自动形态+mock 自跳、事件缺失放弃）——LLM 面不测（mock 自跳
// 语义即门控真值；真实生成随 golden --real 人工面）。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func titleTestDB(t *testing.T) *gorm.DB {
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

func TestSanitizeTitle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"「nginx 502 网关故障」", "nginx 502 网关故障"},
		{"```\n内存 OOM 排查\n```", "内存 OOM 排查"},
		{"磁盘满处置。", "磁盘满处置"},
		{"  带空格标题  ", "带空格标题"},
		{"一二三四五六七八九十一二三四五六七八九十多余", "一二三四五六七八九十一二三四五六七八九十"}, // 20 rune 截断
		{"", ""},
		{"\n", ""},
	}
	for _, c := range cases {
		if got := sanitizeTitle(c.in); got != c.want {
			t.Errorf("sanitizeTitle(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestTitleGenerateGating(t *testing.T) {
	ctx := context.Background()

	// 用户改名：不碰（所有权归用户）。
	db := titleTestDB(t)
	sess := &model.Session{SessionID: "s1", CaseID: "c1", Status: model.SessionSucceeded,
		Title: "我起的名字", FinalReport: "## 报告\n…"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	_ = db.Create(&model.Event{SessionID: "s1", Type: "user_input", Payload: []byte(`{"text":"排查内存"}`)})
	s := NewTitleSvc(db, nil) // router nil=mock 视角
	if err := s.Generate(ctx, sess); err != nil {
		t.Fatal(err)
	}
	var got model.Session
	db.Where("session_id = ?", "s1").First(&got)
	if got.Title != "我起的名字" {
		t.Fatalf("用户改名不应被覆盖: %q", got.Title)
	}

	// fork 标题：不碰。
	db2 := titleTestDB(t)
	sess2 := &model.Session{SessionID: "s2", CaseID: "c2", Status: model.SessionSucceeded,
		Title: "Fork · 原标题", FinalReport: "## 报告"}
	db2.Create(sess2)
	db2.Create(&model.Event{SessionID: "s2", Type: "user_input", Payload: []byte(`{"text":"x"}`)})
	if err := NewTitleSvc(db2, nil).Generate(ctx, sess2); err != nil {
		t.Fatal(err)
	}
	db2.Where("session_id = ?", "s2").First(&got)
	if got.Title != "Fork · 原标题" {
		t.Fatalf("fork 标题不应被覆盖: %q", got.Title)
	}

	// 自动形态+mock：自跳过（title 不变，无 LLM 调用面）。
	db3 := titleTestDB(t)
	sess3 := &model.Session{SessionID: "s3", CaseID: "c3", Status: model.SessionSucceeded,
		Title: "排查内存", FinalReport: "## 报告"}
	db3.Create(sess3)
	db3.Create(&model.Event{SessionID: "s3", Type: "user_input", Payload: []byte(`{"text":"排查内存"}`)})
	if err := NewTitleSvc(db3, nil).Generate(ctx, sess3); err != nil {
		t.Fatal(err)
	}
	db3.Where("session_id = ?", "s3").First(&got)
	if got.Title != "排查内存" {
		t.Fatalf("mock 自跳过应不改标题: %q", got.Title)
	}

	// 事件缺失（无 user_input 锚点）：放弃（不动标题）。
	db4 := titleTestDB(t)
	sess4 := &model.Session{SessionID: "s4", CaseID: "c4", Status: model.SessionSucceeded,
		Title: "", FinalReport: "## 报告"}
	db4.Create(sess4)
	if err := NewTitleSvc(db4, nil).Generate(ctx, sess4); err != nil {
		t.Fatal(err)
	}
	db4.Where("session_id = ?", "s4").First(&got)
	if got.Title != "" {
		t.Fatalf("无锚点应放弃: %q", got.Title)
	}
}
