package repo

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	kstaskboard "github.com/yi-nology/goagent-kernel/taskboard"
)

// seedClaimable 落一条 created + admitted 队列行的可认领会话。
func seedClaimable(t *testing.T, db *gorm.DB, sid string) {
	t.Helper()
	if err := db.Create(&model.Session{SessionID: sid, CaseID: "c-" + sid,
		Status: model.SessionCreated, Creator: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SessionInput{SessionID: sid, Status: InputAdmitted, Content: "go"}).Error; err != nil {
		t.Fatal(err)
	}
}

// TestClaimMintsLease 认领铸造 token+租约（M1d 地基）：两行认领各持独立 token，
// 租约≈now+TTL；资格判定不变（owner 语义照旧）。
func TestClaimMintsLease(t *testing.T) {
	db, ctx := repoFixture(t)
	seedClaimable(t, db, "s-lease-1")
	seedClaimable(t, db, "s-lease-2")
	claimed, err := ClaimPendingSessions(ctx, db, "copy-A", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 2 {
		t.Fatalf("want 2 claimed, got %d", len(claimed))
	}
	tokens := map[string]bool{}
	for _, s := range claimed {
		if s.Owner != "copy-A" {
			t.Fatalf("owner: %s", s.Owner)
		}
		if s.ClaimToken == "" {
			t.Fatal("claim must mint token")
		}
		if tokens[s.ClaimToken] {
			t.Fatal("claim tokens must be unique")
		}
		tokens[s.ClaimToken] = true
		if s.LeaseUntil.Before(time.Now()) {
			t.Fatalf("lease must be future: %v", s.LeaseUntil)
		}
	}
}

// TestSessionLeaseHeldJudgment 判据单源钉死（kernel taskboard.LeaseHeld）：
// 无 owner=未持有；有 owner+未来租约=活持有；租约过期=不持有（可接管判据）；
// owner+零值租约=不限期按在持判（taskboard 语义）。
func TestSessionLeaseHeldJudgment(t *testing.T) {
	now := time.Now()
	unheld := &model.Session{Owner: "", LeaseUntil: now.Add(time.Minute)}
	if SessionLeaseHeld(unheld, now) {
		t.Fatal("no owner = not held")
	}
	held := &model.Session{Owner: "copy-A", LeaseUntil: now.Add(time.Minute)}
	if !SessionLeaseHeld(held, now) {
		t.Fatal("fresh lease = held")
	}
	expired := &model.Session{Owner: "copy-A", LeaseUntil: now.Add(-time.Minute)}
	if SessionLeaseHeld(expired, now) {
		t.Fatal("expired lease = not held (reclaimable)")
	}
	indefinite := &model.Session{Owner: "copy-A", LeaseUntil: time.Time{}}
	if !SessionLeaseHeld(indefinite, now) {
		t.Fatal("zero lease = indefinite held (taskboard semantics)")
	}
	// 与 kernel 判据逐点等值（防止宿主适配形状漂移）
	equiv := func(s *model.Session) bool {
		st := kstaskboard.StateOpen
		if s.Owner != "" {
			st = kstaskboard.StateClaimed
		}
		return kstaskboard.LeaseHeld(kstaskboard.Task{State: st, Lease: kstaskboard.Lease{Until: s.LeaseUntil}}, now)
	}
	for _, s := range []*model.Session{unheld, held, expired, indefinite} {
		if SessionLeaseHeld(s, now) != equiv(s) {
			t.Fatalf("judgment diverges from kernel for %+v", s)
		}
	}
}

// TestRenewSessionLeases 只续本副本在飞行；claim_token 不动（续期不是接管）。
func TestRenewSessionLeases(t *testing.T) {
	db, ctx := repoFixture(t)
	seedClaimable(t, db, "s-rn-1")
	claimed, _ := ClaimPendingSessions(ctx, db, "copy-A", 10)
	if len(claimed) != 1 {
		t.Fatal("setup: claim failed")
	}
	// 续期语义=在飞行（running/waiting_approval）：认领行先迁 running（HandleTask
	// 二次条件守卫的产物形态），再验续期。
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-rn-1").
		UpdateColumn("status", model.SessionRunning).Error; err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(5 * time.Second)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-rn-1").
		UpdateColumn("lease_until", stale).Error; err != nil {
		t.Fatal(err)
	}
	tokBefore := claimed[0].ClaimToken
	if err := RenewSessionLeases(ctx, db, "copy-A", ClaimLeaseTTL); err != nil {
		t.Fatal(err)
	}
	var row model.Session
	db.Where("session_id = ?", "s-rn-1").First(&row)
	if !row.LeaseUntil.After(stale) {
		t.Fatalf("lease must be extended: %v <= %v", row.LeaseUntil, stale)
	}
	if row.ClaimToken != tokBefore {
		t.Fatal("renewal must not rotate claim token")
	}
	// 他副本在飞行不续
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-rn-1").
		UpdateColumn("owner", "copy-B").Error; err != nil {
		t.Fatal(err)
	}
	if err := RenewSessionLeases(ctx, db, "copy-A", ClaimLeaseTTL); err != nil {
		t.Fatal(err)
	}
	var row2 model.Session
	db.Where("session_id = ?", "s-rn-1").First(&row2)
	if row2.LeaseUntil.Before(time.Now().Add(ClaimLeaseTTL - time.Second)) {
		t.Fatal("other owner's row must not be renewed by copy-A")
	}
}

// TestRenewSessionLeasesThrottled 剩余租期充足时不得重写 lease_until（节流判据）。
// 每拍无条件 UPDATE 在慢盘上把 SQLite 单写者打满（prod-home 实弹：0.5–0.9s/次、
// 3.3 次/秒），事件流写入排队 ⇒ API 读请求等锁超时。30s TTL 下应在剩余 <10s
// 时才续期。
func TestRenewSessionLeasesThrottled(t *testing.T) {
	db, ctx := repoFixture(t)
	seedClaimable(t, db, "s-thr-1")
	claimed, _ := ClaimPendingSessions(ctx, db, "copy-A", 10)
	if len(claimed) != 1 {
		t.Fatal("setup: claim failed")
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-thr-1").
		UpdateColumn("status", model.SessionRunning).Error; err != nil {
		t.Fatal(err)
	}
	// 剩余 25s（> ttl/3=10s）：续期不得重写。
	fresh := time.Now().Add(ClaimLeaseTTL - 5*time.Second)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-thr-1").
		UpdateColumn("lease_until", fresh).Error; err != nil {
		t.Fatal(err)
	}
	if err := RenewSessionLeases(ctx, db, "copy-A", ClaimLeaseTTL); err != nil {
		t.Fatal(err)
	}
	var row model.Session
	db.Where("session_id = ?", "s-thr-1").First(&row)
	if row.LeaseUntil.After(fresh) {
		t.Fatalf("租期充足时不应续期重写: lease=%v fresh=%v", row.LeaseUntil, fresh)
	}
	// 剩余 5s（< ttl/3）：必须续期。
	low := time.Now().Add(5 * time.Second)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-thr-1").
		UpdateColumn("lease_until", low).Error; err != nil {
		t.Fatal(err)
	}
	if err := RenewSessionLeases(ctx, db, "copy-A", ClaimLeaseTTL); err != nil {
		t.Fatal(err)
	}
	var row2 model.Session
	db.Where("session_id = ?", "s-thr-1").First(&row2)
	if !row2.LeaseUntil.After(low) {
		t.Fatalf("剩余不足 1/3 时必须续期: lease=%v low=%v", row2.LeaseUntil, low)
	}
}
