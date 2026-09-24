// 八工具接线 + 安全门串联：terminal-assistant MCP server 的 Go 移植主体。
//
// 工具描述 = terminal-assistant/server.py 各 @mcp.tool docstring 逐字；
// schema 形态对齐 Python（required 集与 FastMCP 一致——对拍 harness 的
// tools/list 归一面只比 names+required）。业务错误一律以 _ok/_err/
// _confirmation_required 信封（result 包）经 NewToolResultText 返回，
// isError=false；仅 host/command/action/service/path 缺失这类 schema 违约
// 走 isError（Python 侧由 FastMCP 入参校验承担，对齐 askops 惯例）。
//
// 安全门串联（_safety_gate，server.py:78-95）：黑名单 → 风险评级 →
// 令牌验证/签发。SafetyGate 返回 ""=放行，非 ""=拦截响应文本（原样上送）。
// 八工具中 terminal_session 无门（Python 同）；shell/ssh_execute 的 action
// 为 None（Go 空串），其余工具传 action 参与分级。
//
// 真值语义对齐（Python falsy vs Go 零值，逐分支核实）：
//   - `if confirm_token:`（真值）→ Go confirmToken != ""（门内）；
//     `confirmed=confirm_token is not None` → optString 的 presence 位
//     （显式传 "" 视同已确认——Python is not None 语义，测试钉点）；
//   - `if not host/mode/owner/package/params` → Go == ""；
//   - `value is None`（identity）→ optString presence（"" 合法，测试钉点）。
//
// 既知差异（记录在案）：
//   - result 包信封为紧凑 JSON，Python json.dumps 缺省分隔符带空格——字节级
//     形态差异由对拍 harness 的 json.loads/sort_keys 归一吸收（Task 2 裁决）；
//   - timeout 非整数入参：FastMCP schema 校验拒绝，Go GetInt 回退默认 30；
//   - dns 的 IP 校验 ipaddress.ip_address vs net.ParseIP：Python 3.9.5+ 拒
//     前导零 IPv4，Go 同拒；其余实践覆盖一致。
//
// 真相源：terminal-assistant/server.py:156-360（八工具 handler 全文）；
// :17（FastMCP("terminal-assistant")）。
package terminalx

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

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

// ---- 安全门（_safety_gate，server.py:78-95）----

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

// ---- _exec_and_log（server.py:109-153）----

// execPayload _ok 数据体（stdout/stderr/exit_code 键序同 Python dict 插入序）。
type execPayload struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// sudoPasswordMsg Python SudoPasswordError 的缺省消息（ssh_pool.py:32-37）：
// 服务器层上送 Python 原文，sshx.ErrSudoPassword 的英文哨兵文本不外泄。
const sudoPasswordMsg = "命令需要 sudo 密码，请配置 NOPASSWD 或使用 pkexec 执行"

// execAndLog 执行命令并记录审计日志：session_id 为空先做 check_host 预检
// （HOST_UNREACHABLE），再 Dispatch；错误经 CodeFor 分类（except 链同序），
// 成功审计 exit_code 并回 _ok 信封。meta 变参=请求侧上下文（批次五十六 B，
// 宿主 _meta 透传；不传即无 request_context 字段，与 Python 基线对齐不破）。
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

// ---- shell_quote（shlex.quote 等价，与 askops 同源实现）----

// shlexUnsafe shlex.quote 的特殊字符判定（CPython shlex.py 逐字，re.ASCII）。
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// shellQuote shlex.quote 等价：空串 → ”；无特殊字符原样；否则单引号包裹，
// 内嵌单引号按 '"'"' 拼接。
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ---- shlex.split 移植（system_manager network params 分词）----

// isShlexSpace shlex.whitespace = ' \t\r\n'（Python 3.14 原文，无 \v/\f）。
func isShlexSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n'
}

