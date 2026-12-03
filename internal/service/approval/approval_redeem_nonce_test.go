package approval

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestRedeemExecNonce M1d 派发站闸：好凭据首核销 true、重放 false；验签失败
// （绑定不符）= false 确定性拒（不落行）。
func TestRedeemExecNonce(t *testing.T) {
	svc := redeemFixture(t)
	host, appr, cmd := "web-1", "appr-rn-1", "systemctl restart demo"
	tok, err := svc.MintExecToken(ctxOf(), appr, host, []string{cmd})
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	ok, err := svc.RedeemExecNonce(ctxOf(), host, appr, cmd, tok)
	if err != nil || !ok {
		t.Fatalf("first redeem want true, got %v err=%v", ok, err)
	}
	ok, err = svc.RedeemExecNonce(ctxOf(), host, appr, cmd, tok)
	if err != nil {
		t.Fatalf("replay err: %v", err)
	}
	if ok {
		t.Fatal("replay must be refused")
	}
	// 绑定不符（host 改写）：验签失败 = false 且不落行
	tok2, _ := svc.MintExecToken(ctxOf(), appr, host, []string{cmd})
	if ok, _ := svc.RedeemExecNonce(ctxOf(), "other-host", appr, cmd, tok2); ok {
		t.Fatal("host-mismatched token must be refused")
	}
	// 上一条未核销（验签拒不落行）：原 host 重试仍可核销
	if ok, _ := svc.RedeemExecNonce(ctxOf(), host, appr, cmd, tok2); !ok {
		t.Fatal("token untouched by failed verify must still redeem")
	}
	_ = time.Now
}

// redeemFixture M1d 核销闸测试夹具：内存库（bq_exec_nonce）+ 密钥 svc；
// MintExecToken 走 repo.GetApproval 校验状态 ⇒ 夹具预置 approved 审批行。
func redeemFixture(t *testing.T) *ApprovalSvc {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Approval{}, &model.ExecNonce{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Approval{ApprovalID: "appr-rn-1", CaseID: "c1", SessionID: "s1",
		Status: model.ApprovalApproved, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	return &ApprovalSvc{db: db, secret: []byte("redeem-secret-32bytes-xx0000000000")}
}

func ctxOf() context.Context { return context.Background() }
