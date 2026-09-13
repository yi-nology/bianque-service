package scheduler

// 接管摘要构建单测（spec 2026-09-13-interrupt-insert §5）：只计 StatusSucceeded 环节，
// 失败/skipped 环节不计入；畸形 ReportJSON 按空 summary 容错。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSteeredReport(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		agent, status, summary string
	}{
		{"specialists/diag", "succeeded", "发现内存占用 95%"},
		{"specialists/security-assistant", "failed", "不应出现"},
		{"specialists/io-analysis", "succeeded", "磁盘 IO 正常"},
	}
	for i, r := range rows {
		rep, _ := json.Marshal(protocol.Report{Summary: r.summary})
		step := &model.CaseStep{SessionID: "sess-steer-rep", CaseID: "c1", Seq: i,
			AgentSlug: r.agent, StepType: "diagnose", Status: r.status, ReportJSON: rep}
		if err := db.Create(step).Error; err != nil {
			t.Fatal(err)
		}
	}
	got := steeredReport(context.Background(), db, "sess-steer-rep")
	if !strings.Contains(got, "已按新指令接管") ||
		!strings.Contains(got, "发现内存占用 95%") || !strings.Contains(got, "磁盘 IO 正常") {
		t.Fatalf("摘要应含成功环节产出: %s", got)
	}
	if strings.Contains(got, "不应出现") {
		t.Fatal("失败环节不应计入摘要")
	}
	// 零成功环节：占位文案而非空串。
	if got := steeredReport(context.Background(), db, "sess-none"); !strings.Contains(got, "尚未完成任何环节") {
		t.Fatalf("零成功环节应有占位: %s", got)
	}
}