// shlexSplit CPython shlex.split(s)（posix=True、whitespace_split=True、
// commenters=”）的逐行移植：read_token 状态机（' '/'a'/引号/转义）+
// 迭代终止（未引用的空 token → None）。期望值由 CPython 实测取证
// （python3.14，2026-09-13，见 terminalx_test.go 用例表）。
func shlexSplit(s string) ([]string, error) {
	runes := []rune(s)
	var tokens []string
	pos := 0
	for {
		tok, quoted, err := readShlexToken(runes, &pos)
		if err != nil {
			return nil, err
		}
		if tok == "" && !quoted { // Python: result == '' and not quoted → None（迭代结束）
			return tokens, nil
		}
		tokens = append(tokens, tok)
	}
}

// readShlexToken CPython shlex.shlex.read_token 的 posix+whitespace_split
// 分支移植，产出单个 token。quoted 报告本 token 是否经过引号状态
// （空串但 quoted 仍是合法 token，如 'a "" b' 的中间 ”）。
// 错误与 CPython 同文："No closing quotation" / "No escaped character"。
func readShlexToken(runes []rune, pos *int) (string, bool, error) {
	quoted := false
	escapedstate := ' '
	state := ' '
	var token strings.Builder
	for {
		var next rune
		eof := *pos >= len(runes)
		if !eof {
			next = runes[*pos]
			*pos++
		}
		switch state {
		case '\\': // 转义状态：引号内仅引号/反斜杠可转义，其余保留反斜杠
			if eof {
				return "", false, errors.New("No escaped character") //nolint:staticcheck // 逐字对拍 CPython shlex 原文，大小写即契约
			}
			if (escapedstate == '\'' || escapedstate == '"') && next != '\\' && next != escapedstate {
				token.WriteRune('\\')
			}
			token.WriteRune(next)
			state = escapedstate
		case ' ': // 空白状态
			if eof {
				return "", false, nil // Python state=None → 下轮 None 终止
			}
			switch {
			case isShlexSpace(next):
				if token.Len() > 0 || quoted {
					return token.String(), quoted, nil
				}
			case next == '\\':
				escapedstate = 'a'
				state = '\\'
			case next == '\'' || next == '"':
				state = next
			default: // wordchars 与 whitespace_split 分支效果一致：一切非空白入词
				token.WriteRune(next)
				state = 'a'
			}
		case '\'', '"': // 引号状态（posix：引号本身不进 token）
			quoted = true
			if eof {
				return "", false, errors.New("No closing quotation") //nolint:staticcheck // 同上
			}
			switch {
			case next == state:
				state = 'a'
			case state == '"' && next == '\\': // escapedquotes='"'：仅双引号内转义
				escapedstate = state
				state = '\\'
			default:
				token.WriteRune(next)
			}
		case 'a': // 词状态
			if eof {
				return token.String(), quoted, nil
			}
			switch {
			case isShlexSpace(next):
				state = ' '
				if token.Len() > 0 || quoted {
					return token.String(), quoted, nil
				}
			case next == '\'' || next == '"':
				state = next
			case next == '\\':
				escapedstate = 'a'
				state = '\\'
			default:
				token.WriteRune(next)
			}
		default: // state == 0（None）：上次已终止，防御分支
			return "", false, nil
		}
	}
}

// ---- handler 公用 ----

// optString 可选 string 参数：(值, 是否显式传入且非 null)。JSON null 视同未传
// （Python None 语义）。非 string 类型 Python 侧由 FastMCP 入参校验拒绝，
// 本侧回退零值（记录在案的边界差异）。
func optString(req mcp.CallToolRequest, key string) (string, bool) {
	v, ok := req.GetArguments()[key]
	if !ok || v == nil {
		return "", false
	}
	s, _ := v.(string)
	return s, true
}

// text 载荷响应（isError=false；业务错误同 Python 以信封 JSON 文本承载）。
func text(s string) *mcp.CallToolResult { return mcp.NewToolResultText(s) }

// ---- 八工具 ----

func shellExecuteHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		command, err := req.RequireString("command")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		token, hasToken := optString(req, "confirm_token")
		timeout := req.GetInt("timeout", 30)
		desc := fmt.Sprintf("执行命令: %s", command)
		if blocked := SafetyGate("shell_execute", "", command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "shell_execute", "", command, timeout, "", hasToken, requestContext(req))), nil
	}
}

func sshExecuteHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		command, err := req.RequireString("command")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		sessionID, _ := optString(req, "session_id")
		token, hasToken := optString(req, "confirm_token")
		timeout := req.GetInt("timeout", 30)
		desc := fmt.Sprintf("在会话中执行: %s", command)
		if blocked := SafetyGate("ssh_execute", "", command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "ssh_execute", "", command, timeout, sessionID, hasToken, requestContext(req))), nil
	}
}

func terminalSessionHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		switch action {
		case "create":
			host, _ := optString(req, "host")
			if host == "" {
				return text(result.Err(result.CodeInvalidParams, "create 操作需要 host 参数", "请传入目标主机地址")), nil
			}
			if isLocalFn(host) {
				return text(result.Err(result.CodeNotSupported, "本机不支持持久会话", "对本地目标请改用 shell_execute 直接执行命令")), nil
			}
			if cerr := checkHostFn(host); cerr != nil {
				Audit(AuditOp{Host: host, Tool: "terminal_session", Command: "create", ErrorCode: result.CodeHostUnreachable, RequestContext: requestContext(req)})
				return text(result.Err(result.CodeHostUnreachable, cerr.Error(), "请检查目标主机地址与 SSH 端口可达性")), nil
			}
			sid, err := sessionPool().Create(host)
			if err != nil {
				return text(result.Err(result.CodeSSHError, fmt.Sprintf("创建会话失败: %v", err), "请检查主机连通性和凭据")), nil
			}
			rc := 0
			Audit(AuditOp{Host: host, Tool: "terminal_session", Command: "create", ExitCode: &rc, SessionID: sid, RequestContext: requestContext(req)})
			return text(result.OK(createdSession{SessionID: sid, Host: host})), nil
		case "close":
			sid, _ := optString(req, "session_id")
			if sid == "" {
				return text(result.Err(result.CodeInvalidParams, "close 操作需要 session_id 参数", "")), nil
			}
			if sessionPool().Close(sid) {
				return text(result.OK(closedSession{Closed: sid})), nil
			}
			return text(result.Err(result.CodeSessionNotFound, fmt.Sprintf("会话 %s 不存在", sid), "")), nil
		case "list":
			return text(result.OK(sessionList{Sessions: sessionPool().List()})), nil
		default:
			return text(result.Err(result.CodeInvalidParams, fmt.Sprintf("不支持的 action: %s", action), "可选: create, close, list")), nil
		}
	}
}

// createdSession/closedSession/sessionList _ok 数据体（键序同 Python dict）。
type createdSession struct {
	SessionID string `json:"session_id"`
	Host      string `json:"host"`
}

type closedSession struct {
	Closed string `json:"closed"`
}

type sessionList struct {
	Sessions []SessionView `json:"sessions"`
}

// ---- action 白名单（server.py:20-24 逐字）与排序清单（错误串用）----
// newActionSet 复用 safety.go 的实现。

