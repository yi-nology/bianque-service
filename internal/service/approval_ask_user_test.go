package service

// 批次二百五十一 ask_user 提问卡服务面单测：AskUserSubmit 行形态（request_type 分族/
// CreatedBy 恒空/载荷含 text_render 预留）+决策即回答（note=答案）+超窗 expired。

import (
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openAskDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Approval{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestAskUserSubmitAndAnswer(t *testing.T) {
	db := openAskDB(t)
	g := NewApprovalSvc(db, eventbus.New(), time.Minute, "secret")
	g.SetAskTimeout(30 * time.Second)
	sess := &model.Session{SessionID: "s-ask", CaseID: "c-ask", Creator: "murph", Status: "running", Host: "h1"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	aid, err := g.AskUserSubmit(t.Context(), sess, 0, "目标是 A 还是 B？", []string{"A 机", "B 机"}, "缺省按 A 处理")
	if err != nil {
		t.Fatal(err)
	}
	a, err := g.Get(t.Context(), aid)
	if err != nil {
		t.Fatal(err)
	}
	if a.RequestType != model.RequestTypeAskUser || a.Status != model.ApprovalPending {
		t.Fatalf("行形态不符: %+v", a)
	}
	if a.CreatedBy != "" {
		t.Fatalf("ask_user 提审人恒空（引擎自提）: %q", a.CreatedBy)
	}
	if a.RiskLevel >= 4 || a.ExpiresAt.Before(time.Now()) {
		t.Fatalf("风险档/过期的不符: %+v", a)
	}
	pl := string(a.PlanReport)
	for _, want := range []string{"A 机", "text_render", "缺省按 A 处理"} {
		if !strings.Contains(pl, want) {
			t.Fatalf("载荷应含 %q: %s", want, pl)
		}
	}

	// 决策即回答：approved 的 note=答案文本（无 L4/分离拦截路径——risk<4 且 CreatedBy 空）。
	okDec, err := g.Decide(t.Context(), aid, model.ApprovalApproved, "murph", "B 机", "")
	if err != nil || !okDec {
		t.Fatalf("回答决策失败: ok=%v err=%v", okDec, err)
	}
	status, _, note, err := g.AwaitDecision(t.Context(), aid)
	if err != nil {
		t.Fatal(err)
	}
	if status != model.ApprovalApproved || note != "B 机" {
		t.Fatalf("等待应回 approved+答案: %s %q", status, note)
	}
}

func TestAskUserExpiry(t *testing.T) {
	db := openAskDB(t)
	g := NewApprovalSvc(db, eventbus.New(), time.Minute, "secret")
	g.SetAskTimeout(80 * time.Millisecond) // 超窗收敛：提问不许无限等待（预算硬约束）
	sess := &model.Session{SessionID: "s-exp", CaseID: "c-exp", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	aid, err := g.AskUserSubmit(t.Context(), sess, 0, "在吗？", nil, "按无人值守继续")
	if err != nil {
		t.Fatal(err)
	}
	// AwaitDecision 内建到期收敛（pending 且过 ExpiresAt 即 expireOne 再读）——单次调用应回 expired。
	status, _, _, err := g.AwaitDecision(t.Context(), aid)
	if err != nil {
		t.Fatal(err)
	}
	if status != model.ApprovalExpired {
		t.Fatalf("超窗应 expired: %s", status)
	}
}
