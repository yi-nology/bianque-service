// 派发执行凭据（批次九十四「受审变更执行」）：人批准后、派发 ask-ops
// run_approved_command 前现签的 HMAC 封装凭据——与核销凭据（gopkg/approval 的
// tokenx 凭据：审批行字段可重推导、ConsumeToken 原子 CAS）两分离：
//   - 核销凭据：跨副本无状态复验，管「批准只执行一次」；
//   - 执行凭据：绑定命令集原文（cmd_hash）+host+nonce+短时效，只传给执行工具
//     不落库明文，管「approve-what-you-execute」——工具侧逐字校验，批准后无
//     任何路径改写命令。
//
// 契约文档：tools/docs/contracts/approval-token.md；实现单源 internal/approvaltoken
// （2026-10-03 起与校验端 tools/servers/askops 共用，golden vector 测试在包内钉形态）。
package approval

import (
	"context"
	"errors"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/approvaltoken"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/oekit/gormx/tenant"
)

// execTokenTTL 派发执行凭据时效：一次性主保证在核销凭据（先核销后派发），
// nonce 防同进程重放，TTL 是跨进程窗口的第三道。
const execTokenTTL = 10 * time.Minute

// execTokenPayload 执行凭据载荷（单源 internal/approvaltoken.Payload 的别名）。
type execTokenPayload = approvaltoken.Payload

// CanonicalCmdHash 命令集规范化哈希（单源 internal/approvaltoken；导出面保持）。
func CanonicalCmdHash(cmds []string) string { return approvaltoken.CanonicalCmdHash(cmds) }

// signExecToken 封装签发（单源 internal/approvaltoken.Sign；golden vector 测试直调，
// MintExecToken 的内核）。
func signExecToken(secret []byte, p execTokenPayload) (string, error) {
	return approvaltoken.Sign(string(secret), p)
}

// MintExecToken 派发时现签执行凭据：按命令清单逐条签发（RealRun 逐步执行，
// 每步一张、各自 nonce/一次性）。审批单必须已 approved；host/命令集进载荷，
// 工具侧逐字比对（cmd_hash mismatch 即拒）。
func (s *ApprovalSvc) MintExecToken(ctx context.Context, approvalID, host string, cmds []string) (string, error) {
	if len(cmds) == 0 || strings.TrimSpace(host) == "" {
		return "", errors.New("执行凭据签发需要非空 host 与命令集")
	}
	a, err := s.repos().Approvals.Get(ctx, approvalID)
	if err != nil {
		return "", err
	}
	if a.Status != model.ApprovalApproved {
		return "", ekiterrors.Newf("审批单 %s 状态 %s 不可签发执行凭据（须 approved）", approvalID, a.Status)
	}
	return signExecToken(s.secret, execTokenPayload{
		ApprovalID: a.ApprovalID,
		CaseID:     a.CaseID,
		CmdHash:    CanonicalCmdHash(cmds),
		Host:       host,
		Nonce:      common.RandHex(16),
		ExpiresAt:  time.Now().Add(execTokenTTL).Unix(),
	})
}

// NewApprovalSecret standalone 缺省随机密钥生成（组合根预生成后同源注入
// NewApprovalSvc 与 ask-ops 子进程 env——执行凭据两端共享同一密钥；此前
// 随机密钥只在 NewApprovalSvc 内部生成，子进程侧无从知晓，受审通道会
// fail-closed）。
func NewApprovalSecret() string { return common.RandToken() }

// RedeemExecNonce mint 执行凭据的一次性核销（M1d，派发站闸）：引擎在派发
// run_approved_command 前调用——验签（MAC/时效/host/approval_id/cmd_hash 逐字
// 绑定）通过后 INSERT 一次性核销行；false = 重放或凭据不可信（确定性拒绝派发，
// 非传输错误）。工具侧进程内 nonce 保留为第二层；本表保证跨重启/跨副本的
// durable 一次性（decide-token 的 CAS 面不覆盖 mint token——m0-verdicts #9）。
func (s *ApprovalSvc) RedeemExecNonce(ctx context.Context, host, approvalID, command, token string) (bool, error) {
	p, err := approvaltoken.Verify(string(s.secret), token, host, approvalID, []string{command}, time.Now())
	if err != nil {
		return false, nil // 凭据不可信：确定性拒绝（错误文案归工具侧逐字校验面）
	}
	return repo.RedeemExecNonceOneTime(tenant.WithoutScope(ctx), s.db, p.Nonce, approvalID)
}
