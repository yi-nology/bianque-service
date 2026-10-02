// 派发执行凭据（批次九十四「受审变更执行」）：人批准后、派发 ask-ops
// run_approved_command 前现签的 HMAC 封装凭据——与既有核销凭据（signToken，
// 审批行字段可重推导、ConsumeToken 原子 CAS）两分离：
//   - 核销凭据：跨副本无状态复验，管「批准只执行一次」；
//   - 执行凭据：绑定命令集原文（cmd_hash）+host+nonce+短时效，只传给执行工具
//     不落库明文，管「approve-what-you-execute」——工具侧逐字校验，批准后无
//     任何路径改写命令。
//
// 契约单源：bianque-tools/docs/contracts/approval-token.md（两仓无法互相
// import，golden vector 双侧测试钉死口径漂移）。
package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// execTokenTTL 派发执行凭据时效：一次性主保证在核销凭据（先核销后派发），
// nonce 防同进程重放，TTL 是跨进程窗口的第三道。
const execTokenTTL = 10 * time.Minute

// execTokenPayload 执行凭据载荷——字段名/序与 tools/servers/askops 的
// execTokenPayload 同构（契约文档 §2；MAC 覆盖 b64url 后载荷串，字段序只在
// 本侧编码、对校验无感）。
type execTokenPayload struct {
	ApprovalID string `json:"approval_id"`
	CaseID     string `json:"case_id"`
	CmdHash    string `json:"cmd_hash"`
	Host       string `json:"host"`
	Nonce      string `json:"nonce"`
	ExpiresAt  int64  `json:"expires_at"`
}

// CanonicalCmdHash 命令集规范化哈希（与 tools 侧 canonicalCmdHash 同源）：
// 逐条 TrimSpace 后以 "\n" join，sha256 hex 小写。
func CanonicalCmdHash(cmds []string) string {
	trimmed := make([]string, len(cmds))
	for i, c := range cmds {
		trimmed[i] = strings.TrimSpace(c)
	}
	sum := sha256.Sum256([]byte(strings.Join(trimmed, "\n")))
	return hex.EncodeToString(sum[:])
}

// signExecToken 封装签发（纯函数：golden vector 测试直调；MintExecToken 的内核）。
func signExecToken(secret []byte, p execTokenPayload) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("approval secret 未配置")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// MintExecToken 派发时现签执行凭据：按命令清单逐条签发（RealRun 逐步执行，
// 每步一张、各自 nonce/一次性）。审批单必须已 approved；host/命令集进载荷，
// 工具侧逐字比对（cmd_hash mismatch 即拒）。
func (s *ApprovalSvc) MintExecToken(ctx context.Context, approvalID, host string, cmds []string) (string, error) {
	if len(cmds) == 0 || strings.TrimSpace(host) == "" {
		return "", errors.New("执行凭据签发需要非空 host 与命令集")
	}
	a, err := repo.GetApproval(ctx, s.db, approvalID)
	if err != nil {
		return "", err
	}
	if a.Status != model.ApprovalApproved {
		return "", fmt.Errorf("审批单 %s 状态 %s 不可签发执行凭据（须 approved）", approvalID, a.Status)
	}
	return signExecToken(s.secret, execTokenPayload{
		ApprovalID: a.ApprovalID,
		CaseID:     a.CaseID,
		CmdHash:    CanonicalCmdHash(cmds),
		Host:       host,
		Nonce:      randHex(16),
		ExpiresAt:  time.Now().Add(execTokenTTL).Unix(),
	})
}

// NewApprovalSecret standalone 缺省随机密钥生成（组合根预生成后同源注入
// NewApprovalSvc 与 ask-ops 子进程 env——执行凭据两端共享同一密钥；此前
// 随机密钥只在 NewApprovalSvc 内部生成，子进程侧无从知晓，受审通道会
// fail-closed）。
func NewApprovalSecret() string { return randToken() }
