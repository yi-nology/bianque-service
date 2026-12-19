package pref

// 个人偏好服务判据（0.20）：归一/校验/覆盖写/清除，以及「无记录=零值」。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openPrefDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.UserPref{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestPrefSaveGetRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := New(openPrefDB(t))
	if p, err := s.Get(ctx, "alice"); err != nil || p != (Pref{}) {
		t.Fatalf("无记录应零值: %+v err=%v", p, err)
	}
	got, err := s.Save(ctx, "alice", Pref{CustomRules: "  回答用中文  ", Thinking: " ON ", PolicyMode: " Plan ", SteerOnSend: true})
	if err != nil {
		t.Fatalf("保存: %v", err)
	}
	if got.CustomRules != "回答用中文" || got.Thinking != "on" || got.PolicyMode != "plan" || !got.SteerOnSend {
		t.Fatalf("归一不符: %+v", got)
	}
	read, err := s.Get(ctx, "alice")
	if err != nil || read != got {
		t.Fatalf("读回不符: %+v err=%v", read, err)
	}
	// 覆盖写：同身份一行，清除规则后其余保留；steer_on_send 可显式关回 false。
	got2, err := s.Save(ctx, "alice", Pref{CustomRules: "", Thinking: "auto", PolicyMode: "", SteerOnSend: false})
	if err != nil {
		t.Fatalf("二次保存: %v", err)
	}
	if got2.CustomRules != "" || got2.Thinking != "auto" || got2.PolicyMode != "" || got2.SteerOnSend {
		t.Fatalf("覆盖写不符: %+v", got2)
	}
	read2, err := s.Get(ctx, "alice")
	if err != nil || read2.SteerOnSend {
		t.Fatalf("steer_on_send=false 未持久化: %+v err=%v", read2, err)
	}
}

func TestPrefCustomRulesLimitAligned4000(t *testing.T) {
	if MaxCustomRules != 4000 {
		t.Fatalf("自定义规则上限应对齐 LoopForge 4000，实得 %d", MaxCustomRules)
	}
	s := New(openPrefDB(t))
	ctx := context.Background()
	// 边界：恰好 4000 字应接受（此前 2000 上限会误拒）。
	if _, err := s.Save(ctx, "alice", Pref{CustomRules: strings.Repeat("规", MaxCustomRules)}); err != nil {
		t.Fatalf("4000 字应接受: %v", err)
	}
}

func TestPrefValidation(t *testing.T) {
	ctx := context.Background()
	s := New(openPrefDB(t))
	cases := []struct {
		name string
		in   Pref
	}{
		{"规则超长", Pref{CustomRules: strings.Repeat("规", MaxCustomRules+1)}},
		{"思考档非法", Pref{Thinking: "deep"}},
		{"策略档非法", Pref{PolicyMode: "yolo"}},
	}
	for _, tc := range cases {
		if _, err := s.Save(ctx, "alice", tc.in); err == nil {
			t.Fatalf("%s 应拒绝", tc.name)
		}
	}
	if _, err := s.Save(ctx, "", Pref{}); err == nil {
		t.Fatal("空身份应拒绝")
	}
}
