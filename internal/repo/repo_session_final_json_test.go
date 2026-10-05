package repo

// 终报双写（批次一百三十七）：final_report Markdown 用户面 + final_report_json 机器面
// 同源落库契约。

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

func TestSetSessionFinalReportWithJSON(t *testing.T) {
	db, ctx := finalReportFixture(t)
	if err := SetSessionFinalReportWithJSON(ctx, db, "s1", "## 报告", `{"agent_name":"a"}`); err != nil {
		t.Fatal(err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 报告" || row.FinalReportJSON != `{"agent_name":"a"}` {
		t.Fatalf("双写缺一: md=%q json=%q", row.FinalReport, row.FinalReportJSON)
	}
	if row.Status != model.SessionRunning {
		t.Fatalf("不得动 status: %s", row.Status)
	}
}

// 空 raw 无条件双写（成功收尾恒有协议产物；文案路径走 SetSessionFinalReport 清 JSON）。
func TestSetSessionFinalReportWithJSONEmptyRaw(t *testing.T) {
	db, ctx := finalReportFixture(t)
	if err := SetSessionFinalReportWithJSON(ctx, db, "s1", "## 一", `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionFinalReportWithJSON(ctx, db, "s1", "## 二", ""); err != nil {
		t.Fatal(err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 二" || row.FinalReportJSON != "" {
		t.Fatalf("应无条件双写: md=%q json=%q", row.FinalReport, row.FinalReportJSON)
	}
}

// 文案路径（失败/取消/超时覆写）清协议 JSON——防「Markdown=已取消、JSON=旧成功报告」口径分叉。
func TestSetSessionFinalReportClearsJSON(t *testing.T) {
	db, ctx := finalReportFixture(t)
	if err := SetSessionFinalReportWithJSON(ctx, db, "s1", "## 成功", `{"round":1}`); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionFinalReport(ctx, db, "s1", "## 会话已取消"); err != nil {
		t.Fatal(err)
	}
	row, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if row.FinalReport != "## 会话已取消" || row.FinalReportJSON != "" {
		t.Fatalf("文案路径应清 JSON 防口径分叉: md=%q json=%q", row.FinalReport, row.FinalReportJSON)
	}
}
