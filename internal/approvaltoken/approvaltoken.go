// Package approvaltoken 受审变更执行凭据（批次九十四「受审变更执行」）的契约单源：
// 载荷形态、命令集规范化哈希、HMAC 签发与校验内核（MAC 常数时间比对 → 载荷绑定
// host/approval_id/cmd_hash → 时效）。
//
// 签发端（internal/service ApprovalSvc.MintExecToken）与校验端（tools/servers/
// askops run_approved_command）共用本包——此前两侧镜像实现靠 golden vector 测试
// 互钉口径漂移（契约文档 docs/contracts/approval-token.md），2026-10-03 复用批
// 收敛为单源。本包只依赖标准库：askops 独立部署二进制不因共享引入平台依赖；
// 一次性（nonce 消费）是进程内状态，留在调用方。
package approvaltoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Payload 执行凭据载荷（契约文档 §2）。MAC 覆盖 b64url 后载荷串，字段序只在
// 签发侧编码、对校验无感。
type Payload struct {
	ApprovalID string `json:"approval_id"`
	CaseID     string `json:"case_id"`
	CmdHash    string `json:"cmd_hash"`
	Host       string `json:"host"`
	Nonce      string `json:"nonce"`
	ExpiresAt  int64  `json:"expires_at"`
}

// CanonicalCmdHash 命令集规范化哈希：逐条 TrimSpace 后以 "\n" join，sha256 hex 小写。
// approve-what-you-execute 的锚——工具侧逐字比对，批准后无任何路径改写命令。
func CanonicalCmdHash(cmds []string) string {
	trimmed := make([]string, len(cmds))
	for i, c := range cmds {
		trimmed[i] = strings.TrimSpace(c)
	}
	sum := sha256.Sum256([]byte(strings.Join(trimmed, "\n")))
	return hex.EncodeToString(sum[:])
}

// Sign 封装签发（payload.b64url + "." + MAC.b64url）。secret 空串=受审通道未配置，
// 直接拒绝（fail-closed）。
func Sign(secret string, p Payload) (string, error) {
	if secret == "" {
		return "", errors.New("approval secret 未配置")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// Verify 三段校验（不含一次性 nonce——进程内状态归调用方）：MAC 常数时间比对 →
// 载荷绑定（host/approval_id/cmd_hash 逐字）→ 时效（now 注入，调用方带时钟缝）。
// 任何一段失败返回带指路的错误串（askops 工具面与 e2e 断言的消费文案）。
func Verify(secret, token, host, approvalID string, cmds []string, now time.Time) (Payload, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Payload{}, errors.New("invalid execution token format (expected payload.mac)")
	}
	mac := signMAC(secret, parts[0])
	if subtle.ConstantTimeCompare([]byte(mac), []byte(parts[1])) != 1 {
		return Payload{}, errors.New("invalid execution token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Payload{}, fmt.Errorf("invalid execution token payload: %v", err)
	}
	var p Payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return Payload{}, fmt.Errorf("invalid execution token payload: %v", err)
	}
	if p.ExpiresAt <= now.Unix() {
		return Payload{}, fmt.Errorf("execution token expired (expires_at %d)", p.ExpiresAt)
	}
	if p.Host != host {
		return Payload{}, fmt.Errorf("execution token is bound to host %q, refusing to run on %q", p.Host, host)
	}
	if p.ApprovalID != approvalID {
		return Payload{}, fmt.Errorf("execution token is bound to approval_id %s, got %s", p.ApprovalID, approvalID)
	}
	if want := CanonicalCmdHash(cmds); p.CmdHash != want {
		return Payload{}, errors.New("execution token does not match the submitted commands (cmd_hash mismatch): commands must be executed verbatim as approved")
	}
	if p.Nonce == "" {
		return Payload{}, errors.New("execution token missing nonce")
	}
	return p, nil
}

// signMAC HMAC-SHA256(body) 的 b64url 形态。
func signMAC(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
