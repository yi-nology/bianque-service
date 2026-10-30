package extapi

// 运行中会话**不回旧终报**（批次四百六十八）。
//
// # 为什么（2026-10-30 实弹，215 生产）
//
// 会话 `sess-1030-2amnmbwh`：`status=running`、第 6 步在跑、事件流持续产出，
// 但 `final_report` 写着**上一轮**的「## 会话失败…请重新发起」⇒
// `GET /v1/runs/{id}` 与 `GET /v1/runs/{id}/report` 都把它返给挂件 ⇒
// 挂件显示「已失败，请重新发起」，而实际这一轮正在跑。
//
// 根因：终态续跑时 `final_report` 不清（新轮的终报要等本轮成功收尾才写）。
// 本层是**第二道防线**（第一道在 service 层：重开即清）——即便会话因任何原因
// 带着旧终报处于运行中，对外挂件面也不把旧终报当本轮结论。
//
// # 判据
//
// 断言打在**真正被读取的量**上：响应体里的 `report` 字段。
// 终态会话的终报**照常返回**（那才是本轮的结论）——这是另一半契约。

import (
	"encoding/json"
	"net/http"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedRunningSessionWithReport 造一个「运行中但带着旧终报」的会话（实弹形态）。
func seedRunningSessionWithReport(t *testing.T, s *Server, sessionID, report string) {
	t.Helper()
	db := s.db
	sess := &model.Session{
		SessionID: sessionID, CaseID: "c1", Entry: "chain", Status: model.SessionRunning,
		Creator: model.CreatorExtAPI + "server", PinnedExpert: chainSlug, Host: "localhost",
		FinalReport: report,
	}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
}

// TestRunViewOmitsStaleReportWhileRunning 运行中视图不返旧终报。
func TestRunViewOmitsStaleReportWhileRunning(t *testing.T) {
	s, _ := newFixture(t)
	old := "## 会话失败\n\n会话中断且审批已终态（expired）：按 deny by default 收敛，请重新发起"
	seedRunningSessionWithReport(t, s, "sess-run-1", old)

	rec := do(t, s, http.MethodGet, "/v1/runs/sess-run-1", "tok-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var got RunView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Report != "" {
		t.Fatalf("运行中会话不得回旧终报（读者会误以为已失败），实得 %q", got.Report)
	}
	if got.Status != model.SessionRunning {
		t.Fatalf("状态应如实为 running，实得 %q", got.Status)
	}
}

// TestReportEndpointOmitsStaleReportWhileRunning /report 端点同口径。
func TestReportEndpointOmitsStaleReportWhileRunning(t *testing.T) {
	s, _ := newFixture(t)
	old := "## 会话失败\n\n请重新发起"
	seedRunningSessionWithReport(t, s, "sess-run-2", old)

	rec := do(t, s, http.MethodGet, "/v1/runs/sess-run-2/report", "tok-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var got struct {
		RunID  string `json:"run_id"`
		Status string `json:"status"`
		Report string `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Report != "" {
		t.Fatalf("运行中会话 /report 不得回旧终报，实得 %q", got.Report)
	}
}

// TestReportEndpointReturnsFinalReport 终态会话的终报照常返回（另一半契约）。
func TestReportEndpointReturnsFinalReport(t *testing.T) {
	s, _ := newFixture(t)
	final := "## 结论\n\n集群健康，无异常项。"
	sess := &model.Session{
		SessionID: "sess-done-1", CaseID: "c1", Entry: "chain", Status: model.SessionSucceeded,
		Creator: model.CreatorExtAPI + "server", PinnedExpert: chainSlug, FinalReport: final,
	}
	if err := s.db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	rec := do(t, s, http.MethodGet, "/v1/runs/sess-done-1/report", "tok-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200, got %d", rec.Code)
	}
	var got struct {
		Report string `json:"report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Report != final {
		t.Fatalf("终态会话应照常返回定稿报告，实得 %q", got.Report)
	}
}
