// 执行凭据的**拒绝面**契约测试（补 approvaltoken 契约面若干错误分支零覆盖——
// pkgcov ratchet 记 84.6% vs 基线 87.2%）。
//
// 本包是「受审变更执行」的凭据契约单源：签发端（ApprovalSvc.MintExecToken）与
// 校验端（askops run_approved_command）共用。既有测试钉的是签发/验签**成功**面，
// 但契约价值大半在**拒绝面**——密钥未配置、密钥错、过期、形态非法、
// host/approval_id/cmd_hash 绑定不符，任一面漏判都等于放行未授权执行。
package approvaltoken

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func contractPayload() Payload {
	return Payload{
		ApprovalID: "ap-1",
		CaseID:     "case-1",
		CmdHash:    CanonicalCmdHash([]string{"ls -la"}),
		Host:       "host-a",
		Nonce:      "nonce-1",
		ExpiresAt:  time.Now().Add(time.Minute).Unix(),
	}
}

func TestSignRejectsEmptySecretFailClosed(t *testing.T) {
	if _, err := Sign("", contractPayload()); err == nil {
		t.Fatal("secret 为空时签发必须失败（fail-closed），不得签出凭据")
	} else if !strings.Contains(err.Error(), "未配置") {
		t.Errorf("错误文案 = %q，期望含「未配置」", err.Error())
	}
}

func TestVerifyRejectsWrongSecretExpiredAndMalformed(t *testing.T) {
	secret := "right-secret"
	tok, err := Sign(secret, contractPayload())
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	if _, err := Verify("wrong-secret", tok, "host-a", "ap-1", []string{"ls -la"}, time.Now()); !errors.Is(err, ErrBadSignature) {
		t.Errorf("密钥错时错误 = %v，期望 ErrBadSignature", err)
	}
	if _, err := Verify("", tok, "host-a", "ap-1", []string{"ls -la"}, time.Now()); !errors.Is(err, ErrSecretMissing) {
		t.Errorf("secret 空时错误 = %v，期望 ErrSecretMissing", err)
	}
	p := contractPayload()
	p.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	expired, err := Sign(secret, p)
	if err != nil {
		t.Fatalf("签发过期凭据失败: %v", err)
	}
	if _, err := Verify(secret, expired, "host-a", "ap-1", []string{"ls -la"}, time.Now()); !errors.Is(err, ErrTokenExpired) {
		t.Errorf("过期凭据错误 = %v，期望 ErrTokenExpired", err)
	}
	if _, err := Verify(secret, "not-a-token", "host-a", "ap-1", []string{"ls -la"}, time.Now()); !errors.Is(err, ErrBadTokenForm) {
		t.Errorf("畸形凭据错误 = %v，期望 ErrBadTokenForm", err)
	}
}

func TestVerifyRejectsBindingMismatch(t *testing.T) {
	secret := "s"
	tok, err := Sign(secret, contractPayload())
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	if _, err := Verify(secret, tok, "host-b", "ap-1", []string{"ls -la"}, time.Now()); err == nil ||
		!strings.Contains(err.Error(), "bound to host") {
		t.Errorf("host 不符时错误 = %v，期望含 bound to host", err)
	}
	if _, err := Verify(secret, tok, "host-a", "ap-2", []string{"ls -la"}, time.Now()); err == nil ||
		!strings.Contains(err.Error(), "bound to approval_id") {
		t.Errorf("approval_id 不符时错误 = %v，期望含 bound to approval_id", err)
	}
	// 命令集不符 ⇒ approve-what-you-execute 锚：批准后不得改写命令
	if _, err := Verify(secret, tok, "host-a", "ap-1", []string{"rm -rf /"}, time.Now()); err == nil ||
		!strings.Contains(err.Error(), "cmd_hash mismatch") {
		t.Errorf("命令集不符时错误 = %v，期望含 cmd_hash mismatch", err)
	}
}
