package repo_test

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 身份违规通知扫描兜底数据源：notified_at IS NULL → 列出；推送后落标记 → 排除。
func TestListUnnotifiedIdentityViolations(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	mk := func(typ string) uint64 {
		e := &model.Event{SessionID: "sess-sweep", Type: typ, Payload: []byte(`{"k":"v"}`)}
		if err := repo.InsertEvent(ctx, db, e); err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	v1 := mk("tool_identity_violation")
	v2 := mk("tool_identity_violation")
	mk("tool_identity_violation")
	mk("reasoning")

	evs, err := repo.ListUnnotifiedIdentityViolations(ctx, db, time.Now().Add(-time.Hour), 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 3 {
		t.Fatalf("三条未标记违规应全列出, got %d", len(evs))
	}
	// 推送 v1/v2 → 落标记 → 扫描排除。
	for _, id := range []uint64{v1, v2} {
		if err := repo.MarkEventNotified(ctx, db, id, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	evs, err = repo.ListUnnotifiedIdentityViolations(ctx, db, time.Now().Add(-time.Hour), 20)
	if err != nil || len(evs) != 1 || evs[0].ID != v2+1 {
		t.Fatalf("标记后应仅剩第三条: n=%d err=%v", len(evs), err)
	}
}