// sortedActions Python sorted(ACTIONS) 语义（错误串 "可选: ..." 清单）。
func sortedActions(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// invalidAction "不支持的 action: X" / "可选: ..."（terminal_session 外的
// 五个 manager 共用模板；terminal_session 的清单为字面 create, close, list）。
func invalidAction(action string, set map[string]struct{}) string {
	return result.Err(result.CodeInvalidParams,
		fmt.Sprintf("不支持的 action: %s", action),
		"可选: "+strings.Join(sortedActions(set), ", "))
}

var (
	serviceActionSet = newActionSet("start", "stop", "restart", "enable", "disable", "status")
	fileActionSet    = newActionSet("read", "write", "delete", "list", "chmod", "chown")
	configActionSet  = newActionSet("read", "set", "backup", "restore")
	packageActionSet = newActionSet("install", "remove", "update", "list", "info")
	systemActionSet  = newActionSet("hostname", "time", "network", "dns", "info")
)

func serviceManagerHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		service, err := req.RequireString("service")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		token, hasToken := optString(req, "confirm_token")
		if _, ok := serviceActionSet[action]; !ok {
			return text(invalidAction(action, serviceActionSet)), nil
		}
		command := fmt.Sprintf("systemctl %s %s", action, shellQuote(service))
		desc := fmt.Sprintf("对 %s 上的 %s 服务执行 %s", host, service, action)
		if blocked := SafetyGate("service_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "service_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

// _MODE_RE/_OWNER_RE/_KEY_RE（server.py:26-28 原文；fullmatch → Go 锚定）。
var (
	keyRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	modeRe  = regexp.MustCompile(`^[0-7]{3,4}$`)
	ownerRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*(:[A-Za-z_][A-Za-z0-9_.-]*)?$`)
)

func fileManagerHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		token, hasToken := optString(req, "confirm_token")
		if _, ok := fileActionSet[action]; !ok {
			return text(invalidAction(action, fileActionSet)), nil
		}

		qpath := shellQuote(path)
		var command string
		switch action {
		case "write":
			content, hasContent := optString(req, "content")
			if !hasContent {
				return text(result.Err(result.CodeInvalidParams, "write 操作需要 content 参数", "")), nil
			}
			// base64 stdin 编码：任意 UTF-8 内容不接触 shell 元字符
			b64 := base64.StdEncoding.EncodeToString([]byte(content))
			command = fmt.Sprintf("printf %%s '%s' | base64 -d > %s", b64, qpath)
		case "read":
			command = fmt.Sprintf("cat %s", qpath)
		case "delete":
			command = fmt.Sprintf("rm -f %s", qpath)
		case "list":
			command = fmt.Sprintf("ls -la %s", qpath)
		case "chmod":
			mode, _ := optString(req, "mode")
			if mode == "" || !modeRe.MatchString(mode) {
				return text(result.Err(result.CodeInvalidParams, "chmod 需要 3-4 位八进制 mode", "如 755 或 4755")), nil
			}
			command = fmt.Sprintf("chmod %s %s", mode, qpath)
		default: // chown
			owner, _ := optString(req, "owner")
			if owner == "" || !ownerRe.MatchString(owner) {
				return text(result.Err(result.CodeInvalidParams, "chown 需要 owner[:group] 格式", "如 root 或 root:root")), nil
			}
			command = fmt.Sprintf("chown %s %s", owner, qpath)
		}

		desc := fmt.Sprintf("对 %s 上的 %s 执行 %s", host, path, action)
		if blocked := SafetyGate("file_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "file_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

// backupCmd config_manager 的备份命令（set 前置备份与 backup action 同款）。
func backupCmd(qpath string) string {
	return fmt.Sprintf("cp %s %s.bak.$(date +%%Y%%m%%d%%H%%M%%S)", qpath, qpath)
}

// escapeSed sed 替换体转义（server.py:277 顺序：\ → / → &）。
func escapeSed(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `/`, `\/`)
	v = strings.ReplaceAll(v, `&`, `\&`)
	return v
}

func configManagerHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		token, hasToken := optString(req, "confirm_token")
		if _, ok := configActionSet[action]; !ok {
			return text(invalidAction(action, configActionSet)), nil
		}

		qpath := shellQuote(path)
		var command string
		switch action {
		case "read":
			command = fmt.Sprintf("cat %s", qpath)
		case "backup":
			command = backupCmd(qpath)
		case "restore":
			command = fmt.Sprintf(`cp "$(ls -t %s.bak.* 2>/dev/null | head -1)" %s`, qpath, qpath)
		default: // set
			key, _ := optString(req, "key")
			value, hasValue := optString(req, "value")
			// Python `if not key or value is None`：空 key 拒；value 空串合法
			if key == "" || !hasValue {
				return text(result.Err(result.CodeInvalidParams, "set 操作需要 key 和 value 参数", "")), nil
			}
			if !keyRe.MatchString(key) {
				return text(result.Err(result.CodeInvalidParams, "key 必须为合法标识符", "如 Hostname、SSH_USER")), nil
			}
			command = fmt.Sprintf("sed -i 's/^%s\\s*=.*/%s=%s/' %s", key, key, escapeSed(value), qpath)
		}

		desc := fmt.Sprintf("对 %s 上的配置文件 %s 执行 %s", host, path, action)
		if blocked := SafetyGate("config_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}

		if action == "set" { // set 先备份（_dispatch 直调，不再 check_host）
			br, derr := dispatchFn(host, backupCmd(qpath), 30, "")
			if derr != nil {
				return text(result.Err(result.CodeSSHError, fmt.Sprintf("备份执行失败: %v", derr), "请检查目标主机连通性")), nil
			}
			if br.ExitCode != 0 {
				Audit(AuditOp{Host: host, Tool: "config_manager", Command: backupCmd(qpath),
					ExitCode: &br.ExitCode, Confirmed: hasToken, ErrorCode: result.CodeBackupFailed, RequestContext: requestContext(req)})
				return text(result.Err(result.CodeBackupFailed, fmt.Sprintf("备份失败: %s", br.Stderr), "请检查路径存在性与权限")), nil
			}
		}

		return text(execAndLog(host, "config_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

func packageManagerHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		pkg, _ := optString(req, "package")
		token, hasToken := optString(req, "confirm_token")
		if _, ok := packageActionSet[action]; !ok {
			return text(invalidAction(action, packageActionSet)), nil
		}
		if (action == "install" || action == "remove" || action == "update") && pkg == "" {
			return text(result.Err(result.CodeInvalidParams, fmt.Sprintf("%s 操作需要 package 参数", action), "")), nil
		}

		qpkg := ""
		if pkg != "" {
			qpkg = shellQuote(pkg)
		}
		var command string
		switch action {
		case "install":
			command = fmt.Sprintf("yum install -y %s", qpkg)
		case "remove":
			command = fmt.Sprintf("yum remove -y %s", qpkg)
		case "update":
			command = fmt.Sprintf("yum update -y %s", qpkg)
		case "list":
			command = strings.TrimSpace(fmt.Sprintf("yum list installed %s", qpkg))
		default: // info
			command = strings.TrimSpace(fmt.Sprintf("yum info %s", qpkg))
		}
		pkgDisp := pkg
		if pkgDisp == "" { // Python `package or '全部'`
			pkgDisp = "全部"
		}
		desc := fmt.Sprintf("在 %s 上%s软件包 %s", host, action, pkgDisp)
		if blocked := SafetyGate("package_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "package_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

func systemManagerHandler() server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		host, err := req.RequireString("host")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		params, _ := optString(req, "params")
		token, hasToken := optString(req, "confirm_token")
		if _, ok := systemActionSet[action]; !ok {
			return text(invalidAction(action, systemActionSet)), nil
		}

		var command string
		switch action {
		case "hostname":
			if params != "" {
				command = fmt.Sprintf("hostnamectl set-hostname %s", shellQuote(params))
			} else {
				command = "hostnamectl"
			}
		case "time":
			if params != "" {
				command = fmt.Sprintf("timedatectl set-time %s", shellQuote(params))
			} else {
				command = "timedatectl"
			}
		case "network":
			if params == "" {
				command = "ip addr show"
			} else {
				tokens, serr := shlexSplit(params)
				if serr != nil {
					return text(result.Err(result.CodeInvalidParams, fmt.Sprintf("非法 network params: %s", params), "请检查引号配对")), nil
				}
				quoted := make([]string, len(tokens))
				for i, tk := range tokens {
					quoted[i] = shellQuote(tk)
				}
				command = fmt.Sprintf("nmcli connection modify %s", strings.Join(quoted, " "))
			}
		case "dns":
			if params == "" {
				command = "cat /etc/resolv.conf"
			} else {
				if net.ParseIP(params) == nil { // ipaddress.ip_address 等价校验
					return text(result.Err(result.CodeInvalidParams, fmt.Sprintf("非法 DNS 地址: %s", params), "需为合法 IPv4/IPv6 地址")), nil
				}
				command = fmt.Sprintf("echo 'nameserver %s' >> /etc/resolv.conf", params)
			}
		default: // info
			command = "uname -a && cat /etc/os-release && free -h && df -h"
		}

		desc := fmt.Sprintf("在 %s 上管理系统参数: %s", host, action)
		if blocked := SafetyGate("system_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "system_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

// ---- 注册（serverkit 快照即 manifest 单源）----

// Register 注册 terminal-assistant 的八工具（顺序对齐 server.py 定义序）。
// 各描述为 server.py @mcp.tool docstring 逐字。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("shell_execute",
		mcp.WithDescription("在目标主机执行单条命令（无状态，每次新建连接）。host 命中本机时走本地 shell，否则走 SSH"),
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
