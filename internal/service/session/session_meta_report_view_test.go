package session

// 终报受众分档服务面回归（批次一百四十三）：ReportByCase view=summary 服务端重渲染
// 摘要档；无投影（文案轮/存量行）与投影损坏诚实回退完整档。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func reportViewFixture(t *testing.T) (*SessionSvc, context.Context) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	svc := newIsoSvcOn(t, db, false, nil)
	ctx := context.Background()
	if err := db.Create(&model.Session{
		SessionID:       "s1",
		CaseID:          "case-1",
		Status:          model.SessionSucceeded,
		FinalReport:     "## 完整档\n\n**结论**：内存泄漏\n\n**证据要点**：\n\n- [free] 可用内存骤降（关键行：pid 123）（编号：a#E1）\n\n- 置信度：medium\n",
		FinalReportJSON: `{"agent_name":"workflow/fault-diagnosis","domain":"故障诊断","conclusion":"内存泄漏","confidence":"medium","evidence":[{"tool":"free","interpretation":"可用内存骤降","snippet":"pid 123"}],"charts":[{"type":"pie","title":"用量分布","items":[{"label":"/","value":78.2}]}],"recommendation":{"action":"kill_and_restart","steps":["systemctl restart a"],"requires_approval":true},"risk":"重启抖动","rollback":"回滚配置"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	// 文案轮行：Markdown 有、投影空（清投影语义，批次一百四十一）。
	if err := db.Create(&model.Session{
		SessionID:   "s2",
		CaseID:      "case-2",
		Status:      model.SessionCancelled,
		FinalReport: "## 会话已取消\n\n用户在编排过程中取消了会话。",
	}).Error; err != nil {
		t.Fatal(err)
	}
	return svc, ctx
}

func TestReportByCaseViewSummary(t *testing.T) {
	svc, ctx := reportViewFixture(t)

	full, err := svc.ReportByCase(ctx, "case-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, "编号：a#E1") {
		t.Fatalf("缺省应完整档（含证据编号）: %q", full)
	}

	summary, err := svc.ReportByCase(ctx, "case-1", "summary")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"证据要点", "1 条", "内存泄漏"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("摘要档缺 %q\n---\n%s", want, summary)
		}
	}
	for _, banned := range []string{"关键行", "编号：", "重启抖动"} {
		if strings.Contains(summary, banned) {
			t.Fatalf("摘要档不应含 %q\n---\n%s", banned, summary)
		}
	}

	// 未知 view 值=完整档（白名单外不渲染）。
	unknown, err := svc.ReportByCase(ctx, "case-1", "exec")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unknown, "编号：a#E1") {
		t.Fatalf("未知 view 应完整档")
	}
}

// 文案轮无投影：view=summary 诚实回退完整文案，不造假摘要。
func TestReportByCaseViewSummaryNoProjectionFallback(t *testing.T) {
	svc, ctx := reportViewFixture(t)
	got, err := svc.ReportByCase(ctx, "case-2", "summary")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "会话已取消") {
		t.Fatalf("无投影应回退完整档: %q", got)
	}
}
