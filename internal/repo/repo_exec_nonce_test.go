package repo

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestRedeemExecNonceOneTime first insert = true; duplicate = false (deterministic).
func TestRedeemExecNonceOneTime(t *testing.T) {
	db, ctx := repoFixture(t)
	ok, err := RedeemExecNonceOneTime(ctx, db, "nonce-1", "appr-1")
	if err != nil || !ok {
		t.Fatalf("first redeem want true, got %v err=%v", ok, err)
	}
	ok, err = RedeemExecNonceOneTime(ctx, db, "nonce-1", "appr-1")
	if err != nil {
		t.Fatalf("dup redeem err: %v", err)
	}
	if ok {
		t.Fatal("duplicate nonce must be rejected (replay)")
	}
	// distinct nonce unaffected
	if ok, _ := RedeemExecNonceOneTime(ctx, db, "nonce-2", "appr-1"); !ok {
		t.Fatal("distinct nonce must redeem")
	}
	var n int64
	db.Model(&model.ExecNonce{}).Count(&n)
	if n != 2 {
		t.Fatalf("want 2 rows, got %d", n)
	}
}
