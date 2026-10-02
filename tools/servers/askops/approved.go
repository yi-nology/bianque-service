// run_approved_command(_s) 受审变更执行：ask-ops 的变更面通道（对称
// run_readonly_command(_s) 只读面）。与只读面的静态白名单不同，这里的门
// 是**平台审批签发的执行凭据**——人批准过的命令原文，逐字执行。
//
// 安全模型（三层，缺一即拒）：
//  1. 凭据层：token = b64url(payload) + "." + b64url(HMAC-SHA256(BQ_APPROVAL_SECRET,
//     b64url(payload)))，payload 绑定 approval_id/case_id/cmd_hash/host/nonce/
//     expires_at。cmd_hash = sha256("\n".join(逐条 TrimSpace 后的命令))——
//     approve-what-you-execute：审批时看到的命令文本与执行的文本逐字一致，
//     批准后无任何路径改写。nonce 进程内一次性消费（同进程重放拒）；一次性
//     的主保证在平台侧（先核销后派发），nonce 是工具侧二道。
//  2. 结构层：引号感知词法——控制字符/换行/行接续拒、命令替换（未加单引号的
//     ` 与 $(() 拒、未闭合引号拒。与 readonly 的差异：管道/重定向/`; &` 不再
//     硬拒——命令文本已被 cmd_hash 绑定，注入面收窄为「逐字一致」，不存在
//     要逃逸的白名单；编目模板（hub changes/）侧仍拒管道/重定向（保守）。
//  3. 黑名单层：灾难正则（rm -rf /、mkfs、裸设备 dd、fork 炸弹等）恒拒——
//     即使有有效凭据也拒（terminalx safety.go 灾难集平移；注意只取灾难集，
//     systemctl stop/kill 这类是合法变更动作，属审批语义不属黑名单）。
//
// 暴露面：本工具不在任何缺省专家/问答 Agent 的 allow 白名单（ask-ops seed
// 钉死的清单不含它），引擎经 toolsForServer 直取（get_performance_snapshot
// 先例）。无凭据/凭据无效一律拒绝并指路平台审批流。每次调用（含拒绝）落
// JSONL 审计（approvedaudit.go）。
//
// 预算：变更动作（装包/重载服务）单命令预算缺省 120s、钳制 5-600s，整批
// 总预算 min(timeout×N, 900)s——经 sshx BatchBudgetCap/BatchLocalStatusBudget
// （只读面的 60s 硬顶对变更不够用）。
package askops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- 执行凭据（契约：docs/contracts/approval-token.md，与主仓 approval_svc 双源同构）----

// approvalSecretEnv 执行凭据 HMAC 密钥 env——由主仓凭证 staging 注入子进程
// （BQ_SSH_CONFIG_DIR 同例），值 = 主仓 conf approval.secret（BQ_APPROVAL_SECRET）。
const approvalSecretEnv = "BQ_APPROVAL_SECRET"

// execTokenPayload 执行凭据载荷。字段序即 JSON 序（主仓同构 struct 序列化，
// MAC 覆盖 b64url 后的载荷串，字段序差异不影响校验——只在主仓侧编码）。
type execTokenPayload struct {
	ApprovalID string `json:"approval_id"` // 平台审批单 id（appr-<case>-<rand> 字符串）
	CaseID     string `json:"case_id"`
	CmdHash    string `json:"cmd_hash"`
	Host       string `json:"host"`
	Nonce      string `json:"nonce"`
	ExpiresAt  int64  `json:"expires_at"` // unix 秒
}

var tokenB64 = base64.RawURLEncoding

// approvedNowFn 校验时钟源，测试可注入。
var approvedNowFn = func() time.Time { return time.Now() }

// canonicalCmdHash 命令集规范化哈希：逐条 TrimSpace 后以 "\n" join，sha256 hex。
// 主仓在渲染命令集后按同一口径计 hash 入 token；本侧对入参命令重算比对——
// 两端漂移由契约文档 golden vector + 双侧测试钉死。
func canonicalCmdHash(cmds []string) string {
	trimmed := make([]string, len(cmds))
	for i, c := range cmds {
		trimmed[i] = strings.TrimSpace(c)
	}
	sum := sha256.Sum256([]byte(strings.Join(trimmed, "\n")))
	return hex.EncodeToString(sum[:])
}

