// error_code_contract_test.go — 批A3 高频与点名错误站点按 errcode 重发的端点级契约钉。
//
// 覆盖（task-A3-brief Step 1 五站点 + 交接口径④ CancelSession 跨副本受理）：
//   1. bindReq 400                      → REQ_INVALID
//   2. 会话 404（sessGuard 站点）         → SESSION_NOT_FOUND
//   3. GetSessionEvents SSE 429          → STREAM_QUOTA_EXCEEDED
//   4. Decide 409（条件更新零行）          → APPROVAL_ALREADY_DECIDED
//   5. 审批 403（非本人提审决策）          → APPROVAL_FORBIDDEN
//   6. CancelSession accepted=true（200） → error_code=CANCEL_ACCEPTED
//
// 全部走真 hertz 路由 + 隔离内存库（session_snapshot_handler_test.go 同款夹具范式）；
// 断言押 error_code 字段——改码前 mw.ErrorResp/mw.Fail 信封无该字段，用例必红。
package bianque

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// errCodeFixture 装会话+审批两个域的最小 deps 与真路由引擎，返回 svc/db/引擎。
func errCodeFixture(t *testing.T) (*service.SessionSvc, *service.ApprovalSvc, *gorm.DB, *server.Hertz) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	bus := eventbus.New()
	svc := service.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: bus}), nil)
	approvals := service.NewApprovalSvc(db, bus, time.Hour, "test-secret")
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Sessions: svc, Approvals: approvals}

	h := server.New()
	h.POST("/api/v1/sessions", CreateSession)
	h.GET("/api/v1/sessions/:session_id", GetSession)
	h.GET("/api/v1/sessions/:session_id/events", GetSessionEvents)
	h.POST("/api/v1/sessions/:session_id/cancel", CancelSession)
	h.POST("/api/v1/approvals/:approval_id/decide", Decide)
	// 登录态（role=user）变体：viewerOf 读上下文键，真实链路由 authn 中间件注入，
	// 测试用包装 handler 等价注入（快照夹具同款「绕过中间件直挂 handler」范式）。
	h.POST("/api/v1/test/approvals/:approval_id/decide", func(ctx context.Context, c *app.RequestContext) {
		c.Set(bianqueauth.OperatorContextKey, "bob")
		c.Set(bianqueauth.RoleContextKey, bianqueauth.RoleUser)
		Decide(ctx, c)
	})
	return svc, approvals, db, h
}

// createSess 建一个 alice 的测试会话（夹具公共步）。
func createSess(t *testing.T, svc *service.SessionSvc, input string) *model.Session {
	t.Helper()
	sess, err := svc.Create(context.Background(), "incident", input, "h1", "", "", "", "", "alice", identity.Viewer{Identity: "alice"})
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	return sess
}

// decideReq 发决策请求体 {"decision":"rejected"}（deny 方向，绕开 L4 短语/分离干扰）。
func decideReq(h *server.Hertz, path string) *ut.ResponseRecorder {
	return ut.PerformRequest(h.Engine, http.MethodPost, path,
		&ut.Body{Body: strings.NewReader(`{"decision":"rejected"}`), Len: 23},
		ut.Header{Key: "Content-Type", Value: "application/json"})
}

