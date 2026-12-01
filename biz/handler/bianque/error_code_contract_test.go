// error_code_contract_test.go — error_code 响应契约面的端点级契约钉。
//
// 批A3（TestErrorCodeSites）：高频与点名错误站点按 errcode 重发的五站点
// + 交接口径④ CancelSession 跨副本受理：
//  1. bindReq 400                      → REQ_INVALID
//  2. 会话 404（sessGuard 站点）         → SESSION_NOT_FOUND
//  3. GetSessionEvents SSE 429          → STREAM_QUOTA_EXCEEDED
//  4. Decide 409（条件更新零行）          → APPROVAL_ALREADY_DECIDED
//  5. 审批 403（非本人提审决策）          → APPROVAL_FORBIDDEN
//  6. CancelSession accepted=true（200） → error_code=CANCEL_ACCEPTED
//
// 批A6（TestErrorCodeEnvelopeContract）：表驱动钉死全必选码线缆形态——
// A1/A2 定稿的 12 个必选码逐一断言 {code, error_code, data, message, trace_id}
// 五段 wire，含防二次包壳（无嵌套 data.code）与 BizCode 4090 族透传
// （业务码出现在信封 code 字段的分离形态）。
//
// 全部走真 hertz 路由 + 隔离内存库（session_snapshot_handler_test.go 同款夹具范式）；
// 断言押 error_code 字段——改码前 mw.ErrorResp/mw.Fail 信封无该字段，用例必红。
package bianque

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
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

// ── 批C4：审批分离闸 403 的 data 契约（can_delegate + 候选审批人名单）──

