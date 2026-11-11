// 唤醒时的授权重校验（批次五百二十六，方案 §3.3）。
//
// 判据打在**落库状态与事件**上，而不是返回值上：方案原话是「重校验失败 ⇒ 会话保持
// 结束 + 事件落一条 mandate_revoked，不静默放行」。所以每条用例都要问两件事——
// 会话有没有被重开（副作用）、事件有没有落（可观测）。
package session

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var mandateViewer = identity.Viewer{Identity: "u1", Role: "user"}

func mandateSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.SessionCompact{}, &model.CaseStep{}, &model.Event{}, &model.Mandate{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()})
	return NewSessionSvc(db, sched, nil), db
}

// formSurface 装配一版策略面（roles 里放什么词由用例决定）。
func formSurface(t *testing.T, words ...string) policyver.Surface {
	t.Helper()
	perms := make([]auth.Permission, 0, len(words))
	for _, w := range words {
		perms = append(perms, auth.Permission(w))
	}
	s := policyver.Surface{
		Roles:     map[string][]auth.Permission{"scheduler": perms},
		Admission: admission.Config{},
		Guards:    policyver.Guards{AuthEnabled: true, IsolationEnabled: true},
	}
	policyver.Set(s)
	t.Cleanup(policyver.Reset)
	return s
}

func facetsOf(t *testing.T, s policyver.Surface, fs ...policyver.Facet) string {
	t.Helper()
	vs := s.FacetVersions()
	out := map[string]string{}
	for _, f := range fs {
		out[string(f)] = vs[f].String()
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	return string(b)
}

func seedTerminal(t *testing.T, db *gorm.DB, sessionID string) {
	t.Helper()
	if err := db.Create(&model.Session{
		SessionID: sessionID, CaseID: "c1", Entry: "incident", Host: "localhost",
		Status: model.SessionSucceeded, Creator: "u1", FinalReport: "上一轮结论",
	}).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
}

func sessionStatus(t *testing.T, db *gorm.DB, sessionID string) string {
	t.Helper()
	var s model.Session
	if err := db.Where("session_id = ?", sessionID).Take(&s).Error; err != nil {
		t.Fatalf("读会话失败: %v", err)
	}
	return s.Status
}

func eventCount(t *testing.T, db *gorm.DB, sessionID, typ string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&model.Event{}).Where("session_id = ? AND type = ?", sessionID, typ).Count(&n).Error; err != nil {
		t.Fatalf("数事件失败: %v", err)
	}
	return n
}

// TestWakeWithoutMandateIsAllowedButVisible 没有快照（存量/非接单入口）⇒ 放行 + 显形。
func TestWakeWithoutMandateIsAllowedButVisible(t *testing.T) {
	formSurface(t, "session:read")
	svc, db := mandateSvc(t)
	seedTerminal(t, db, "s-absent")

	if _, _, err := svc.InjectInput(context.Background(), "s-absent", "继续", false, mandateViewer); err != nil {
		t.Fatalf("无快照时必须放行（否则存量会话全废），got %v", err)
	}
	if got := sessionStatus(t, db, "s-absent"); got != model.SessionCreated {
		t.Fatalf("放行后应重开为 created，got %q", got)
	}
	if n := eventCount(t, db, "s-absent", EventMandateWeak); n != 1 {
		t.Fatalf("必须留一条 mandate_weak（否则就是静默放行），got %d", n)
	}
}

// TestWakeRevokedMandateIsRefusedAndSideEffectFree 已吊销 ⇒ 拒，且不产生任何副作用。
func TestWakeRevokedMandateIsRefusedAndSideEffectFree(t *testing.T) {
	surf := formSurface(t, "session:read")
	svc, db := mandateSvc(t)
	seedTerminal(t, db, "s-revoked")
	ctx := context.Background()
	if err := repo.GrantMandate(ctx, db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s-revoked", Strength: "explicit",
		PolicyVersion: surf.Version().String(), FacetsJSON: facetsOf(t, surf, policyver.FacetRoles),
		RevokedAt: func() *time.Time { t0 := time.Now(); return &t0 }(), RevokeReason: model.MandateRevokeHuman,
	}); err != nil {
		t.Fatal(err)
	}

	_, _, err := svc.InjectInput(ctx, "s-revoked", "继续", false, mandateViewer)
	if err == nil {
		t.Fatal("已吊销的授权必须拒唤醒")
	}
	if got := sessionStatus(t, db, "s-revoked"); got != model.SessionSucceeded {
		t.Fatalf("拒绝时会话必须保持结束，got %q", got)
	}
	var inputs int64
	if err := db.Model(&model.SessionInput{}).Where("session_id = ?", "s-revoked").Count(&inputs).Error; err != nil {
		t.Fatal(err)
	}
	if inputs != 0 {
		t.Fatalf("拒绝时不得入队（副作用零），got %d 条排队输入", inputs)
	}
	if n := eventCount(t, db, "s-revoked", EventMandateRevoked); n != 1 {
		t.Fatalf("必须留一条 mandate_revoked，got %d", n)
	}
}

