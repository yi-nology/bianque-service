// MCP 工具 handler 族（自 terminalx.go 拆出）：shell/ssh 执行、会话、服务/文件/配置/
// 包/系统管理七面。
package terminalx

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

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

// createdSession/closedSession/sessionList _ok 数据体。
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

// ---- action 白名单与排序清单（错误串用）----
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
		command := fmt.Sprintf("systemctl %s %s", action, sshx.ShellQuote(service))
		desc := fmt.Sprintf("对 %s 上的 %s 服务执行 %s", host, service, action)
		if blocked := SafetyGate("service_manager", action, command, host, token, desc, requestContext(req)); blocked != "" {
			return text(blocked), nil
		}
		return text(execAndLog(host, "service_manager", action, command, 30, "", hasToken, requestContext(req))), nil
	}
}

// _MODE_RE/_OWNER_RE/_KEY_RE。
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

		qpath := sshx.ShellQuote(path)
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
			// ⭐ 写前捕获改前内容 → 落盘归档（阶段六：控制台「改动」diff 的一半）。
			// 旧内容**不进 tool result**（LLM 上下文零污染），只落盘由控制台取。
			// 归档目录未注入（env 缺省）⇒ 本步空转，能力关闭。
			CaptureBeforeWrite(host, path, qpath, requestContext(req)[metaSessionID])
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

// escapeSed sed 替换体转义。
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

		qpath := sshx.ShellQuote(path)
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
			qpkg = sshx.ShellQuote(pkg)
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
				command = fmt.Sprintf("hostnamectl set-hostname %s", sshx.ShellQuote(params))
			} else {
				command = "hostnamectl"
			}
		case "time":
			if params != "" {
				command = fmt.Sprintf("timedatectl set-time %s", sshx.ShellQuote(params))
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
					quoted[i] = sshx.ShellQuote(tk)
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