// mintExecToken 测试/契约文档用签发器（主仓 approval_svc.MintExecToken 同构；
// 运行时本包只校验不签发）。
func mintExecToken(secret string, p execTokenPayload) (string, error) {
	if secret == "" {
		return "", errors.New("empty approval secret")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := tokenB64.EncodeToString(raw)
	return body + "." + signTokenMAC(secret, body), nil
}

func signTokenMAC(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return tokenB64.EncodeToString(mac.Sum(nil))
}

// verifyExecToken 三段校验：MAC（常数时间比对）→ 载荷绑定（host/approval_id/
// cmd_hash）→ 时效与一次性（expires_at + nonce 进程内消费）。
// 返回解封载荷供审计；任何一段失败返回带指路的错误。
func verifyExecToken(secret, token, host, approvalID string, cmds []string) (execTokenPayload, error) {
	if secret == "" {
		return execTokenPayload{}, errors.New("approved execution disabled: BQ_APPROVAL_SECRET is not configured on the ask-ops server (platform staging must inject it)")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return execTokenPayload{}, errors.New("invalid execution token format (expected payload.mac)")
	}
	mac := signTokenMAC(secret, parts[0])
	if subtle.ConstantTimeCompare([]byte(mac), []byte(parts[1])) != 1 {
		return execTokenPayload{}, errors.New("invalid execution token signature")
	}
	raw, err := tokenB64.DecodeString(parts[0])
	if err != nil {
		return execTokenPayload{}, fmt.Errorf("invalid execution token payload: %v", err)
	}
	var p execTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return execTokenPayload{}, fmt.Errorf("invalid execution token payload: %v", err)
	}
	if p.ExpiresAt <= approvedNowFn().Unix() {
		return execTokenPayload{}, fmt.Errorf("execution token expired (expires_at %d)", p.ExpiresAt)
	}
	if p.Host != host {
		return execTokenPayload{}, fmt.Errorf("execution token is bound to host %q, refusing to run on %q", p.Host, host)
	}
	if p.ApprovalID != approvalID {
		return execTokenPayload{}, fmt.Errorf("execution token is bound to approval_id %s, got %s", p.ApprovalID, approvalID)
	}
	if want := canonicalCmdHash(cmds); p.CmdHash != want {
		return execTokenPayload{}, errors.New("execution token does not match the submitted commands (cmd_hash mismatch): commands must be executed verbatim as approved")
	}
	if p.Nonce == "" {
		return execTokenPayload{}, errors.New("execution token missing nonce")
	}
	if !nonceConsume(p.Nonce) {
		return execTokenPayload{}, errors.New("execution token nonce already used (replay rejected)")
	}
	return p, nil
}

// ---- nonce 进程内一次性消费（防同进程重放；跨进程一次性由平台先核销后派发保证）----

const maxNonceCache = 4096

var (
	nonceMu    sync.Mutex
	nonceSeen  = map[string]struct{}{}
	nonceQueue []string
)

// nonceConsume 未见过则记入并返回 true；见过返回 false。超上限按 FIFO 淘汰
// （长生命周期进程的内存上界；被淘汰的 nonce 重放窗口已远超 token TTL）。
func nonceConsume(n string) bool {
	nonceMu.Lock()
	defer nonceMu.Unlock()
	if _, ok := nonceSeen[n]; ok {
		return false
	}
	nonceSeen[n] = struct{}{}
	nonceQueue = append(nonceQueue, n)
	for len(nonceQueue) > maxNonceCache {
		delete(nonceSeen, nonceQueue[0])
		nonceQueue = nonceQueue[1:]
	}
	return true
}

// resetNonceStore 测试隔离用。
func resetNonceStore() {
	nonceMu.Lock()
	defer nonceMu.Unlock()
	nonceSeen = map[string]struct{}{}
	nonceQueue = nil
}

// ---- 结构层（变更面口径：拒控制字符/命令替换/未闭合引号；放行管道重定向）----

