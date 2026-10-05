package repo

// 终报写边界语义回归（批次一百四十一，自一百三十八双写测试坍缩重写）：
// SetSessionFinal / FinalizeSession 的 reportJSON 三态契约——nil=文案轮清投影、
// 非 nil=协议轮双写，两列恒同源，status 恒不动。

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func finalReportFixture(t *testing.T) (*gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", Status: model.SessionRunning}).Error; err != nil {
		t.Fatal(err)
	}
	return db, context.Background()
}

// 协议轮：非 nil 双写；文案轮：nil 清投影——同一函数三态语义表。
func TestSetSessionFinalTriState(t *testing.T) {
	db, ctx := finalReportFixture(t)

	// 协议轮双写。
	if err := SetSessionFinal(ctx, db, "s1", "## 报告", strPtr(`{"agent_name":"a"}`)); err != nil {
		t.Fatal(err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 报告" || row.FinalReportJSON != `{"agent_name":"a"}` {
		t.Fatalf("协议轮应双写: md=%q json=%q", row.FinalReport, row.FinalReportJSON)
	}
	if row.Status != model.SessionRunning {
		t.Fatalf("不得动 status: %s", row.Status)
	}

	// 文案轮：Markdown 覆写 + 投影清空（防「Markdown=已取消、JSON=旧成功报告」口径分叉）。
	if err := SetSessionFinal(ctx, db, "s1", "## 会话已取消", nil); err != nil {
		t.Fatal(err)
	}
	row, err = GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 会话已取消" || row.FinalReportJSON != "" {
		t.Fatalf("文案轮应清投影: md=%q json=%q", row.FinalReport, row.FinalReportJSON)
	}
}

// FinalizeSession 同契约（事务内双列生效）+ 终态迁移语义不回归。
func TestFinalizeSessionFinalContract(t *testing.T) {
	db, ctx := finalReportFixture(t)

	ok, err := FinalizeSession(ctx, db, "s1", model.SessionRunning, model.SessionSucceeded,
		"## 恢复成功", strPtr(`{"round":2}`))
	if err != nil || !ok {
		t.Fatalf("迁移应命中: ok=%v err=%v", ok, err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 恢复成功" || row.FinalReportJSON != `{"round":2}` || row.Status != model.SessionSucceeded {
		t.Fatalf("事务双写+迁移: md=%q json=%q status=%s", row.FinalReport, row.FinalReportJSON, row.Status)
	}

	// 文案轮经事务路径：nil 清投影（from/to 同值=只刷报告列，不动终态）。
	if _, err := FinalizeSession(ctx, db, "s1", model.SessionSucceeded, model.SessionSucceeded, "## 会话失败", nil); err != nil {
		t.Fatal(err)
	}
	row, err = GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReportJSON != "" {
		t.Fatalf("文案轮应清投影: %q", row.FinalReportJSON)
	}
}

// 弱不变量守门：任意写路径后，投影非空 ⇒ Markdown 非空（防未来新写点绕过契约只写投影）。
func TestFinalReportInvariantJSONImpliesMarkdown(t *testing.T) {
	db, ctx := finalReportFixture(t)
	if err := SetSessionFinal(ctx, db, "s1", "## 报告", strPtr(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionFinal(ctx, db, "s1", "## 会话已取消", nil); err != nil {
		t.Fatal(err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReportJSON != "" && row.FinalReport == "" {
		t.Fatalf("不变量破坏：投影非空而 Markdown 为空: %+v", row)
	}
}

func strPtr(s string) *string { return &s }