// TestWakePolicyChangedRevokes 依赖的授权面变了 ⇒ 拒 + **吊销落库**（不只是拒这一条）。
func TestWakePolicyChangedRevokes(t *testing.T) {
	before := formSurface(t, "session:read")
	svc, db := mandateSvc(t)
	seedTerminal(t, db, "s-changed")
	ctx := context.Background()
	if err := repo.GrantMandate(ctx, db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s-changed", Strength: "explicit",
		PolicyVersion: before.Version().String(), FacetsJSON: facetsOf(t, before, policyver.FacetRoles),
	}); err != nil {
		t.Fatal(err)
	}
	// 能力词变更（方案 §3.3 判据 1 的实弹形态）。
	after := before
	after.Roles = map[string][]auth.Permission{"scheduler": {"session:read", "session:write"}}
	policyver.Set(after)

	if _, _, err := svc.InjectInput(ctx, "s-changed", "继续", false, mandateViewer); err == nil {
		t.Fatal("授权面变了且本授权依赖该面，必须拒唤醒")
	}
	if got := sessionStatus(t, db, "s-changed"); got != model.SessionSucceeded {
		t.Fatalf("拒绝时会话必须保持结束，got %q", got)
	}
	m, err := repo.GetMandate(ctx, db, "session", "s-changed")
	if err != nil || m == nil {
		t.Fatalf("读快照失败: %v", err)
	}
	if m.RevokedAt == nil || m.RevokeReason != model.MandateRevokePolicyChanged {
		t.Fatalf("重校验失败必须落吊销（原因 policy_changed），got revoked=%v reason=%q", m.RevokedAt, m.RevokeReason)
	}
	// 不可变：其余字段一个都没改。
	if m.Strength != "explicit" || m.PolicyVersion != before.Version().String() {
		t.Fatalf("吊销不得改写历史字段，got %+v", m)
	}
	if n := eventCount(t, db, "s-changed", EventMandateRevoked); n != 1 {
		t.Fatalf("必须落一条 mandate_revoked（不静默），got %d", n)
	}
}

// TestWakeUnaffectedFacetChangeIsAllowed 变的不是本授权依赖的面 ⇒ 照旧放行（不批量吊销）。
func TestWakeUnaffectedFacetChangeIsAllowed(t *testing.T) {
	before := formSurface(t, "session:read")
	svc, db := mandateSvc(t)
	seedTerminal(t, db, "s-unaffected")
	ctx := context.Background()
	if err := repo.GrantMandate(ctx, db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s-unaffected", Strength: "explicit",
		PolicyVersion: before.Version().String(), FacetsJSON: facetsOf(t, before, policyver.FacetAdmission),
	}); err != nil {
		t.Fatal(err)
	}
	after := before
	after.Roles = map[string][]auth.Permission{"scheduler": {"session:read", "session:write"}}
	policyver.Set(after)

	if _, _, err := svc.InjectInput(ctx, "s-unaffected", "继续", false, mandateViewer); err != nil {
		t.Fatalf("变的是角色面而本授权只依赖准入面，应放行（否则就是批量误吊销），got %v", err)
	}
	if got := sessionStatus(t, db, "s-unaffected"); got != model.SessionCreated {
		t.Fatalf("放行后应重开为 created，got %q", got)
	}
	m, _ := repo.GetMandate(ctx, db, "session", "s-unaffected")
	if m != nil && m.RevokedAt != nil {
		t.Fatalf("未受影响的授权不得被吊销，got %q", m.RevokeReason)
	}
	if n := eventCount(t, db, "s-unaffected", EventMandateRevoked); n != 0 {
		t.Fatalf("未受影响不该落吊销事件，got %d", n)
	}
}
