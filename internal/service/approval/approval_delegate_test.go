package approval

// 审批委派（批C3）单测：decision=delegate 校验链 + 事件/审计留痕 + 事件投影 DelegatedTo。
//
// 零 DDL 约束：委派事实只落两处既有出口——bq_event（approval_delegated 帧）与
// bq_audit_log（approval.delegate 动作），不加列、不改表。

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oekit/gormx/tenant"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

func delegateFixture(t *testing.T) (*ApprovalSvc, *gorm.DB) {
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
	svc := NewApprovalSvc(db, eventbus.New(), time.Minute, "test-secret")
	svc.SetAudit(audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{}))
	return svc, db
}

func seedDelegateUser(t *testing.T, db *gorm.DB, username, role string, disabled bool) {
	t.Helper()
	u := &model.User{Username: username, Role: role}
	if disabled {
		now := time.Now()
		u.DisabledAt = &now
	}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
}

// delegateSubmit 提审一张 risk=2（L1-L3 档）的 pending 审批单，提审人=creator。
func delegateSubmit(t *testing.T, svc *ApprovalSvc, caseID, creator string) string {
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
	sess := &model.Session{SessionID: "sess-" + caseID, CaseID: caseID, Creator: creator, Status: "waiting_approval"}
	step := &model.CaseStep{CaseID: caseID, SessionID: sess.SessionID, AgentSlug: "workflow/heal-plan", Status: "waiting_approval"}
	if err := svc.db.Create(step).Error; err != nil {
		t.Fatal(err)
	}
	// 提审走提审人桶（生产同款：引擎 ctx 自带 creator 桶；gormx v0.22 起裸 ctx
	// fail-closed，显式声明取代旧隐式回落；无谓词夹具下声明无副作用）。
	id, err := svc.Submit(tenant.NewContext(context.Background(), creator), sess, step, plan, 2, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// wantReqInvalid 断言错误为 400 + REQ_INVALID（委派校验链的契约口径）。
func wantReqInvalid(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("应被拒（err=nil）")
	}
	ce, ok := errcode.As(err)
	if !ok {
		t.Fatalf("应返回 CodedError: %v", err)
	}
	if ce.Code != errcode.ReqInvalid || ce.HTTPCode != 400 {
		t.Fatalf("应 400+REQ_INVALID: code=%s http=%d msg=%s", ce.Code, ce.HTTPCode, ce.Message)
	}
}

// wantAlreadyDecided 断言错误为 409 + APPROVAL_ALREADY_DECIDED。
func wantAlreadyDecided(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("应被拒（err=nil）")
	}
	ce, ok := errcode.As(err)
	if !ok {
		t.Fatalf("应返回 CodedError: %v", err)
	}
	if ce.Code != errcode.ApprovalAlreadyDecided || ce.HTTPCode != 409 {
		t.Fatalf("应 409+APPROVAL_ALREADY_DECIDED: code=%s http=%d msg=%s", ce.Code, ce.HTTPCode, ce.Message)
	}
}

// delegateEventCount 数 bq_event 里指向指定审批单的 approval_delegated 帧数。
func delegateEventCount(t *testing.T, db *gorm.DB, approvalID string) int {
	t.Helper()
	var evs []model.Event
	if err := db.Where("type = ?", events.KindApprovalDelegated).Find(&evs).Error; err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		var p map[string]any
		if json.Unmarshal(ev.Payload, &p) == nil && p["approval_id"] == approvalID {
			n++
		}
	}
	return n
}

// ① 合法委派：pending 保持、事件与审计落账、DelegatedTo 投影命中、被委派人后续 approved 成功。
func TestDelegateHappyPath(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false) // 提审人
	seedDelegateUser(t, db, "bob", auth.RoleUser, false)   // 被委派人（user 档持有 PermApprovalDecide）

	id := delegateSubmit(t, svc, "case-dlg1", "alice")

	a, err := svc.Delegate(ctx, id, "alice", "bob", "我休假，请 bob 代批")
	if err != nil {
		t.Fatalf("合法委派应成功: %v", err)
	}
	if a.Status != model.ApprovalPending {
		t.Fatalf("委派后状态应保持 pending: %s", a.Status)
	}
	if n := delegateEventCount(t, db, id); n != 1 {
		t.Fatalf("应落一条 approval_delegated 事件: n=%d", n)
	}
	var logs []model.AuditLog
	if err := db.Where("action = ?", "approval.delegate").Find(&logs).Error; err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Actor != "alice" || logs[0].ResourceID != id {
		t.Fatalf("审计应落 approval.delegate 一条（actor=alice）: %+v", logs)
	}
	var detail map[string]any
	if err := json.Unmarshal(logs[0].Detail, &detail); err != nil {
		t.Fatal(err)
	}
	if detail["delegate_to"] != "bob" {
		t.Fatalf("审计 detail.delegate_to 应为 bob: %v", detail["delegate_to"])
	}
	if got := svc.DelegatedTo(ctx, id); got != "bob" {
		t.Fatalf("DelegatedTo 投影应为 bob: %q", got)
	}

	// 被委派人后续批准成功。
	if ok, derr := svc.Decide(ctx, id, "approved", "bob", "代批同意", "", nil); derr != nil || !ok {
		t.Fatalf("被委派人 approved 应成功: ok=%v err=%v", ok, derr)
	}
	var after model.Approval
	db.Where("approval_id = ?", id).First(&after)
	if after.Status != model.ApprovalApproved || after.DecidedBy != "bob" {
		t.Fatalf("终态应为 approved（decided_by=bob）: %+v", after)
	}

	// 未委派过的单投影为空串（零值语义）。
	id2 := delegateSubmit(t, svc, "case-dlg2", "alice")
	if got := svc.DelegatedTo(ctx, id2); got != "" {
		t.Fatalf("未委派单 DelegatedTo 应为空: %q", got)
	}
}

