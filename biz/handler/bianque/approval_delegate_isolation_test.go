package bianque

// 委派救援读隔离面回归闸（批C3 fix I-1）。
//
// I-1 判据背景：Decide handler 的委派救援读（isolation 开启时被委派人以 WithoutScope
// 续行的三条件逃生门）是安全关键路径——本文件在 **creator 谓词真挂**（repo.EnableCreatorScope，
// uiopt 档 auth.isolation=true 的实弹形态）的夹具上钉死两端行为：
//
//  (a) 探针例：未受委派的低权限用户对提审人的 pending 单 GET/decide 一律 404
//      （批735「by-ID 跨用户读 404 不泄露存在性」口径在委派救援路径旁保持不破）；
//  (b) 全链例：提审人建单 → HTTP decide=delegate 委派 → 被委派人 HTTP decide=approved
//      → 200 且终态 approved（救援读 + 跳桶条件更新全链真跑）。
//
// 位置说明：评审原指 approval_delegate_test.go（svc 层），但救援读本体在 handler——
// svc 包反向 import handler 会成环，回归闸必须压在代码所在层；svc 级三条设计依据事实
// 已在 internal/service/approval/approval_delegate_test.go TestDelegateCreatorScopeFacts
// 钉死，两层合围。
//
// 夹具范式：error_code_contract_test.go「包装 handler 等价注入」同款——身份键
// （OperatorContextKey/RoleContextKey）与租户桶（authn.tenantCtx 的 isolation-on
// 分支：admin→WithoutScope，登录主体→creator 桶）由测试中间件等价注入。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"github.com/oekit/gormx/tenant"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// delegateIsoHandlerFixture 装最小 deps + 真 hertz 路由（creator 谓词已注册），
// 返回「按身份发请求」的执行器。bq_user 三人：alice=提审人、bob=被委派人、
// carol=未受委派的第三方（均 user 档，持 PermApprovalDecide）。
func delegateIsoHandlerFixture(t *testing.T) (*service.ApprovalSvc, *gorm.DB, func(sub, role, method, path, body string) *ut.ResponseRecorder) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.CaseStep{}, &model.Approval{}, &model.Event{}, &model.User{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	repo.EnableCreatorScope(db) // I-1：isolation-on 实弹形态（批733 谓词；不挂则本闸空转）

	svc := service.NewApprovalSvc(db, eventbus.New(), time.Hour, "test-secret")
	svc.SetAudit(audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{}))
	for _, u := range []model.User{
		{Username: "alice", Role: bianqueauth.RoleUser},
		{Username: "bob", Role: bianqueauth.RoleUser},
		{Username: "carol", Role: bianqueauth.RoleUser},
	} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}

	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Approvals: svc}

	// isoAuthn 等价注入 authn 中间件的 isolation-on 形态（repo/tenant_scope.go 批733
	// tenantCtx：admin→WithoutScope；登录主体→creator 桶）。X-Test-Sub/X-Test-Role
	// 是 JWT sub/role 的测试投影（快照夹具「包装 handler 等价注入」范式）。
	isoAuthn := func(next app.HandlerFunc) app.HandlerFunc {
		return func(ctx context.Context, c *app.RequestContext) {
			sub, role := string(c.GetHeader("X-Test-Sub")), string(c.GetHeader("X-Test-Role"))
			if sub == "" {
				next(ctx, c)
				return
			}
			c.Set(bianqueauth.OperatorContextKey, sub)
			c.Set(bianqueauth.RoleContextKey, role)
			if role == bianqueauth.RoleAdmin {
				ctx = tenant.WithoutScope(ctx)
			} else {
				ctx = tenant.NewContext(ctx, sub)
			}
			next(ctx, c)
		}
	}
	h := server.New()
	h.GET("/api/v1/approvals/:approval_id", isoAuthn(GetApproval))
	h.POST("/api/v1/approvals/:approval_id/decide", isoAuthn(Decide))

	return svc, db, func(sub, role, method, path, body string) *ut.ResponseRecorder {
		hdrs := []ut.Header{
			{Key: "Content-Type", Value: "application/json"},
			{Key: "X-Test-Sub", Value: sub},
			{Key: "X-Test-Role", Value: role},
		}
		if body == "" {
			return ut.PerformRequest(h.Engine, method, path, nil, hdrs...)
		}
		return ut.PerformRequest(h.Engine, method, path, &ut.Body{Body: strings.NewReader(body), Len: len(body)}, hdrs...)
	}
}