// approvedStructuralReject 变更命令的结构层扫描。与 readonly 的 structuralReject
// 的差异：引号外的 ; & | < > 是审批文本的合法组成（tune 类处方天然需要
// `echo ... > /etc/sysctl.d/...`），不拒；仍拒的是一切命令替换面（未加单引号
// 的反引号与 $(）、控制字符/换行（逐条单命令不变式）与行接续。
func approvedStructuralReject(cmd string) string {
	runes := []rune(cmd)
	quoteCtx := func(i int) string {
		lo := max(0, i-12)
		hi := min(len(runes), i+12)
		return strings.TrimSpace(string(runes[lo:hi]))
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if inSingle {
			if r == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if r == '\\' && i+1 < len(runes) {
				i++
				continue
			}
			switch r {
			case '"':
				inDouble = false
			case '`':
				return fmt.Sprintf("forbidden backtick inside double quotes near %q (command substitution)", quoteCtx(i))
			case '$':
				if i+1 < len(runes) && runes[i+1] == '(' {
					return fmt.Sprintf("forbidden $( inside double quotes near %q (command substitution)", quoteCtx(i))
				}
			}
			continue
		}
		if r < 0x20 || r == 0x7f {
			return "control character in command (one plain command per entry)"
		}
		switch r {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '`':
			return fmt.Sprintf("forbidden backtick near %q (command substitution)", quoteCtx(i))
		case '$':
			if i+1 < len(runes) && runes[i+1] == '(' {
				return fmt.Sprintf("forbidden $( near %q (command substitution)", quoteCtx(i))
			}
		}
	}
	if inSingle || inDouble {
		return "unterminated quote in command"
	}
	if strings.HasSuffix(strings.TrimSpace(cmd), "\\") {
		return "trailing backslash (line continuation) rejected"
	}
	return ""
}

// ---- 黑名单层：灾难正则（terminalx safety.go 灾难集平移）----

// approvedDenyRe 恒拒灾难集——与审批正交：这类命令破坏的是机器本身，不属于
// 「人可以批准的变更」。只收数据毁灭面；stop/kill/restart 等是合法变更动作。
var approvedDenyRe = []*regexp.Regexp{
	regexp.MustCompile(`rm\s+(-[a-zA-Z]*[rf][a-zA-Z]*\s+)+/*\s*$`),      // rm -rf /（含旗标组合形态）
	regexp.MustCompile(`rm\s+-[a-zA-Z]*[rf][a-zA-Z]*\s+/\*`),            // rm -rf /*
	regexp.MustCompile(`\bmkfs(\.\w+)?\b`),                               // mkfs / mkfs.ext4
	regexp.MustCompile(`\bwipefs\b`),                                     // 抹签名
	regexp.MustCompile(`\bblkdiscard\b`),                                 // 整盘丢弃
	regexp.MustCompile(`dd\s+[^\n]*of=/dev/(sd|nvme|vd|hd|mmcblk)`),      // 裸设备写
	regexp.MustCompile(`>\s*/dev/(sd|nvme|vd|hd|mmcblk)`),                // 重定向写裸设备
	regexp.MustCompile(`:\(\)\s*\{\s*:\|:&\s*\}\s*;?\s*:`),               // fork 炸弹
	regexp.MustCompile(`chmod\s+(-R\s+)?777\s+/\s*$`),                    // 全盘 777
}

// approvedBlacklisted 命中任一灾难正则返回首个命中说明。
func approvedBlacklisted(cmd string) string {
	for _, re := range approvedDenyRe {
		if re.MatchString(cmd) {
			return fmt.Sprintf("catastrophic pattern rejected even with approval: %s", re.String())
		}
	}
	return ""
}

// vetApprovedCommands 结构层+黑名单层逐条受审；命中即整批拒绝（带序号）。
func vetApprovedCommands(cmds []string) error {
	for i, c := range cmds {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("commands[%d]: empty command", i)
		}
		if msg := approvedStructuralReject(c); msg != "" {
			return fmt.Errorf("commands[%d]: %s", i, msg)
		}
		if msg := approvedBlacklisted(c); msg != "" {
			return fmt.Errorf("commands[%d]: %s", i, msg)
		}
	}
	return nil
}

// ---- 预算与执行 ----

// 变更面预算：单命令缺省 120s（装包/重载服务远超只读探测的 30s），钳制
// 5-600s；整批总预算上界 900s（防慢速滴流挂死会话，同时容纳 10 条慢命令）。
const (
	approvedTimeoutDefault = 120
	approvedTimeoutMax     = 600
	approvedTotalBudgetMax = 900
)

func clampApprovedTimeout(n int) int { return min(max(n, 5), approvedTimeoutMax) }

