package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	ekitmetrics "github.com/oekit/metrics"
)

// auditForwardFailedValue 读审计外发失败计数（sink 维度）。计数器是**全局**
// 的（Prometheus registry 单例），所以断言一律用 before/after 差值，不看绝对值。
func auditForwardFailedValue(t *testing.T, sink string) float64 {
	t.Helper()
	mfs, err := ekitmetrics.Registry.Gather()
	if err != nil {
		t.Fatalf("gather 指标失败: %v", err)
	}
	for _, mf := range mfs {
		if mf.GetName() != "bianque_audit_forward_failed_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "sink" && l.GetValue() == sink {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

// TestAuditForwardFailureCountsMetric 外发失败必须计数：告警规则
// docs/ALERT_RULES.md 的 BianqueAuditForwardStalled 引用
// bianque_audit_forward_failed_total——指标不存在时那条告警是**永不触发的
// 空壳**（no data = no fire），「外发游标停摆」这个缺口就没人知道了。
func TestAuditForwardFailureCountsMetric(t *testing.T) {
	db := openAuditSvcDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	svc := NewAuditSvc(db, 0, AuditForwardConfig{WebhookURL: srv.URL})
	svc.skipOutboundGuard = true
	svc.Record(AuditEntry{Actor: "admin", Action: AuditTeamDelete, ResourceType: "team", ResourceID: "t1"})

	before := auditForwardFailedValue(t, "webhook")
	if _, err := svc.ForwardOnce(context.Background()); err == nil {
		t.Fatal("sink 5xx 应报错")
	}
	after := auditForwardFailedValue(t, "webhook")
	if after-before != 1 {
		t.Fatalf("外发失败计数增量 = %v, want 1（告警指标为空壳=规则永不触发）", after-before)
	}
}
