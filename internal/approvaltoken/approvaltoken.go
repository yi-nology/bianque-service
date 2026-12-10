// Package approvaltoken 受审变更执行凭据（批次九十四「受审变更执行」）的契约单源：
// 载荷形态、命令集规范化哈希、HMAC 签发与校验内核（MAC 常数时间比对 → 载荷绑定
// host/approval_id/cmd_hash → 时效）。
//
// 签发端（internal/service ApprovalSvc.MintExecToken）与校验端（tools/servers/
// askops run_approved_command）共用本包——此前两侧镜像实现靠 golden vector 测试
// 互钉口径漂移（契约文档 tools/docs/contracts/approval-token.md），2026-10-03 复用批
// 收敛为单源。
//
// ⭐ 密码学内核 = github.com/yi-nology/gopkg/tokenx（gopkg#3 下沉自本包，批次五百
// 七十一收编）：base64url 载荷 + HMAC-SHA256 的签/验、exp 时效、命令集规范化哈希全在
// 上游（它带六枚哨兵错误与完整单测）；本包只留**产品契约面**——Payload 字段形态、
// host/approval_id/cmd_hash 的逐字绑定文案（askops 工具面与 e2e 断言的消费文案）、
// nonce 必填。一次性（nonce 消费）是进程内状态，仍在调用方。
//
// ⚠️ 载荷编码形态为 **tokenx v2**：claims 是 map（键字典序）+ 保留键 `exp`（unix 秒
// 字符串），不再有 `expires_at` 字段。凭据是**短时效、现签现用**的（缺省 10 分钟，
// 签发与校验同进程/同发布件），无跨版本存量面；形态变更已同步契约文档 §2/§5。
package approvaltoken

import (
	"errors"
	"strconv"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/yi-nology/gopkg/tokenx"
)

// Payload 执行凭据载荷（契约文档 §2）。绑定字段逐字比对；ExpiresAt 是 unix 秒。
type Payload struct {
	ApprovalID string `json:"approval_id"`
	CaseID     string `json:"case_id"`
	CmdHash    string `json:"cmd_hash"`
	Host       string `json:"host"`
	Nonce      string `json:"nonce"`
	ExpiresAt  int64  `json:"expires_at"`
}

// 本包对外的哨兵错误：文案与收编前逐字一致（askops 消费），底层包着 tokenx 的
// 对应哨兵——调用方既能 errors.Is 本包哨兵，也能判上游错误族，无需匹配文本。
var (
	// ErrBadSignature 签名不符（密钥错/被篡改）。
	ErrBadSignature = ekiterrors.Wrap(tokenx.ErrBadMAC, "invalid execution token signature")
	// ErrTokenExpired 已过时效。
	ErrTokenExpired = ekiterrors.Wrap(tokenx.ErrExpired, "execution token expired")
	// ErrBadTokenForm 形态非法（分段/MAC 编码/载荷 JSON/缺 exp）。
	ErrBadTokenForm = ekiterrors.Wrap(tokenx.ErrBadToken, "invalid execution token format (expected payload.mac)")
	// ErrSecretMissing 审批密钥未配置（fail-closed）。
	ErrSecretMissing = ekiterrors.Wrap(tokenx.ErrNoSecret, "approval secret 未配置")
)

// CanonicalCmdHash 命令集规范化哈希：逐条 TrimSpace 后以 "\n" join，sha256 hex 小写
// （实现单源 tokenx.CanonicalCmdHash）。approve-what-you-execute 的锚——工具侧逐字
// 比对，批准后无任何路径改写命令。
func CanonicalCmdHash(cmds []string) string { return tokenx.CanonicalCmdHash(cmds) }

// Sign 封装签发（payload.b64url + "." + MAC.b64url）。secret 空串=受审通道未配置，
// 直接拒绝（fail-closed）。
func Sign(secret string, p Payload) (string, error) {
	if secret == "" { // 文案是本包契约面（tokenx 上游文案为 ErrNoSecret 那句）
		return "", errors.New("approval secret 未配置")
	}
	return tokenx.Sign(secret, claimsOf(p), time.Unix(p.ExpiresAt, 0))
}

// Verify 三段校验（不含一次性 nonce——进程内状态归调用方）：MAC 常数时间比对 +
// 时效（tokenx.VerifyAt，判定次序 MAC → 时效）→ 载荷绑定（host/approval_id/cmd_hash
// 逐字）与 nonce 必填。任何一段失败返回带指路的错误串（askops 工具面与 e2e 断言的
// 消费文案）。
func Verify(secret, token, host, approvalID string, cmds []string, now time.Time) (Payload, error) {
	claims, err := tokenx.VerifyAt(secret, token, nil, now)
	if err != nil {
		return Payload{}, translateVerifyErr(err)
	}
	p := Payload{
		ApprovalID: claims["approval_id"],
		CaseID:     claims["case_id"],
		CmdHash:    claims["cmd_hash"],
		Host:       claims["host"],
		Nonce:      claims["nonce"],
	}
	if exp, perr := strconv.ParseInt(claims[tokenx.ClaimExp], 10, 64); perr == nil {
		p.ExpiresAt = exp // VerifyAt 已判过形态；这里只回读给审计/回执
	}
	if p.Host != host {
		return Payload{}, ekiterrors.Newf("execution token is bound to host %q, refusing to run on %q", p.Host, host)
	}
	if p.ApprovalID != approvalID {
		return Payload{}, ekiterrors.Newf("execution token is bound to approval_id %s, got %s", p.ApprovalID, approvalID)
	}
	if want := CanonicalCmdHash(cmds); p.CmdHash != want {
		return Payload{}, errors.New("execution token does not match the submitted commands (cmd_hash mismatch): commands must be executed verbatim as approved")
	}
	if p.Nonce == "" {
		return Payload{}, errors.New("execution token missing nonce")
	}
	return p, nil
}

// claimsOf 载荷 → tokenx claims（键名即契约文档 §2 的字段名；exp 由 Sign 写入）。
func claimsOf(p Payload) tokenx.Claims {
	return tokenx.Claims{
		"approval_id": p.ApprovalID,
		"case_id":     p.CaseID,
		"cmd_hash":    p.CmdHash,
		"host":        p.Host,
		"nonce":       p.Nonce,
	}
}

// translateVerifyErr tokenx 哨兵 → 本包契约文案（保留错误链，errors.Is 双通）。
func translateVerifyErr(err error) error {
	switch {
	case errors.Is(err, tokenx.ErrNoSecret):
		return ErrSecretMissing
	case errors.Is(err, tokenx.ErrBadMAC):
		return ErrBadSignature
	case errors.Is(err, tokenx.ErrExpired):
		return ErrTokenExpired
	case errors.Is(err, tokenx.ErrBadToken), errors.Is(err, tokenx.ErrBinding):
		return ErrBadTokenForm
	}
	return err
}