// c4Submit 走真实 Submit 管道落一张 alice 的 risk=risk pending 单（creator 谓词实弹
// 形态：会话/步骤种子写走 WithoutScope、提审走 alice 桶——approval_delegate_isolation_
// test.go delegateIsoSubmit 同款；分离闸的提审前置自检由夹具里的 frank 满足）。
func c4Submit(t *testing.T, db *gorm.DB, svc *service.ApprovalSvc, caseID string, risk int) string {
	t.Helper()
	plan := &protocol.Report{
		AgentName: "自愈方案Agent", Domain: "自愈方案",
		Symptom: "检测对象：localhost。服务异常。", Conclusion: "需重启服务",
		Recommendation: &protocol.Rec{
			Action: protocol.ActionKillAndRestart, Steps: protocol.StringList{"systemctl restart demo"},
			RequiresApproval: true,
		},
		RequestType: "restart", Risk: "服务中断数秒", Rollback: "再次启动",
		Confidence: protocol.ConfidenceHigh, Summary: "重启方案", Decision: protocol.DecisionPending, Scope: "in",
	}
	sess := &model.Session{SessionID: "sess-" + caseID, CaseID: caseID, Creator: "alice", Status: "waiting_approval"}
	step := &model.CaseStep{CaseID: caseID, SessionID: sess.SessionID, AgentSlug: "workflow/heal-plan", Status: "waiting_approval"}
	if err := db.WithContext(tenant.WithoutScope(context.Background())).Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(tenant.WithoutScope(context.Background())).Create(step).Error; err != nil {
		t.Fatal(err)
	}
	id, err := svc.Submit(tenant.NewContext(context.Background(), "alice"), sess, step, plan, risk, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// c4AssertPayload 403 data 契约断言单点：can_delegate 布尔值 + candidates 精确列表。
// 回信封便于调用方续断言 message 等字段。
func c4AssertPayload(t *testing.T, w *ut.ResponseRecorder, wantCanDelegate bool, wantCandidates ...string) map[string]any {
	t.Helper()
	if w.Code != http.StatusForbidden {
		t.Fatalf("分离闸下本人批本人单应 403，实得 %d: %s", w.Code, w.Body.String())
	}
	env := envelopeOf(t, w)
	if env["error_code"] != "APPROVAL_FORBIDDEN" {
		t.Fatalf("403 应带 error_code=APPROVAL_FORBIDDEN，信封: %#v", env)
	}
	data, ok := env["data"].(map[string]any)
	if !ok {
		t.Fatalf("403 data 应为对象（wire 面不得为 null）: %#v", env)
	}
	if data["can_delegate"] != wantCanDelegate {
		t.Fatalf("can_delegate = %v, want %v: %#v", data["can_delegate"], wantCanDelegate, data)
	}
	raw, ok := data["candidates"].([]any)
	if !ok {
		t.Fatalf("candidates 应为数组（空集须 [] 而非 null）: %#v", data)
	}
	if len(raw) != len(wantCandidates) {
		t.Fatalf("candidates = %v, want %v: %#v", raw, wantCandidates, data)
	}
	for i, v := range raw {
		if s, _ := v.(string); s != wantCandidates[i] {
			t.Fatalf("candidates[%d] = %v, want %q: %#v", i, v, wantCandidates[i], data)
		}
	}
	return env
}

// TestApprovalForbiddenDelegatePayload 批C4：审批分离闸 403 附 can_delegate + 候选名单。
//
// 判据（brief Step 1）：分离模式下普通用户批本人 L2 单 → 403+APPROVAL_FORBIDDEN+
// data.can_delegate==true+candidates 仅含持 PermApprovalDecide 的其他活跃用户（不含
// 本人与 CreatedBy/viewer，停用出局）；同场景 L4 单 → can_delegate==false+candidates:[]。
// 另钉两条纪律：
//  1. 候选名单是信息暴露面——只进 403 data，不进任何 GET 面（救援读同纪律）；
//  2. 「可转交」承诺必须真实可达——alice 按名单 delegate→bob 200，bob 代批 approved
//     200（分离闸对 decision=delegate 放行，审批分离语义不被绕开：实际决策人≠提审人）。
func TestApprovalForbiddenDelegatePayload(t *testing.T) {
	svc, db, do := delegateIsoHandlerFixture(t)
	svc.SetRequireSeparateApprover(true)

	// 补种子（夹具已有 alice/bob/carol 三个活跃 user 档）：dave=停用、eve=viewer 档
	//（无 PermApprovalDecide）、frank=admin（持档）。期望候选=bob,carol,frank。
	disabledAt := time.Now()
	for _, u := range []model.User{
		{Username: "dave", Role: bianqueauth.RoleUser, DisabledAt: &disabledAt},
		{Username: "eve", Role: bianqueauth.RoleViewer},
		{Username: "frank", Role: bianqueauth.RoleAdmin},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}

	idL2 := c4Submit(t, db, svc, "case-c4-l2", 2)
	idL4 := c4Submit(t, db, svc, "case-c4-l4", 4)

	// L2：alice 批本人单 → 403 + can_delegate=true + candidates=[bob carol frank]。
	w := do("alice", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+idL2+"/decide", `{"decision":"rejected"}`)
	env := c4AssertPayload(t, w, true, "bob", "carol", "frank")
	// 文案换「无权限决策，可转交」语义（批C4：不再是无出路的死锁文案）。
	if msg, _ := env["message"].(string); !strings.Contains(msg, "转交") {
		t.Fatalf("L2 403 文案应含「可转交」语义: %q", msg)
	}

	// 信息暴露纪律：候选名单不进 GET 面（详情响应无 candidates 键）。
	wg := do("alice", bianqueauth.RoleUser, http.MethodGet, "/api/v1/approvals/"+idL2, "")
	if wg.Code != http.StatusOK {
		t.Fatalf("提审人 GET 本人单应 200，实得 %d: %s", wg.Code, wg.Body.String())
	}
	if gdata, ok := envelopeOf(t, wg)["data"].(map[string]any); ok {
		if _, has := gdata["candidates"]; has {
			t.Fatalf("GET 面不得透出 candidates: %#v", gdata)
		}
	}

	// L4：委派红线（svc.Delegate 同源）→ can_delegate=false + candidates=[]（名单不透出，
	// 高危单不给「可转交」误导信号）。
	w = do("alice", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+idL4+"/decide", `{"decision":"rejected"}`)
	c4AssertPayload(t, w, false)

	// 「可转交」真实可达：alice 委派给候选 bob → 200；bob 代批 approved → 200 终态。
	w = do("alice", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+idL2+"/decide",
		`{"decision":"delegate","delegate_to":"bob","note":"转交代批"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("提审人按候选名单转交应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	w = do("bob", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+idL2+"/decide",
		`{"decision":"approved","note":"代批同意"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("被转交人代批应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	if data, ok := envelopeOf(t, w)["data"].(map[string]any); !ok || data["status"] != model.ApprovalApproved {
		t.Fatalf("代批后 status 应 approved: %#v", envelopeOf(t, w))
	}
	// L4 单即使放行了 delegate 决策字面量，svc 校验链仍拒（红线单源在 svc 层）。
	w = do("alice", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+idL4+"/decide",
		`{"decision":"delegate","delegate_to":"bob"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("L4 单委派应 400（svc 红线），实得 %d: %s", w.Code, w.Body.String())
	}
}

// assertCodedWire 批A6 线缆断言单点（表驱动全行共用）：HTTP 状态、信封 code
// （含 BizCode 透传形态：bodyCode!=0 时业务码出现在信封 code 字段）、error_code
// 钉死值、message/trace_id/data 四段在场，以及**无嵌套 data.code**——
// ResponseMiddleware 跳过包壳的机制行为已由 A2 专项测试
// （TestCodedErrorRespNoDoubleWrapByResponseMiddleware）钉死，本断言押真路由线缆形态。
func assertCodedWire(t *testing.T, w *ut.ResponseRecorder, wantStatus int, wantCode errcode.Code, wantBodyCode int) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d: %s", w.Code, wantStatus, w.Body.String())
	}
	env := decodeEnvelope(t, w.Body.Bytes())
	if wantBodyCode == -1 {
		wantBodyCode = wantStatus // -1 哨兵：信封 code 与 HTTP 状态同值（0 与 BizCode 分离形态是合法显式值，不可作缺省）
	}
	if got, ok := env["code"].(float64); !ok || got != float64(wantBodyCode) {
		t.Fatalf("信封 code = %v, want %d: %#v", env["code"], wantBodyCode, env)
	}
	if env["error_code"] != string(wantCode) {
		t.Fatalf("error_code = %v, want %s: %#v", env["error_code"], wantCode, env)
	}
	if msg, ok := env["message"].(string); !ok || msg == "" {
		t.Fatalf("message 应为非空字符串: %#v", env)
	}
	if _, ok := env["trace_id"]; !ok {
		t.Fatalf("trace_id 字段应在场（五段 wire）: %#v", env)
	}
	if _, ok := env["data"]; !ok {
		t.Fatalf("data 字段应在场（显式 null 亦算在场）: %#v", env)
	}
	if nested, ok := env["data"].(map[string]any); ok {
		if _, hasCode := nested["code"]; hasCode {
			t.Fatalf("二次包壳：data 内嵌套 code 字段: %#v", env)
		}
	}
}

// TestErrorCodeEnvelopeContract 批A6 表驱动钉死全必选码线缆形态（A1/A2 定稿 12 必选码
// + INTERNAL_ERROR 兜底 + 恢复面 BizCode 透传形态）。有确定性端点的码走真实站点真选路链
// （含 4090=已终态会话二次 cancel：CancelSession→failSessionCoded→failCoded；
// UNAUTHORIZED=Login 失败桥 user_svc NewUnauthorizedError→FromBizError；
// PAGINATION_INVALID_COMBINATION=events before+after 同传真站点，批B4 接线后由探针
// 换真链——A6 评审 M-1）；无确定性站点的形态经探针路由按生产同款调用形打真线缆——
// 4091/4092 真站点在竞态窗分支（session_svc.go:538 ErrInFlight / :492 ErrStaleState、
// session_input.go:160/249）无法确定性驱动；cmd metrics 闸端到端另见 run_http_test.go。
func TestErrorCodeEnvelopeContract(t *testing.T) {
	svc, _, db, h := errCodeFixture(t)

	// ── 探针路由（仅本测试注册；各 case 与生产站点同调用形）──
	// encoding 契约单源=writeCodedErrorResp：探针钉「码 × 调用形」的线缆编码，
	// 生产站点接线后（B4 已换真链/恢复面端点/metrics 闸）线缆形态不变即契约不破。
	h.POST("/api/v1/test/coded-exit", func(ctx context.Context, c *app.RequestContext) {
		switch c.Query("probe") {
		case "biz4091": // 真站点在竞态窗分支（session_svc.go:538），无法确定性驱动 → 探针钉编码形态
			failCoded(ctx, c, service.ErrInFlight("他副本编排中，信号未命中"))
		case "biz4092": // 真站点在竞态窗分支（session_svc.go:492 cancelRaceOutcome），同上
			failCoded(ctx, c, service.ErrStaleState("状态已翻动，请重取后重试"))
		case "unauthorized": // 生产站点=cmd/bianque/run_http.go:232 metrics 令牌闸（端到端断言见 run_http_test.go 批A6 增补）
			codedErrorResp(c, http.StatusUnauthorized, errcode.Unauthorized, "metrics 抓取需令牌（security.metrics_token）", nil)
		default: // 未分类裸 error → 500 兜底（顺带钉 INTERNAL_ERROR 线缆形态）
			failCoded(ctx, c, errors.New("unknown probe"))
		}
	})
	// 分享读者形态（operator 注入 + role=anonymous）打 Decide → blockedShareReader
	// 403 FORBIDDEN（common.go:185 通用 403 码站点；先于审批查找，ID 任意）。
	h.POST("/api/v1/test/share/approvals/:approval_id/decide", func(ctx context.Context, c *app.RequestContext) {
		c.Set(bianqueauth.OperatorContextKey, "carol")
		c.Set(bianqueauth.RoleContextKey, bianqueauth.RoleAnonymous)
		Decide(ctx, c)
	})
	// 匿名预鉴权 per-IP 限流面（anonlimit.go AnonIPRateGuard 单源）：阈值 1，第 2 请求必 429。
	// 路径须落在 anonLimitPrefixes 族内（/api/v1/shares/），否则守卫直通不耗桶。
	deps.TrustedProxies = []string{"0.0.0.0/0"} // 采信 XFF → 分桶 key 钉死为 9.9.9.9（与 anonlimit_test 同款，cleanup 还原）
	t.Cleanup(func() { deps.TrustedProxies = nil })
	h.GET("/api/v1/shares/:token", AnonIPRateGuard(1), func(ctx context.Context, c *app.RequestContext) {
		c.JSON(http.StatusOK, map[string]any{"ok": true})
	})
	// 用户可用面 503 真站点（GetMyAssetSurface；夹具 deps.AssetScopes=nil，deps.Authn=nil
	// → requireLogin 放行兼容形态）。
	h.GET("/api/v1/me/asset-surface", GetMyAssetSurface)
	// UNAUTHORIZED 桥真站点（批A6 fix I-2）：Login 失败（不存在用户/坏口令 → user_svc
	// NewUnauthorizedError → failCoded→FromBizError → 401+UNAUTHORIZED）。audit 未注入
	// = Record typed-nil no-op（留痕降级安全）。
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatalf("migrate user: %v", err)
	}
	oldUsers := deps.Users
	deps.Users = service.NewUserSvc(db, time.Hour)
	t.Cleanup(func() { deps.Users = oldUsers })
	h.POST("/api/v1/auth/login", Login)

	// ── 夹具数据 ──
	sess := createSess(t, svc, "批A6 契约面")
	// 4090 真站点夹具（批A6 fix I-1）：已终态（failed）会话 → svc.Cancel default 分支
	// ErrNoPending（session_svc.go:570）。
	sessDone := createSess(t, svc, "批A6 4090 真站点")
	if err := db.Model(&model.Session{}).Where("session_id = ?", sessDone.SessionID).
		Update("status", model.SessionFailed).Error; err != nil {
		t.Fatalf("置 failed（终态）: %v", err)
	}
	if err := repo.CreateApproval(t.Context(), db, &model.Approval{
		ApprovalID: "ap-a6-decided", SessionID: sess.SessionID, CaseID: sess.CaseID, PlanHash: "plan-a6",
		RequestType: "kill", RiskLevel: 2, Status: model.ApprovalApproved, CreatedBy: "alice",
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("落已决策审批单: %v", err)
	}
	if err := repo.CreateApproval(t.Context(), db, &model.Approval{
		ApprovalID: "ap-a6-pending", SessionID: sess.SessionID, CaseID: sess.CaseID, PlanHash: "plan-a6",
		RequestType: "kill", RiskLevel: 2, Status: model.ApprovalPending, CreatedBy: "alice",
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("落待批审批单: %v", err)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("status", model.SessionRunning).Error; err != nil {
		t.Fatalf("置 running（CANCEL_ACCEPTED 受理态）: %v", err)
	}

	cases := []struct {
		name         string
		hit          func(t *testing.T) *ut.ResponseRecorder
		wantStatus   int
		wantCode     errcode.Code
		wantBodyCode int // -1=与 HTTP 状态同值（哨兵）；0=受理语义（code:0）；正数=BizCode 透传形态
	}{
		// ── 设计点名业务码 ──
		{"session_404_session_not_found", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/sessions/s-a6-absent", nil)
		}, http.StatusNotFound, errcode.SessionNotFound, -1},
		{"decide_409_already_decided", func(t *testing.T) *ut.ResponseRecorder {
			return decideReq(h, "/api/v1/approvals/ap-a6-decided/decide")
		}, http.StatusConflict, errcode.ApprovalAlreadyDecided, -1},
		{"approval_403_forbidden", func(t *testing.T) *ut.ResponseRecorder {
			return decideReq(h, "/api/v1/test/approvals/ap-a6-pending/decide") // bob 决策 alice 提审 → 属主预检拒
		}, http.StatusForbidden, errcode.ApprovalForbidden, -1},
		{"sse_429_stream_quota_exceeded", func(t *testing.T) *ut.ResponseRecorder {
			resetSSE()
			defer resetSSE()
			for i := 0; i < ssePerIdentityLimit; i++ { // 占满 anon:a6-sse 的 SSE 配额
				if !sseAcquire("anon:a6-sse") {
					t.Fatalf("第 %d 条预热流应放行", i+1)
				}
			}
			return ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/sessions/"+sess.SessionID+"/events", nil,
				ut.Header{Key: "X-Client-ID", Value: "a6-sse"})
		}, http.StatusTooManyRequests, errcode.StreamQuotaExceeded, -1},
		{"anonlimit_429_rate_limited", func(t *testing.T) *ut.ResponseRecorder {
			ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/shares/a6tok", nil, // 第 1 请求消费配额（200）
				ut.Header{Key: "X-Forwarded-For", Value: "9.9.9.9"})
			return ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/shares/a6tok", nil, // 第 2 请求达阈 429
				ut.Header{Key: "X-Forwarded-For", Value: "9.9.9.9"})
		}, http.StatusTooManyRequests, errcode.RateLimited, -1},
		{"cancel_accepted_200", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/sessions/"+sess.SessionID+"/cancel", nil)
		}, http.StatusOK, errcode.CancelAccepted, 0}, // 受理信封：HTTP 200 且信封 code=0（bodyCode 显式钉 0）

		// ── 高频通用码 ──
		{"bind_400_req_invalid", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/sessions",
				&ut.Body{Body: strings.NewReader("{bad json"), Len: 9},
				ut.Header{Key: "Content-Type", Value: "application/json"})
		}, http.StatusBadRequest, errcode.ReqInvalid, -1},
		// PAGINATION_INVALID_COMBINATION 真站点（批B4 换真链，A6 评审 M-1）：events
		// before+after 同传 → parseSessionEventsQuery → failCoded 真选路链出线缆。
		{"pagination_400_events_before_after", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodGet,
				"/api/v1/sessions/"+sess.SessionID+"/events?format=json&before=10&after=5", nil)
		}, http.StatusBadRequest, errcode.PaginationInvalidCombination, -1},
		// 真站点=GetMyAssetSurface（bianque_api.go:6787 处 AssetScopes nil → codedRespOfStatus）
		// ——走 codeByHTTP 503→DEPENDENCY_UNAVAILABLE 桥接出口，与 codedErrorResp 直发站点
		// 同一编码单源。503 档另一点名站点 GetSessionEvents Hub-nil（bianque_api.go:375）
		// 的调用点在 hertzsse.NewStream 急劫持响应写手之后，ut 无连接写手必 panic（实测）；
		// 生产真机线缆不受影响（JSONRender 无条件覆写 Content-Type=application/json，
		// 状态/信封原样）——真站点线缆验证挂账真传输层 e2e。
		{"asset_surface_503_dependency_unavailable", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/me/asset-surface", nil)
		}, http.StatusServiceUnavailable, errcode.DependencyUnavailable, -1},
		{"share_reader_403_forbidden", func(t *testing.T) *ut.ResponseRecorder {
			return decideReq(h, "/api/v1/test/share/approvals/ap-a6-pending/decide") // carol(share-reader) → blockedShareReader
		}, http.StatusForbidden, errcode.Forbidden, -1},
		{"approval_absent_404_not_found", func(t *testing.T) *ut.ResponseRecorder {
			return decideReq(h, "/api/v1/test/approvals/ap-a6-absent/decide") // bob Get 不存在审批单 → repo getOr404 404 桥接
		}, http.StatusNotFound, errcode.NotFound, -1},
		{"unauthorized_401_probe", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/test/coded-exit?probe=unauthorized", nil)
		}, http.StatusUnauthorized, errcode.Unauthorized, -1},
		{"internal_error_500_probe", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/test/coded-exit", nil) // 未分类裸 error → 500 兜底
		}, http.StatusInternalServerError, errcode.InternalError, -1},

		// ── BizCode 透传形态（恢复面冲突族：HTTP 409 恒定，信封 code=业务码）──
		// 4090 真站点（批A6 fix I-1）：已终态会话二次 cancel → svc.Cancel default 分支
		// ErrNoPending（session_svc.go:570）→ CancelSession→failSessionCoded 真选路链出线缆。
		{"cancel_terminal_409_biz_4090", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/sessions/"+sessDone.SessionID+"/cancel", nil)
		}, http.StatusConflict, errcode.Conflict, 4090},
		{"biz_4091_in_flight", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/test/coded-exit?probe=biz4091", nil)
		}, http.StatusConflict, errcode.Conflict, 4091},
		{"biz_4092_stale_state", func(t *testing.T) *ut.ResponseRecorder {
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/test/coded-exit?probe=biz4092", nil)
		}, http.StatusConflict, errcode.Conflict, 4092},

		// ── UNAUTHORIZED 桥真站点（批A6 fix I-2）：不存在用户登录失败 → user_svc
		// NewUnauthorizedError（user_svc.go:284）→ failCoded→FromBizError 401 桥形态。
		{"login_fail_401_unauthorized", func(t *testing.T) *ut.ResponseRecorder {
			body := `{"username":"ghost-a6","password":"wrong-a6"}`
			return ut.PerformRequest(h.Engine, http.MethodPost, "/api/v1/auth/login",
				&ut.Body{Body: strings.NewReader(body), Len: len(body)},
				ut.Header{Key: "Content-Type", Value: "application/json"})
		}, http.StatusUnauthorized, errcode.Unauthorized, -1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertCodedWire(t, tc.hit(t), tc.wantStatus, tc.wantCode, tc.wantBodyCode)
		})
	}
}
