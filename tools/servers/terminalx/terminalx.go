// 八工具接线 + 安全门串联：terminal-assistant MCP server 主体。
//
// 业务错误一律以 _ok/_err/_confirmation_required 信封（result 包）经 text()（规范
// 双写：structuredContent 主通道 + text 兼容镜像）返回，isError=false；仅
// host/command/action/service/path 缺失这类 schema 违约走 isError。

package terminalx

import (
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---- 可注入接缝（测试用假 executor；生产为真实现）----

var (
	dispatchFn  = Dispatch        // _dispatch
	checkHostFn = sshx.CheckHost  // check_host（HOST_UNREACHABLE 预检）
	isLocalFn   = sshx.IsLocal    // is_local（本机判定）
	sessionPool = DefaultSessions // pool = SSHPool()
)

// ---- 安全门----

// SafetyGate 安全检查门：黑名单 → 风险评级 → 令牌验证/签发。action 空串等价
// Python None（shell/ssh_execute 不带 action）。返回 "" 表示放行，非 "" 为
// 拦截响应文本（调用方原样上送，不再加工）。meta 为请求侧上下文（变参向后
// 兼容：存量调用与测试不传即无 request_context 审计字段）。
func SafetyGate(tool, action, command, host, confirmToken, description string, meta ...map[string]string) string {
	if CheckBlacklist(command) {
		Audit(AuditOp{Host: host, Tool: tool, Command: command, ErrorCode: result.CodeBlacklisted,
			RequestContext: firstMeta(meta)})
		return result.Err(result.CodeBlacklisted, "命令被安全策略禁止: "+command, "该命令不可执行，请使用替代方案")
	}

	risk := AssessRisk(tool, action, command)
	if risk == RiskLow {
		return ""
	}

	// Python `if confirm_token:`：显式空串视同未签发
	if confirmToken != "" {
		if !NewTokenStore().Validate(confirmToken, tool, action, host) {
			return result.Err(result.CodeInvalidToken, "确认令牌无效、已过期或与当前操作不匹配", "请重新发起操作获取新令牌")
		}
		return ""
	}

	token := NewTokenStore().Create(tool, action, host, description)
	return result.ConfirmationRequired(token, string(risk), description)
}

// ---- _exec_and_log----

// execPayload _ok 数据体。
type execPayload struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// sudoPasswordMsg Python SudoPasswordError 的缺省消息：
// 服务器层上送 Python 原文，sshx.ErrSudoPassword 的英文哨兵文本不外泄。
const sudoPasswordMsg = "命令需要 sudo 密码，请配置 NOPASSWD 或使用 pkexec 执行"

// execAndLog 执行命令并记录审计日志：session_id 为空先做 check_host 预检
// （HOST_UNREACHABLE），再 Dispatch；错误经 CodeFor 分类（except 链同序），
// 成功审计 exit_code 并回 _ok 信封。meta 变参=请求侧上下文。
func execAndLog(host, tool, action, command string, timeout int, sessionID string, confirmed bool, meta ...map[string]string) string {
	if sessionID == "" {
		if err := checkHostFn(host); err != nil {
			Audit(AuditOp{Host: host, Tool: tool, Command: command, Confirmed: confirmed,
				SessionID: sessionID, ErrorCode: result.CodeHostUnreachable, RequestContext: firstMeta(meta)})
			return result.Err(result.CodeHostUnreachable, err.Error(), "请检查目标主机地址与 SSH 端口可达性")
		}
	}
	res, err := dispatchFn(host, command, timeout, sessionID)
	if err != nil {
		code := CodeFor(err)
		var msg, sug string
		switch code {
		case result.CodeSudoPassword:
			msg, sug = sudoPasswordMsg, "请在目标主机为目标用户配置 NOPASSWD sudo，或使用 pkexec/直接写入等无需密码的方式"
		case result.CodeExecutionTimeout:
			msg, sug = err.Error(), "请检查命令是否需要交互输入，或增加 timeout 参数"
			// 超时不再盲报：已收部分输出拼进错误消息（Dispatch/池执行器随
			// ErrExecTimeout 带回——丢掉它排障只能重跑整条命令）
			if block := partialOutputBlock(res.Stdout, res.Stderr); block != "" {
				msg += block
			}
		case result.CodeSessionExpired:
			// Python `raise KeyError(...)` 分支 str(e) 为 repr 形态（首尾单引号）
			msg, sug = "'"+err.Error()+"'", "请重新创建会话"
		case result.CodeInvalidParams:
			msg, sug = err.Error(), "请显式传入 host 参数"
		case result.CodeAuthFailed:
			msg, sug = "SSH 认证失败: "+err.Error(), "请检查 AIOPS_SSH_USER 和 AIOPS_SSH_KEY_PATH 配置"
		default:
			msg, sug = "执行失败: "+err.Error(), "请检查目标主机网络连通性"
		}
		Audit(AuditOp{Host: host, Tool: tool, Command: command, Confirmed: confirmed,
			SessionID: sessionID, ErrorCode: code, RequestContext: firstMeta(meta)})
		return result.Err(code, msg, sug)
	}
	Audit(AuditOp{Host: host, Tool: tool, Command: command, ExitCode: &res.ExitCode,
		Confirmed: confirmed, SessionID: sessionID, RequestContext: firstMeta(meta)})
	return result.OK(execPayload(res))
}

// firstMeta 变参取首（nil 安全）。
func firstMeta(meta []map[string]string) map[string]string {
	if len(meta) > 0 {
		return meta[0]
	}
	return nil
}

// partialOutputBlock 超时错误消息的部分输出块（空输出返回 ""）：stderr 优先
// 展示（失败原因面），stdout 截前 2KB 防消息膨胀。
func partialOutputBlock(stdout, stderr string) string {
	var b strings.Builder
	if s := strings.TrimSpace(stderr); s != "" {
		b.WriteString("\n--- partial stderr ---\n" + s)
	}
	if s := strings.TrimSpace(stdout); s != "" {
		if len(s) > 2048 {
			s = s[len(s)-2048:] + "\n…(truncated)"
		}
		b.WriteString("\n--- partial stdout ---\n" + s)
	}
	return b.String()
}

// requestContext 提取请求侧 _meta 的 com.bianque/* 键（批次五十六 B；非字符串值
// 与他方命名空间一律不进审计）。
func requestContext(req mcp.CallToolRequest) map[string]string {
	if req.Params.Meta == nil {
		return nil
	}
	var out map[string]string
	for k, v := range req.Params.Meta.AdditionalFields {
		if !strings.HasPrefix(k, "com.bianque/") {
			continue
		}
		if s, ok := v.(string); ok {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = s
		}
	}
	return out
}

// ---- shell_quote----

// shlexUnsafe shlex.quote 的特殊字符判定。
func optString(req mcp.CallToolRequest, key string) (string, bool) {
	v, ok := req.GetArguments()[key]
	if !ok || v == nil {
		return "", false
	}
	s, _ := v.(string)
	return s, true
}

// text 载荷响应：规范双写（structuredContent 主通道 + text 兼容镜像，同一次
// result.Marshal 字节；批次一百零八）——调用点形态不变。
func text(s string) *mcp.CallToolResult { return serverkit.StructuredRawResult(s) }

// ---- 八工具 ----

func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("shell_execute",
		mcp.WithDescription("在目标主机执行单条命令（无状态，每次新建连接）。host 命中本机时走本地 shell，否则走 SSH"),
		serverkit.WithRawOutputSchema(serverkit.SchemaShellExec),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("command", mcp.Required()),
		mcp.WithNumber("timeout", mcp.DefaultNumber(30)),
		mcp.WithString("confirm_token"),
	), shellExecuteHandler())

	r.Add(mcp.NewTool("ssh_execute",
		mcp.WithDescription("在指定 session 中执行命令（复用 SSH 连接，不跨命令继承 cwd/env）；无 session_id 时等同 shell_execute"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("command", mcp.Required()),
		mcp.WithString("session_id"),
		mcp.WithNumber("timeout", mcp.DefaultNumber(30)),
		mcp.WithString("confirm_token"),
	), sshExecuteHandler())

	r.Add(mcp.NewTool("terminal_session",
		serverkit.WithRawOutputSchema(serverkit.SchemaTerminalSession),
		mcp.WithDescription("管理持久 SSH 会话生命周期（create/close/list）。\ncreate 需要 host 且 host 须为远程（本机不支持持久会话）；close/list 只需 session_id。"),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("host"),
		mcp.WithString("session_id"),
	), terminalSessionHandler())

	r.Add(mcp.NewTool("service_manager",
		mcp.WithDescription("systemd 服务管理（start/stop/restart/enable/disable/status）。host 命中本机时本地执行"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("service", mcp.Required()),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("confirm_token"),
	), serviceManagerHandler())

	r.Add(mcp.NewTool("file_manager",
		mcp.WithDescription("文件操作（read/write/delete/list/chmod/chown）。host 命中本机时本地执行"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithString("content"),
		mcp.WithString("mode"),
		mcp.WithString("owner"),
		mcp.WithString("confirm_token"),
	), fileManagerHandler())

	// section 为 Python 签名接受的未使用参数（schema 对齐保留）
	r.Add(mcp.NewTool("config_manager",
		mcp.WithDescription("配置文件管理（read/set/backup/restore），修改前自动备份。host 命中本机时本地执行"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("path", mcp.Required()),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("key"),
		mcp.WithString("value"),
		mcp.WithString("section"),
		mcp.WithString("confirm_token"),
	), configManagerHandler())

	r.Add(mcp.NewTool("package_manager",
		mcp.WithDescription("yum/rpm 软件包管理（install/remove/update/list/info）。host 命中本机时本地执行"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("package"),
		mcp.WithString("confirm_token"),
	), packageManagerHandler())

	r.Add(mcp.NewTool("system_manager",
		mcp.WithDescription("系统参数管理（hostname/time/network/dns/info）。host 命中本机时本地执行"),
		mcp.WithString("host", mcp.Required()),
		mcp.WithString("action", mcp.Required()),
		mcp.WithString("params"),
		mcp.WithString("confirm_token"),
	), systemManagerHandler())
}
