// diag_svc 一键诊断包（批次二百七十五，企业级 P1 运维支持面）：售后/支持取证单 JSON
// ——版本/配置摘要（脱敏）/存储与表计数/迁移账本/审计链校验/健康/近期错误事件/24h 会话
// 统计。admin-only（handler 守卫）；导出动作本身入审计链（diagnostics.export——
// 配置摘要离边界同敏感度于用户导出，批268 user.export 同律）。
//
// 脱敏红线：配置摘要由装配期手工收白名单字段（run.go 收集），**不整配置序列化**——
// webhook URL/密钥引用/DNS 含 token 一律不进包（URL 记非空布尔，批266 同律）。
package hostdiag

import (
	"context"
	"os"
	"runtime"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// AuditDiagnosticsExport 诊断包导出动作（审计词表）。
const AuditDiagnosticsExport = "diagnostics.export"

// DiagSvc 诊断包服务。
type DiagSvc struct {
	db      *gorm.DB
	audit   *audit.AuditSvc
	version string
	// summary 配置摘要（装配期手工收白名单字段，脱敏已过）。
	summary map[string]any
}

// NewDiagSvc 构造（version=构建注入版本号）。
func NewDiagSvc(db *gorm.DB, version string) *DiagSvc {
	return &DiagSvc{db: db, version: version, summary: map[string]any{}}
}

// SetAudit 注入审计面（nil=no-op）。
func (s *DiagSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// SetConfigSummary 装配期收配置摘要（白名单字段；调用方保证脱敏）。
func (s *DiagSvc) SetConfigSummary(m map[string]any) {
	for k, v := range m {
		s.summary[k] = v
	}
}

// Bundle 组装诊断包（v 视角归因；actor 归因于调用者）。
func (s *DiagSvc) Bundle(ctx context.Context, actor string) (map[string]any, error) {
	if s == nil || s.db == nil {
		return map[string]any{}, nil
	}
	host, _ := os.Hostname()
	out := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"version":      s.version,
		"hostname":     host,
		"go_version":   runtime.Version(),
		"config":       s.summary,
	}

	// 存储面：方言+关键表计数（行数量级是排障第一眼信息）。
	tables := map[string]any{}
	for name, model := range map[string]any{
		"bq_session": &model.Session{}, "bq_event": &model.Event{}, "bq_user": &model.User{},
		"bq_audit_log": &model.AuditLog{}, "bq_approval": &model.Approval{},
		"bq_credential": &model.Credential{}, "bq_plugin": &model.Plugin{},
		"bq_schema_migrations": &model.SchemaMigration{},
	} {
		var n int64
		if err := s.db.WithContext(ctx).Model(model).Count(&n).Error; err == nil {
			tables[name] = n
		}
	}
	out["storage"] = map[string]any{"dialect": s.db.Name(), "tables": tables}

	// 迁移账本对账视图（status 同款；孤/orphan 与不可逆态直接可见）。
	if rows, err := repo.MigrateStatus(ctx, s.db); err == nil {
		ms := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			ms = append(ms, map[string]any{
				"version": r.Version, "name": r.Name, "applied": r.Applied,
				"applied_at": r.AppliedAt, "irreversible": r.Irreversible,
			})
		}
		out["migrations"] = ms
	} else {
		out["migrations_error"] = err.Error()
	}

	// 审计链校验（开启时）：断链/截断档直接进包，支持侧一眼定性。
	if s.audit != nil {
		if res, err := s.audit.Verify(ctx, 0, s.audit.GenesisAnchored()); err == nil {
			out["audit_chain"] = res
		} else {
			out["audit_chain_error"] = err.Error()
		}
	}

	// 健康快探：db ping。
	if err := s.db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
		out["health"] = map[string]any{"db": "fail: " + err.Error()}
	} else {
		out["health"] = map[string]any{"db": "ok"}
	}

	// 近期错误/告警事件（截 20 条；payload 截 300 字防包体爆炸）。
	var evs []model.Event
	if err := s.db.WithContext(ctx).
		Where("level IN ?", []string{"error", "warn", "warning"}).
		Order("id DESC").Limit(20).Find(&evs).Error; err == nil {
		out["recent_errors"] = compactEvents(evs, 300)
	}

	// 24h 会话统计（终态分布=排障常用面）。
	stats := map[string]any{}
	var total int64
	s.db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at > ?", time.Now().Add(-24*time.Hour)).Count(&total)
	stats["created_24h"] = total
	for _, st := range []string{"running", "succeeded", "failed", "cancelled"} {
		var n int64
		s.db.WithContext(ctx).Model(&model.Session{}).
			Where("status = ? AND updated_at > ?", st, time.Now().Add(-24*time.Hour)).Count(&n)
		stats[st+"_24h"] = n
	}
	out["sessions"] = stats

	s.audit.Record(audit.AuditEntry{Actor: actor, Action: AuditDiagnosticsExport,
		ResourceType: "diagnostics", ResourceID: "bundle"})
	return out, nil
}

// compactEvents 事件瘦身（type/level/created_at+payload 截断字符串）。
func compactEvents(evs []model.Event, maxPayload int) []map[string]any {
	out := make([]map[string]any, 0, len(evs))
	for _, e := range evs {
		p := string(e.Payload)
		if len(p) > maxPayload {
			p = p[:maxPayload] + "…"
		}
		out = append(out, map[string]any{
			"id": e.ID, "session_id": e.SessionID, "type": e.Type,
			"level": e.Level, "created_at": e.CreatedAt, "payload": p,
		})
	}
	return out
}