// readApprovedTimeoutSeconds timeout_seconds 解析（宽容数字形态，同
// readTimeoutSeconds 口径），缺省 120、钳制 5-600。
func readApprovedTimeoutSeconds(req mcp.CallToolRequest) (int, error) {
	v, ok := req.GetArguments()["timeout_seconds"]
	if !ok || v == nil {
		return approvedTimeoutDefault, nil
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return approvedTimeoutDefault, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, errors.New("invalid timeout_seconds (integer 5-600 expected)")
		}
		return clampApprovedTimeout(n), nil
	case float64:
		return clampApprovedTimeout(int(t)), nil
	case int:
		return clampApprovedTimeout(t), nil
	default:
		return 0, errors.New("invalid timeout_seconds (integer 5-600 expected)")
	}
}

// readApprovalID approval_id 解析：平台审批单 id 为字符串（appr-<case>-<rand>），
// 宽容数字形态（拼成字符串）。
func readApprovalID(req mcp.CallToolRequest) (string, error) {
	v, ok := req.GetArguments()["approval_id"]
	if !ok || v == nil {
		return "", errors.New("approval_id is required")
	}
	switch t := v.(type) {
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return "", errors.New("approval_id is required")
		}
		return s, nil
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), nil
	case int64:
		return strconv.FormatInt(t, 10), nil
	case int:
		return strconv.Itoa(t), nil
	default:
		return "", errors.New("invalid approval_id (approval id string expected)")
	}
}

// execApprovedSingleFn 单命令执行槽位（可注入）：与 execSingleFn 同构，差异
// 仅在整批总预算上界（变更面放开 60s 硬顶，由 totalSec 传入）。
var execApprovedSingleFn = func(host, script string, timeoutSec, totalSec int) (string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatusBudget(host, []string{script}, timeoutSec, totalSec)
		if len(timedOut) > 0 && timedOut[0] {
			return outs[0], errors.New("timed out")
		}
		if len(outs) > 0 {
			return outs[0], nil
		}
		return "", nil
	}
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return "", derr
	}
	conn, err := dialFn(host, timeoutSec)
	if err != nil {
		return "", fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	outs, err := conn.BatchBudgetCap(host, []string{script}, timeoutSec, totalSec, delim, sshx.DefaultStreamCap)
	if err != nil {
		if len(outs) > 0 {
			return outs[0], err // 超时部分输出随错误带回
		}
		return "", err
	}
	if len(outs) == 0 {
		return "", nil
	}
	return outs[0], nil
}

// execApprovedMultiFn 批量执行槽位（可注入）：execMultiFn 的预算放开变体。
var execApprovedMultiFn = func(host string, scripts []string, timeoutSec, totalSec int) ([]string, error) {
	if isLocalFn(host) {
		outs, timedOut := sshx.BatchLocalStatusBudget(host, scripts, timeoutSec, totalSec)
		for _, to := range timedOut {
			if to {
				return outs, errors.New("timed out")
			}
		}
		return outs, nil
	}
	delim, derr := sshx.RandomDelimiter()
	if derr != nil {
		return nil, derr
	}
	conn, err := dialFn(host, timeoutSec)
	if err != nil {
		return nil, fmt.Errorf("SSH batch to %s failed: %v", host, err)
	}
	defer func() { _ = conn.Close() }()
	return conn.BatchBudgetCap(host, scripts, timeoutSec, totalSec, delim, sshx.DefaultStreamCap)
}

// ---- 结果形态 ----

// runApprovedPayload run_approved_command 的成功形态：对齐 runReadonlyPayload
// 并附 approval_id（审计回联）。
type runApprovedPayload struct {
	Command    string `json:"command"`
	ApprovalID string `json:"approval_id"`
	Output     string `json:"output"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out,omitempty"`
}

// approvalDeniedText 凭据/守卫拒绝的统一出口：裸 {"error": ...}（包内约定），
// 文案指路平台审批流——readonly.go kubectlGuard 的 "approval path required"
// 预留文案在此成为真实通道。
func approvalDeniedText(msg string) string {
	return errText(msg + "; approved change execution requires a platform approval: submit the change as a prescription (requires_approval) and let the human approval flow mint a one-time execution token")
}

// approvedHandler run_approved_command：受审（凭据→结构→黑名单）→ 执行 →
// 解析退出码与截断；全路径落审计。
func approvedHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		cmds := []string{req.GetString("command", "")}
		approvalID, aerr := readApprovalID(req)
		if aerr != nil {
			return mcp.NewToolResultText(errText(aerr.Error())), nil
		}
		token := req.GetString("token", "")
		timeout, terr := readApprovedTimeoutSeconds(req)
		if terr != nil {
			return mcp.NewToolResultText(errText(terr.Error())), nil
		}
		execute := func(script string) (string, error) {
			return execApprovedSingleFn(host, script, timeout, min(timeout, approvedTotalBudgetMax))
		}
		return mcp.NewToolResultText(runApprovedOne(host, cmds, approvalID, token, execute)), nil
	}
}