// TestErrorCodeSites 批A3 点名站点的 error_code 契约。
func TestErrorCodeSites(t *testing.T) {
	svc, _, db, h := errCodeFixture(t)

	// ── 站点 1：bindReq 400 → REQ_INVALID ──
	t.Run("bind_400_req_invalid", func(t *testing.T) {
		w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/sessions",
			&ut.Body{Body: strings.NewReader("{bad json"), Len: 9},
			ut.Header{Key: "Content-Type", Value: "application/json"})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("非法请求体应 400，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["error_code"] != "REQ_INVALID" {
			t.Fatalf("bindReq 400 应带 error_code=REQ_INVALID，信封: %#v", env)
		}
	})

	// ── 站点 2：会话 404 → SESSION_NOT_FOUND ──
	t.Run("session_404_session_not_found", func(t *testing.T) {
		w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/sessions/s-absent", nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("不存在会话应 404，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["error_code"] != "SESSION_NOT_FOUND" {
			t.Fatalf("会话 404 应带 error_code=SESSION_NOT_FOUND（不得落通用 NOT_FOUND），信封: %#v", env)
		}
	})

	// ── 站点 3：GetSessionEvents SSE 429 → STREAM_QUOTA_EXCEEDED ──
	t.Run("sse_429_stream_quota_exceeded", func(t *testing.T) {
		resetSSE()
		defer resetSSE()
		sess := createSess(t, svc, "sse 限流")
		// 先占满该身份的 SSE 配额（viewerOf 对 X-Client-ID 匿名合成 anon:<id>）。
		for i := 0; i < ssePerIdentityLimit; i++ {
			if !sseAcquire("anon:sse-client-x") {
				t.Fatalf("第 %d 条预热流应放行", i+1)
			}
		}
		w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/sessions/"+sess.SessionID+"/events", nil,
			ut.Header{Key: "X-Client-ID", Value: "sse-client-x"})
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("SSE 配额占满应 429，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["error_code"] != "STREAM_QUOTA_EXCEEDED" {
			t.Fatalf("SSE 429 应带 error_code=STREAM_QUOTA_EXCEEDED，信封: %#v", env)
		}
	})

	// ── 站点 4：Decide 409（非 pending 条件更新零行）→ APPROVAL_ALREADY_DECIDED ──
	t.Run("decide_409_already_decided", func(t *testing.T) {
		sess := createSess(t, svc, "decide 409")
		if err := repo.CreateApproval(t.Context(), db, &model.Approval{
			ApprovalID: "ap-decided", SessionID: sess.SessionID, CaseID: sess.CaseID, PlanHash: "plan-decided",
			RequestType: "kill", RiskLevel: 2, Status: model.ApprovalApproved, CreatedBy: "alice",
			ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("落已决策审批单: %v", err)
		}
		w := decideReq(h, "/api/v1/approvals/ap-decided/decide")
		if w.Code != http.StatusConflict {
			t.Fatalf("已决策审批单再决策应 409，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["error_code"] != "APPROVAL_ALREADY_DECIDED" {
			t.Fatalf("Decide 409 应带 error_code=APPROVAL_ALREADY_DECIDED，信封: %#v", env)
		}
	})

	// ── 站点 5：审批 403（登录态非提审人决策）→ APPROVAL_FORBIDDEN ──
	t.Run("approval_403_forbidden", func(t *testing.T) {
		sess := createSess(t, svc, "decide 403")
		if err := repo.CreateApproval(t.Context(), db, &model.Approval{
			ApprovalID: "ap-forbidden", SessionID: sess.SessionID, CaseID: sess.CaseID, PlanHash: "plan-forbidden",
			RequestType: "kill", RiskLevel: 2, Status: model.ApprovalPending, CreatedBy: "alice",
			ExpiresAt: time.Now().Add(time.Hour),
		}); err != nil {
			t.Fatalf("落待批审批单: %v", err)
		}
		// bob（role=user，持决策能力档）决策 alice 提审的审批单 → 预检 403。
		w := decideReq(h, "/api/v1/test/approvals/ap-forbidden/decide")
		if w.Code != http.StatusForbidden {
			t.Fatalf("非本人提审决策应 403，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["error_code"] != "APPROVAL_FORBIDDEN" {
			t.Fatalf("审批 403 应带 error_code=APPROVAL_FORBIDDEN，信封: %#v", env)
		}
	})

	// ── 站点 6（交接口径④）：CancelSession 跨副本受理 accepted=true → 200 + CANCEL_ACCEPTED ──
	t.Run("cancel_accepted_cancel_accepted", func(t *testing.T) {
		sess := createSess(t, svc, "cancel accepted")
		// 置 running 且本副本无编排句柄 ⇒ sched.Cancel 未命中 = 他副本编排中 ⇒ 受理态。
		if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
			Update("status", model.SessionRunning).Error; err != nil {
			t.Fatalf("置 running: %v", err)
		}
		w := ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/sessions/"+sess.SessionID+"/cancel", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("跨副本受理应 200，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env["code"] != float64(0) {
			t.Fatalf("受理信封 code 应为 0，实得 %v: %#v", env["code"], env)
		}
		if env["error_code"] != "CANCEL_ACCEPTED" {
			t.Fatalf("受理信封应带 error_code=CANCEL_ACCEPTED，信封: %#v", env)
		}
		if env["message"] != "accepted" {
			t.Fatalf("受理信封 message 应为 accepted，实得 %v", env["message"])
		}
		data, ok := env["data"].(map[string]any)
		if !ok || data["accepted"] != true {
			t.Fatalf("受理 data.accepted 应为 true，data: %#v", env["data"])
		}
	})
}