// ② 自委派（to == from）→ 400 + REQ_INVALID。
func TestDelegateSelfRejected(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)

	id := delegateSubmit(t, svc, "case-dlg2s", "alice")
	_, err := svc.Delegate(ctx, id, "alice", "alice", "")
	wantReqInvalid(t, err)
	if n := delegateEventCount(t, db, id); n != 0 {
		t.Fatalf("被拒不落事件: n=%d", n)
	}
}

// ③ 目标无 PermApprovalDecide / 已停用 / 不存在 / 空目标 → 400 + REQ_INVALID（各形态
// 独立单据断言，互不污染）。
func TestDelegateTargetValidationCases(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)
	seedDelegateUser(t, db, "carol", auth.RoleViewer, false)
	seedDelegateUser(t, db, "dave", auth.RoleUser, true)

	cases := []struct {
		name string
		to   string
	}{
		{"无决策权(viewer)", "carol"},
		{"已停用", "dave"},
		{"不存在", "nobody"},
		{"空目标", " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := delegateSubmit(t, svc, "case-dlg3-"+tc.to, "alice")
			_, err := svc.Delegate(ctx, id, "alice", tc.to, "")
			wantReqInvalid(t, err)
			var after model.Approval
			db.Where("approval_id = ?", id).First(&after)
			if after.Status != model.ApprovalPending {
				t.Fatalf("被拒后状态应不动: %s", after.Status)
			}
		})
	}
}

// ④ L4 高危单禁止委派 → 400 + REQ_INVALID。
func TestDelegateL4Rejected(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)
	seedDelegateUser(t, db, "bob", auth.RoleUser, false)

	id := delegateSubmit(t, svc, "case-dlg4", "alice")
	db.Model(&model.Approval{}).Where("approval_id = ?", id).Update("risk_level", 4)

	_, err := svc.Delegate(ctx, id, "alice", "bob", "")
	wantReqInvalid(t, err)
	var after model.Approval
	db.Where("approval_id = ?", id).First(&after)
	if after.Status != model.ApprovalPending {
		t.Fatalf("被拒后状态应保持 pending: %s", after.Status)
	}
}

// ⑤ 非 pending 单不可委派 → 409 + APPROVAL_ALREADY_DECIDED。
func TestDelegateNonPendingRejected(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)
	seedDelegateUser(t, db, "bob", auth.RoleUser, false)

	// rejected 终态。
	id := delegateSubmit(t, svc, "case-dlg5", "alice")
	if ok, err := svc.Decide(ctx, id, "rejected", "alice", "不批", "", nil); err != nil || !ok {
		t.Fatalf("先拒一单失败: ok=%v err=%v", ok, err)
	}
	_, err := svc.Delegate(ctx, id, "alice", "bob", "")
	wantAlreadyDecided(t, err)

	// expired 终态同口径。
	id2 := delegateSubmit(t, svc, "case-dlg5e", "alice")
	db.Model(&model.Approval{}).Where("approval_id = ?", id2).
		Update("expires_at", time.Now().Add(-time.Second))
	svc.SweepExpired(ctx)
	_, err2 := svc.Delegate(ctx, id2, "alice", "bob", "")
	wantAlreadyDecided(t, err2)
}

// wantCands 候选名单断言单点（逐元素相等；升序确定序是 DelegateCandidates 的口径之一）。
func wantCands(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("候选 = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("候选 = %v, want %v（第 %d 位 %q≠%q）", got, want, i, got[i], want[i])
		}
	}
}

