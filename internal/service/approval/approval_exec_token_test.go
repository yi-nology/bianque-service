package approval

import (
	"testing"
	"time"
)

// golden vector：与 bianque-tools/docs/contracts/approval-token.md 及 tools 侧
// approved_test.go 三源同构——token 口径漂移在双侧测试运行期暴露。
const (
	goldenSecret   = "bq-golden-secret"
	goldenCmd      = "systemctl restart nginx"
	goldenCmdHash  = "af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae"
	goldenApproval = "appr-case7-a1b2"
	goldenToken    = "eyJhcHByb3ZhbF9pZCI6ImFwcHItY2FzZTctYTFiMiIsImNhc2VfaWQiOiJjYXNlNyIsImNtZF9oYXNoIjoiYWY3MmU3ZDQyZGM1MmM1ZTZmMTg3MWQyYTAzODA3ZjE0Y2Y0MDY4MzMyMTQyNWJmMTM4OGM3ZDg5NTI5MjhhZSIsImhvc3QiOiJ3ZWItMSIsIm5vbmNlIjoiZ29sZGVuLW5vbmNlLTEiLCJleHBpcmVzX2F0Ijo0MTAyNDQ0ODAwfQ.vOUfaIIuFTCzI7ZUUl8XJ9ASRXsw-InOC1dqp3xj-50"
)

func TestCanonicalCmdHashGolden(t *testing.T) {
	if got := CanonicalCmdHash([]string{goldenCmd}); got != goldenCmdHash {
		t.Fatalf("CanonicalCmdHash golden 漂移: %s", got)
	}
	if got := CanonicalCmdHash([]string{"  " + goldenCmd + "\t"}); got != goldenCmdHash {
		t.Fatalf("TrimSpace 规范化失效: %s", got)
	}
}

func TestSignExecTokenGolden(t *testing.T) {
	tok, err := signExecToken([]byte(goldenSecret), execTokenPayload{
		ApprovalID: goldenApproval, CaseID: "case7", CmdHash: goldenCmdHash,
		Host: "web-1", Nonce: "golden-nonce-1", ExpiresAt: 4102444800,
	})
	if err != nil {
		t.Fatalf("signExecToken: %v", err)
	}
	if tok != goldenToken {
		t.Fatalf("golden token 漂移:\n got %s\nwant %s", tok, goldenToken)
	}
}

func TestSignExecTokenEmptySecret(t *testing.T) {
	if _, err := signExecToken(nil, execTokenPayload{}); err == nil {
		t.Fatalf("空密钥应拒")
	}
}

func TestExecTokenTTLBounded(t *testing.T) {
	if execTokenTTL <= 0 || execTokenTTL > 15*time.Minute {
		t.Fatalf("执行凭据 TTL 越界（须短时效）: %s", execTokenTTL)
	}
}