// delegateIsoSubmit 提审一张 alice 的 risk=2 pending 单（夹具写面走 WithoutScope：
// 编排/种子写目标由结构显式定位——repo/tenant_scope.go 逃生门纪律，不影响谓词断言面）。
func delegateIsoSubmit(t *testing.T, db *gorm.DB, svc *service.ApprovalSvc) string {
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
	sess := &model.Session{SessionID: "sess-iso-dlg", CaseID: "case-iso-dlg", Creator: "alice", Status: "waiting_approval"}
	step := &model.CaseStep{CaseID: sess.CaseID, SessionID: sess.SessionID, AgentSlug: "workflow/heal-plan", Status: "waiting_approval"}
	if err := db.WithContext(tenant.WithoutScope(context.Background())).Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(tenant.WithoutScope(context.Background())).Create(step).Error; err != nil {
		t.Fatal(err)
	}
	id, err := svc.Submit(tenant.NewContext(context.Background(), "alice"), sess, step, plan, 2, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// envelopeOf 取响应信封（{code, error_code, data, message}）。
func envelopeOf(t *testing.T, w *ut.ResponseRecorder) map[string]any {
	t.Helper()
	var env map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是 JSON 信封: %v %s", err, w.Body.String())
	}
	return env
}

// (a) 探针例：未受委派的 carol 对提审人的 pending 单 GET 详情与 decide 决策一律 404
// ——委派救援读不得打开「枚举他人审批单」的口子（批735 存在性不泄露口径保持）。
func TestDelegateRescueProbeStays404(t *testing.T) {
	svc, db, do := delegateIsoHandlerFixture(t)
	id := delegateIsoSubmit(t, db, svc)

	// GET 详情：carol 桶读不到 → 404。
	if w := do("carol", bianqueauth.RoleUser, http.MethodGet, "/api/v1/approvals/"+id, ""); w.Code != http.StatusNotFound {
		t.Fatalf("未受委派用户 GET 他人审批单应 404，实得 %d: %s", w.Code, w.Body.String())
	}
	// decide：能力闸（user 持 PermApprovalDecide）过后行读仍不可见 → 救援三条件不齐 → 原始 404。
	w := do("carol", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+id+"/decide", `{"decision":"rejected"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("未受委派用户 decide 他人审批单应 404，实得 %d: %s", w.Code, w.Body.String())
	}
	if env := envelopeOf(t, w); env["code"] != float64(404) {
		t.Fatalf("404 信封 code 应透传 404: %#v", env)
	}
	// 单据未被动过（终态/备注零写）。
	var a model.Approval
	db.WithContext(tenant.WithoutScope(context.Background())).Where("approval_id = ?", id).First(&a)
	if a.Status != model.ApprovalPending || a.DecidedBy != "" {
		t.Fatalf("探针被拒后单据应原样: status=%s decided_by=%q", a.Status, a.DecidedBy)
	}

}

// (b) 全链例：提审人建单 → HTTP decide=delegate（含首尾空白 delegate_to，M-1 归一）
// → 被委派人 HTTP decide=approved → 200 且终态 approved——救援读（三条件齐 →
// WithoutScope 续行）与跳桶条件更新全链真跑。
func TestDelegateRescueFullChain(t *testing.T) {
	svc, db, do := delegateIsoHandlerFixture(t)
	id := delegateIsoSubmit(t, db, svc)

	// 提审人委派（alice 桶内属主闸直过）：200 + status=pending + delegated_to 归一回显。
	w := do("alice", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+id+"/decide",
		`{"decision":"delegate","delegate_to":"  bob  ","note":"休假代批"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("提审人委派应 200，实得 %d: %s", w.Code, w.Body.String())
	}
	data, _ := envelopeOf(t, w)["data"].(map[string]any)
	if data["status"] != model.ApprovalPending {
		t.Fatalf("委派后 status 应保持 pending: %#v", data)
	}
	if data["delegated_to"] != "bob" {
		t.Fatalf("delegated_to 应 TrimSpace 归一回显 bob: %#v", data["delegated_to"])
	}

	// 被委派人决策（bob 桶 → 救援读三条件齐 → 跳桶续行）：200 + status=approved。
	w = do("bob", bianqueauth.RoleUser, http.MethodPost, "/api/v1/approvals/"+id+"/decide",
		`{"decision":"approved","note":"代批同意"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("被委派人 decide 应 200（救援读放行），实得 %d: %s", w.Code, w.Body.String())
	}
	if data, _ = envelopeOf(t, w)["data"].(map[string]any); data["status"] != model.ApprovalApproved {
		t.Fatalf("decide 响应 status 应 approved: %#v", data)
	}
	// 终态行核验：approved + decided_by=bob（条件更新真落行）。
	var a model.Approval
	db.WithContext(tenant.WithoutScope(context.Background())).Where("approval_id = ?", id).First(&a)
	if a.Status != model.ApprovalApproved || a.DecidedBy != "bob" {
		t.Fatalf("终态应 approved/bob: status=%s decided_by=%q", a.Status, a.DecidedBy)
	}
	// 审计链留痕（Delegate 段）。
	var n int64
	db.Model(&model.AuditLog{}).Where("action = ?", "approval.delegate").Count(&n)
	if n != 1 {
		t.Fatalf("委派审计应恰一条: n=%d", n)
	}
}