// runApprovedOne 单命令路径（1 条）。execute 为执行器注入点（单命令闭包）。
func runApprovedOne(host string, cmds []string, approvalID string, token string,
	execute func(script string) (string, error)) string {
	if verr := vetApprovedCommands(cmds); verr != nil {
		auditApproved(host, cmds, approvalID, nil, verr.Error())
		return approvalDeniedText(verr.Error())
	}
	payload, verr := verifyExecToken(os.Getenv(approvalSecretEnv), token, host, approvalID, cmds)
	if verr != nil {
		auditApproved(host, cmds, approvalID, nil, verr.Error())
		return approvalDeniedText(verr.Error())
	}
	script := buildReadonlyScript(strings.TrimSpace(cmds[0]))
	out, xerr := execute(script)
	if xerr != nil && !strings.Contains(xerr.Error(), "timed out") {
		auditApproved(host, cmds, approvalID, nil, xerr.Error())
		return errText(xerr.Error())
	}
	exitCode, out := parseRCMarker(out)
	out, truncated := tailCap(out)
	auditApproved(host, cmds, approvalID, exitCode, "")
	return marshalStr(runApprovedPayload{
		Command: strings.TrimSpace(cmds[0]), ApprovalID: payload.ApprovalID,
		Output: out, ExitCode: exitCode, Truncated: truncated,
		TimedOut: xerr != nil,
	})
}

// approvedBatchHandler run_approved_commands：批量形态（1-10 条），整批共享
// 一张凭据（cmd_hash 覆盖全批原文），单连接整批执行。
func approvedBatchHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		rawCmds, err := req.RequireStringSlice("commands")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(rawCmds) == 0 || len(rawCmds) > maxBatchCommands {
			return mcp.NewToolResultText(errText(fmt.Sprintf(
				"commands must contain 1-%d entries, got %d", maxBatchCommands, len(rawCmds)))), nil
		}
		approvalID, aerr := readApprovalID(req)
		token := req.GetString("token", "")
		if aerr != nil {
			return mcp.NewToolResultText(errText(aerr.Error())), nil
		}
		timeout, terr := readApprovedTimeoutSeconds(req)
		if terr != nil {
			return mcp.NewToolResultText(errText(terr.Error())), nil
		}
		total := min(timeout*len(rawCmds), approvedTotalBudgetMax)

		if verr := vetApprovedCommands(rawCmds); verr != nil {
			auditApproved(host, rawCmds, approvalID, nil, verr.Error())
			return mcp.NewToolResultText(approvalDeniedText(verr.Error())), nil
		}
		payload, verr := verifyExecToken(os.Getenv(approvalSecretEnv), token, host, approvalID, rawCmds)
		if verr != nil {
			auditApproved(host, rawCmds, approvalID, nil, verr.Error())
			return mcp.NewToolResultText(approvalDeniedText(verr.Error())), nil
		}
		scripts := make([]string, len(rawCmds))
		for i, c := range rawCmds {
			scripts[i] = buildReadonlyScript(strings.TrimSpace(c))
		}
		outs, xerr := execApprovedMultiFn(host, scripts, timeout, total)
		timedOutBatch := xerr != nil && strings.Contains(xerr.Error(), "timed out")
		if xerr != nil && !timedOutBatch {
			auditApproved(host, rawCmds, approvalID, nil, xerr.Error())
			return mcp.NewToolResultText(errText(xerr.Error())), nil
		}
		results := make([]runApprovedPayload, 0, len(rawCmds))
		for i, c := range rawCmds {
			out := ""
			if i < len(outs) {
				out = outs[i]
			}
			exitCode, out := parseRCMarker(out)
			out, truncated := tailCap(out)
			results = append(results, runApprovedPayload{
				Command: strings.TrimSpace(c), ApprovalID: payload.ApprovalID,
				Output: out, ExitCode: exitCode, Truncated: truncated,
				TimedOut: timedOutBatch && exitCode == nil,
			})
		}
		auditApproved(host, rawCmds, approvalID, nil, "")
		return mcp.NewToolResultText(marshalStr(struct {
			Results []runApprovedPayload `json:"results"`
		}{Results: results})), nil
	}
}
