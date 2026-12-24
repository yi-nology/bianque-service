package requirement

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

func svcFixture(t *testing.T) (*RequirementSvc, *gorm.DB, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Requirement{}, &model.RequirementTrigger{}, &model.Session{}, &model.TeamMember{}, &model.Team{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS bq_requirement_source_identity ` +
		`ON bq_requirement (source_type, source_ref) WHERE source_type <> 'manual'`).Error; err != nil {
		t.Fatalf("partial index: %v", err)
	}
	repo.EnableCreatorScope(db)
	// gormx v0.22 起 ctx 无租户声明即 fail-closed（ErrNoTenant），不再静默回落
	// Default 桶：夹具 db 句柄与返回 ctx 兜底显式 Default 桶——测试里的直写/直读与
	// 未自包桶的服务调用保持旧「裸 ctx=default 桶」可观察语义；自带桶（alice 等）
	// 的测试不受影响（NewContext 覆盖声明）。
	db = db.WithContext(tenant.NewContext(context.Background(), tenant.Default))
	ctx := tenant.NewContext(context.Background(), tenant.Default)
	return NewRequirementSvc(db, true), db, ctx
}

func viewer(name string, admin bool) identity.Viewer {
	v := identity.Viewer{Identity: name}
	if admin {
		v.Role = "admin"
	}
	return v
}

// TestStateMachine legal-transition table enforcement + reopen semantics.
func TestStateMachine(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	row, _, err := svc.Create(ctx, "排查磁盘告警", "high", "", "", "", v)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := uint64(row.ID)

	// open -> in_progress (legal)
	if _, err := svc.Update(ctx, id, v, UpdateInput{Status: strptr(model.ReqStatusInProgress)}); err != nil {
		t.Fatalf("open->in_progress: %v", err)
	}
	// in_progress -> done MUST go through Deliver (illegal via Update)
	if _, err := svc.Update(ctx, id, v, UpdateInput{Status: strptr(model.ReqStatusDone)}); err == nil {
		t.Fatal("in_progress->done via Update must be rejected")
	}
	// in_progress -> cancelled (legal, terminal)
	if _, err := svc.Update(ctx, id, v, UpdateInput{Status: strptr(model.ReqStatusCancelled)}); err != nil {
		t.Fatalf("in_progress->cancelled: %v", err)
	}
	// cancelled terminal
	if _, err := svc.Update(ctx, id, v, UpdateInput{Status: strptr(model.ReqStatusOpen)}); err == nil {
		t.Fatal("cancelled must be terminal")
	}
	_ = db
}

// TestDeliverFlow deliver gate: idempotent, blocked on cancelled/failed,
// done only reachable via Deliver.
func TestDeliverFlow(t *testing.T) {
	svc, _, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	row, _, _ := svc.Create(ctx, "交付判定", "", "", "", "", v)
	id := uint64(row.ID)
	// deliver from open (legal)
	got, err := svc.Deliver(ctx, id, v)
	if err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if got.Status != model.ReqStatusDone || got.DeliveryState != model.ReqDeliveryDelivered {
		t.Fatalf("want done+delivered, got %s/%s", got.Status, got.DeliveryState)
	}
	// idempotent re-deliver
	if _, err := svc.Deliver(ctx, id, v); err != nil {
		t.Fatalf("re-deliver must be idempotent: %v", err)
	}
	// done -> in_progress (manual reopen) sets delivery_state=reopened
	got, err = svc.Update(ctx, id, v, UpdateInput{Status: strptr(model.ReqStatusInProgress)})
	if err != nil {
		t.Fatalf("done->in_progress: %v", err)
	}
	if got.DeliveryState != model.ReqDeliveryReopened {
		t.Fatalf("reopen must set delivery_state=reopened, got %q", got.DeliveryState)
	}
	// redeliver clears to delivered again
	got, err = svc.Deliver(ctx, id, v)
	if err != nil || got.DeliveryState != model.ReqDeliveryDelivered {
		t.Fatalf("redeliver: %v / %s", err, got.DeliveryState)
	}
}

// TestLinkReopen done + new session link = recurrence (reopened).
func TestLinkReopen(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	row, _, _ := svc.Create(ctx, "复发语义", "", "", "", "", v)
	id := uint64(row.ID)
	if _, err := svc.Deliver(ctx, id, v); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s-new", CaseID: "c", Status: model.SessionRunning, Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkSession(ctx, id, "s-new", v); err != nil {
		t.Fatalf("link: %v", err)
	}
	got, gerr := repo.GetRequirement(tenant.WithoutScope(ctx), db, id)
	if gerr != nil {
		t.Fatalf("get after link: %v", gerr)
	}
	if got.Status != model.ReqStatusInProgress || got.DeliveryState != model.ReqDeliveryReopened {
		t.Fatalf("want in_progress+reopened, got %s/%s", got.Status, got.DeliveryState)
	}
	// cancelled requirement rejects link
	row2, _, err := svc.Create(ctx, "已取消", "", "", "", "", v)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := svc.Update(ctx, uint64(row2.ID), v, UpdateInput{Status: strptr(model.ReqStatusCancelled)}); err != nil {
		t.Fatalf("cancel second: %v", err)
	}
	if err := svc.LinkSession(ctx, uint64(row2.ID), "s-new", v); err == nil {
		t.Fatal("cancelled requirement must reject link")
	}
}

// TestDeletePreconditions normal delete blocked by links; force unlinks.
func TestDeletePreconditions(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	v := viewer("alice", false)
	ctx = tenant.NewContext(ctx, "alice")
	row, _, _ := svc.Create(ctx, "删除前置", "", "", "", "", v)
	id := uint64(row.ID)
	_ = db.Create(&model.Session{SessionID: "s-del", CaseID: "c", Status: model.SessionSucceeded, Creator: "alice"}).Error
	if err := svc.LinkSession(ctx, id, "s-del", v); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, id, v, false); err == nil {
		t.Fatal("delete with linked sessions must 409")
	}
	if err := svc.Delete(ctx, id, v, true); err != nil {
		t.Fatalf("force delete: %v", err)
	}
	if _, err := repo.GetRequirement(tenant.WithoutScope(ctx), db, id); err == nil {
		t.Fatal("row must be gone")
	}
	var sess model.Session
	if err := db.WithContext(tenant.WithoutScope(ctx)).Where("session_id = ?", "s-del").First(&sess).Error; err != nil {
		t.Fatal("session must survive force delete")
	}
	if sess.RequirementID != "" {
		t.Fatalf("session link must be cleared, got %q", sess.RequirementID)
	}
}

// TestEnsureFromSourceIdempotent same ref returns same row; second call does
// not create; session attach does not duplicate.
func TestEnsureFromSourceIdempotent(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	in := EnsureInput{
		SourceType: model.ReqSourceWebhook,
		SourceRef:  "wh:demo:abc123",
		Title:      "告警 A",
		SessionID:  "s-1",
		Creator:    "webhook:demo",
	}
	_ = db.Create(&model.Session{SessionID: "s-1", CaseID: "c", Status: model.SessionRunning, Creator: "webhook:demo"}).Error
	id1, created1, err := svc.EnsureFromSource(ctx, in)
	if err != nil || !created1 {
		t.Fatalf("first ensure: created=%v err=%v", created1, err)
	}
	id2, created2, err := svc.EnsureFromSource(ctx, in)
	if err != nil {
		t.Fatalf("second ensure: %v", err)
	}
	if created2 || id1 != id2 {
		t.Fatalf("second ensure must hit same row: id1=%d id2=%d created2=%v", id1, id2, created2)
	}
	var n int64
	db.WithContext(tenant.WithoutScope(ctx)).Model(&model.Requirement{}).Count(&n)
	if n != 1 {
		t.Fatalf("exactly one row expected, got %d", n)
	}
	// open -> in_progress on first session attach
	got, _ := repo.GetRequirement(tenant.WithoutScope(ctx), db, id1)
	if got.Status != model.ReqStatusInProgress {
		t.Fatalf("want in_progress after attach, got %s", got.Status)
	}
	// manual vocab rejected
	if _, _, err := svc.EnsureFromSource(ctx, EnsureInput{SourceType: model.ReqSourceManual, SourceRef: "x"}); err == nil {
		t.Fatal("manual source must be rejected on machine path")
	}
}

func strptr(s string) *string { return &s }

// TestCreateWithOwnedTeam 建团者即团队长（所有权锚点不入成员表）：绑定自建队必须放行，
// 非本队仍拒；列表可见性同源（listScope 用成员行∪自建队并集）。
// 2026-12-04 prod-home 实弹：admin 建队后立即建需求被 403「无权操作该需求」。
func TestCreateWithOwnedTeam(t *testing.T) {
	svc, db, ctx := svcFixture(t)
	alice := viewer("alice", false)
	actx := tenant.NewContext(ctx, "alice")
	if err := repo.CreateTeam(actx, db, &model.Team{Slug: "alice-team", Name: "Alice 队", CreatedBy: "alice"}); err != nil {
		t.Fatalf("create team: %v", err)
	}
	// 建团者绑自建队：放行。
	row, _, err := svc.Create(actx, "本队容量巡检", "medium", "", "alice-team", "", alice)
	if err != nil {
		t.Fatalf("owner-team create should pass, got: %v", err)
	}
	if row.TeamID != "alice-team" {
		t.Fatalf("team_id = %q, want alice-team", row.TeamID)
	}
	// 非成员/非建团者绑同一队：仍 403。
	bob := viewer("bob", false)
	bctx := tenant.NewContext(context.Background(), "bob")
	if _, _, err := svc.Create(bctx, "越权绑定", "medium", "", "alice-team", "", bob); err == nil {
		t.Fatal("non-owner bind must be rejected")
	}
	// bob 入队后为本队建需求（creator=bob）——alice 作为建团者（非成员）列表必须可见。
	if err := db.WithContext(tenant.WithoutScope(ctx)).Create(&model.TeamMember{TeamSlug: "alice-team", Username: "bob"}).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}
	bobRow, _, err := svc.Create(bctx, "Bob 提交的本队需求", "high", "", "alice-team", "", bob)
	if err != nil {
		t.Fatalf("member create: %v", err)
	}
	items, _, err := svc.ListPage(actx, alice, "", 20, "", "", "", "", "", false)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var sawBob bool
	for _, it := range items {
		if it.ID == bobRow.ID {
			sawBob = true
		}
	}
	if !sawBob {
		t.Fatalf("owner (not member) should list own-team requirement created by member; got %d items", len(items))
	}
}