// ⑥ DelegateCandidates（批C4）：委派候选审批人名单口径——活跃（disabled_at IS NULL）
// + 持 auth.PermApprovalDecide（admin|user；viewer 档出局），排除 excludeUsers
// （调用方传 viewer.Identity 与提审人 CreatedBy）；username 升序确定序；空集回空
// 切片（JSON 序列化须为 [] 而非 null——403 data.candidates 的 wire 契约）。
func TestDelegateCandidates(t *testing.T) {
	ctx := context.Background()
	svc, db := delegateFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)   // 提审人（将被排除）
	seedDelegateUser(t, db, "bob", auth.RoleUser, false)     // user 档持 PermApprovalDecide
	seedDelegateUser(t, db, "carol", auth.RoleViewer, false) // viewer 档无 PermApprovalDecide
	seedDelegateUser(t, db, "dave", auth.RoleUser, true)     // 停用
	seedDelegateUser(t, db, "frank", auth.RoleAdmin, false)  // admin 持 PermApprovalDecide

	// 排除提审人 → 只剩活跃持档的 bob/frank（carol/dave 双过滤出局），升序确定序。
	cands, err := svc.DelegateCandidates(ctx, "alice")
	if err != nil {
		t.Fatalf("候选名单查询应成功: %v", err)
	}
	wantCands(t, cands, "bob", "frank")

	// 多值排除（viewer+CreatedBy 同人时去重交给调用方——名单语义只认排除集）。
	if cands, err = svc.DelegateCandidates(ctx, "alice", "bob"); err != nil {
		t.Fatalf("多值排除查询应成功: %v", err)
	}
	wantCands(t, cands, "frank")

	// 无排除 → 全量活跃持档名单。
	if cands, err = svc.DelegateCandidates(ctx); err != nil {
		t.Fatalf("无排除查询应成功: %v", err)
	}
	wantCands(t, cands, "alice", "bob", "frank")

	// 全排除 → 空集，且回**空切片非 nil**（wire 面契约：[] 而非 null）。
	if cands, err = svc.DelegateCandidates(ctx, "alice", "bob", "frank"); err != nil {
		t.Fatalf("全排除查询应成功: %v", err)
	}
	if cands == nil || len(cands) != 0 {
		t.Fatalf("全排除应回空切片非 nil: %#v", cands)
	}
}

// ── 隔离面（批C3 fix I-1：creator 谓词开启形态——handler 救援读所依赖的 svc 级事实）──

// delegateIsoFixture 在 delegateFixture 基础上挂 repo.EnableCreatorScope（isolation-on
// 实弹形态，uiopt 档 auth.isolation=true；批733 谓词回调不进测试夹具，须显式手挂——
// approval_decidesystem_test.go dsFixture 同款）。
func delegateIsoFixture(t *testing.T) (*ApprovalSvc, *gorm.DB) {
	t.Helper()
	svc, db := delegateFixture(t)
	repo.EnableCreatorScope(db)
	return svc, db
}

// TestDelegateCreatorScopeFacts creator 谓词开启下委派面的三条 svc 级事实（handler
// 救援读的设计依据，回归闸钉死防漂移）：
//  1. 委派人=提审人（alice 桶内）：Delegate 可达（属主行可见）；
//  2. 被委派人（bob 桶）视角：DelegatedTo 返回空串——投影内嵌的 bq_approval 行读被
//     谓词罩住，handler 必须以 WithoutScope 调它（事件表本身无 creator 列，跳桶即命中）；
//  3. bob 桶直调 svc.Decide：行读即 404（上游 store.Get 原样上抛）——被委派人在自己
//     桶里既读不到也批不了，handler 不救援则委派链在 404 处断裂。
func TestDelegateCreatorScopeFacts(t *testing.T) {
	svc, db := delegateIsoFixture(t)
	seedDelegateUser(t, db, "alice", auth.RoleUser, false)
	seedDelegateUser(t, db, "bob", auth.RoleUser, false)

	aliceCtx := tenant.NewContext(context.Background(), "alice")
	bobCtx := tenant.NewContext(context.Background(), "bob")

	id := delegateSubmit(t, svc, "case-dlg-iso", "alice")

	// 事实 1：提审人桶内委派可达。
	if _, err := svc.Delegate(aliceCtx, id, "alice", "bob", "iso 委派"); err != nil {
		t.Fatalf("提审人桶内委派应可达: %v", err)
	}
	if got := svc.DelegatedTo(tenant.WithoutScope(context.Background()), id); got != "bob" {
		t.Fatalf("跳桶投影应命中 bob: %q", got)
	}
	// 事实 2：被委派人桶内投影读被罩（handler 救援必须跳桶调用）。
	if got := svc.DelegatedTo(bobCtx, id); got != "" {
		t.Fatalf("bob 桶内投影读应被 creator 谓词罩成空串: %q", got)
	}
	// 事实 3：bob 桶直调决策 → 行不可见 404（deny 方向，存在性不泄露；批735 口径）。
	ok, err := svc.Decide(bobCtx, id, "approved", "bob", "", "", nil)
	if ok || err == nil || !repo.IsNotFound(err) {
		t.Fatalf("bob 桶内未救援的决策应 404 不可见: ok=%v err=%v", ok, err)
	}
	var after model.Approval
	// 验证读必须跳桶（夹具 db 已挂 creator 谓词，裸 ctx 落 default 桶读不到 alice 的行）。
	db.WithContext(tenant.WithoutScope(context.Background())).Where("approval_id = ?", id).First(&after)
	if after.Status != model.ApprovalPending {
		t.Fatalf("被拒决策不得改状态: %s", after.Status)
	}
}
