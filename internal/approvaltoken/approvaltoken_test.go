package approvaltoken

import (
	"strings"
	"testing"
	"time"
)

// golden vector（与 tools/docs/contracts/approval-token.md §5 同值）——钉死线上
// 凭据形态：claims 键序/编码/MAC 构造任何漂移都会使凭据校验失败。
//
// 形态 = tokenx v2（gopkg#3 收编后，批次五百七十一）：claims 为 map ⇒ JSON 键
// 字典序，时效键是保留键 `exp`（unix 秒**字符串**）而非 struct 的 expires_at。
// 凭据短时效现签现用（缺省 10 分钟、签发校验同发布件），无跨版本存量面。
const (
	goldenSecret    = "bq-golden-secret"
	goldenCmd       = "systemctl restart nginx"
	goldenApproval  = "appr-case7-a1b2"
	goldenCmdHash   = "af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae"
	goldenTokenBody = "eyJhcHByb3ZhbF9pZCI6ImFwcHItY2FzZTctYTFiMiIsImNhc2VfaWQiOiJjYXNlNyIsImNtZF9oYXNoIjoiYWY3MmU3ZDQyZGM1MmM1ZTZmMTg3MWQyYTAzODA3ZjE0Y2Y0MDY4MzMyMTQyNWJmMTM4OGM3ZDg5NTI5MjhhZSIsImV4cCI6IjQxMDI0NDQ4MDAiLCJob3N0Ijoid2ViLTEiLCJub25jZSI6ImdvbGRlbi1ub25jZS0xIn0"
	goldenTokenMAC  = "VQ2wVOwLdnxLbrZhC_AxlCBCWh51YUsSJ31-ynFGoHM"
)

func TestCanonicalCmdHash(t *testing.T) {
	if got := CanonicalCmdHash([]string{goldenCmd}); got != goldenCmdHash {
		t.Fatalf("hash 漂移: %s", got)
	}
	// 规范化：前后空白不影响
	if got := CanonicalCmdHash([]string{"  " + goldenCmd + "\t"}); got != goldenCmdHash {
		t.Fatalf("规范化失效: %s", got)
	}
}

func TestSignGolden(t *testing.T) {
	tok, err := Sign(goldenSecret, Payload{
		ApprovalID: goldenApproval, CaseID: "case7", CmdHash: goldenCmdHash,
		Host: "web-1", Nonce: "golden-nonce-1", ExpiresAt: 4102444800,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := goldenTokenBody + "." + goldenTokenMAC; tok != want {
		t.Fatalf("签发形态漂移:\n got %s\nwant %s", tok, want)
	}
	if _, err := Sign("", Payload{}); err == nil || !strings.Contains(err.Error(), "未配置") {
		t.Fatalf("空密钥应 fail-closed: %v", err)
	}
}

func TestVerifyRoundtrip(t *testing.T) {
	now := time.Unix(4102440000, 0)
	tok, err := Sign(goldenSecret, Payload{
		ApprovalID: goldenApproval, CaseID: "case7", CmdHash: goldenCmdHash,
		Host: "web-1", Nonce: "n1", ExpiresAt: now.Unix() + 600,
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := Verify(goldenSecret, tok, "web-1", goldenApproval, []string{goldenCmd}, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.Nonce != "n1" || p.CaseID != "case7" {
		t.Fatalf("载荷回读漂移: %+v", p)
	}
	// 绑定逐字：host / approval_id / 命令原文任一改写即拒
	if _, err := Verify(goldenSecret, tok, "web-2", goldenApproval, []string{goldenCmd}, now); err == nil {
		t.Fatal("host 改写应拒")
	}
	if _, err := Verify(goldenSecret, tok, "web-1", "appr-other", []string{goldenCmd}, now); err == nil {
		t.Fatal("approval_id 改写应拒")
	}
	if _, err := Verify(goldenSecret, tok, "web-1", goldenApproval, []string{goldenCmd + " && echo pwned"}, now); err == nil {
		t.Fatal("命令改写应拒")
	}
	// 时效与签名
	if _, err := Verify(goldenSecret, tok, "web-1", goldenApproval, []string{goldenCmd}, time.Unix(4102444801, 0)); err == nil {
		t.Fatal("过期应拒")
	}
	if _, err := Verify("wrong-secret", tok, "web-1", goldenApproval, []string{goldenCmd}, now); err == nil {
		t.Fatal("密钥错应拒")
	}
}
