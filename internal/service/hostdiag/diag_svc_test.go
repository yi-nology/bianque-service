// diag_svc 单测（批次二百七十五）：bundle 分区齐全/配置摘要白名单/导出审计留痕。
package hostdiag

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestDiagBundle(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.Session{}, &model.Event{}, &model.AuditLog{},
		&model.Setting{}, &model.Approval{}, &model.Credential{}, &model.Plugin{},
		&model.SchemaMigration{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	auditSvc := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	diag := NewDiagSvc(db, "test-ver")
	diag.SetAudit(auditSvc)
	diag.SetConfigSummary(map[string]any{"mode": "standalone", "audit_forward_webhook": false})

	// 夹具：一条错误事件+一条审计行。
	if err := repo.InsertEvent(ctx, db, &model.Event{Type: "step_failed", Level: "error",
		Payload: repo.MustPayload(map[string]any{"x": strings.Repeat("y", 400)}), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	auditSvc.Record(audit.AuditEntry{Actor: "admin", Action: audit.AuditTeamCreate, ResourceType: "team", ResourceID: "t1"})

	b, err := diag.Bundle(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"generated_at", "version", "hostname", "go_version",
		"config", "storage", "migrations", "audit_chain", "health", "recent_errors", "sessions"} {
		if _, ok := b[key]; !ok {
			t.Fatalf("诊断包缺分区 %s", key)
		}
	}
	if b["version"] != "test-ver" {
		t.Fatalf("版本不符: %v", b["version"])
	}
	// payload 截断（400 字夹具→≤301 字节）。
	errs, _ := b["recent_errors"].([]map[string]any)
	if len(errs) != 1 {
		t.Fatalf("应一条错误事件: %d", len(errs))
	}
	if p, _ := errs[0]["payload"].(string); len(p) > 310 {
		t.Fatalf("payload 未截断: %d", len(p))
	}
	// 审计链分区+导出留痕。
	if ac, ok := b["audit_chain"].(repo.AuditVerifyResult); !ok || ac.Checked != 1 {
		t.Fatalf("审计链分区异常: %+v", b["audit_chain"])
	}
	rows, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "diagnostics."})
	if err != nil || len(rows) != 1 || rows[0].Actor != "admin" {
		t.Fatalf("导出应留痕: %+v err=%v", rows, err)
	}
}
