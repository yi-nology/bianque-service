package terminalx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// ---------- 测试夹具 ----------

// callTool 直调 handler，返回 content[0].text（JSON 串）。
func callTool(t *testing.T, h server.ToolHandlerFunc, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{Arguments: args},
	})
	if err != nil {
		t.Fatalf("handler 返回协议层 error: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content 条数 = %d, want 1", len(res.Content))
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] 类型 %T, want mcp.TextContent", res.Content[0])
	}
	return tc.Text, res.IsError
}

// dispatchCall 一次 Dispatch 调用的实参快照（命令构造钉点用）。
type dispatchCall struct {
	host      string
	command   string
	timeout   int
	sessionID string
}

// withDispatch 注入假 executor（假 executor 注入：不触达真实 shell/SSH），
// 返回捕获列表指针。res/err 为每次调用的固定返回。
func withDispatch(t *testing.T, res ExecResult, err error) *[]dispatchCall {
	t.Helper()
	calls := &[]dispatchCall{}
	orig := dispatchFn
	dispatchFn = func(host, command string, timeout int, sessionID string) (ExecResult, error) {
		*calls = append(*calls, dispatchCall{host, command, timeout, sessionID})
		return res, err
	}
	t.Cleanup(func() { dispatchFn = orig })
	return calls
}

// withCheckHostFn 注入 host 预检。
func withCheckHostFn(t *testing.T, fn func(string) error) {
	t.Helper()
	orig := checkHostFn
	checkHostFn = fn
	t.Cleanup(func() { checkHostFn = orig })
}

// withIsLocalFn 注入本机判定。
func withIsLocalFn(t *testing.T, fn func(string) bool) {
	t.Helper()
	orig := isLocalFn
	isLocalFn = fn
	t.Cleanup(func() { isLocalFn = orig })
}

// withSessionPool 注入假会话池（独立于进程级单例，测试互不泄漏）。
func withSessionPool(t *testing.T, s *Sessions) {
	t.Helper()
	orig := sessionPool
	sessionPool = func() *Sessions { return s }
	t.Cleanup(func() { sessionPool = orig })
}

// fakeSessions 构造带假拨号的会话池（不触达真实 SSH）。
func fakeSessions(t *testing.T) *Sessions {
	t.Helper()
	s := NewSessions()
	s.dialFn = func(string, int) (*sshx.Conn, error) { return &sshx.Conn{}, nil }
	return s
}

// withAuditDir 审计落盘指向临时目录，返回目录路径。
func withAuditDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AIOPS_AUDIT_DIR", dir)
	return dir
}

// auditLines 读取并逐行解析 audit.log（断言审计记录内容用）。
func auditLines(t *testing.T, dir string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "audit.log"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("审计行非法 %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// assertAudit 断言恰好有一条审计记录且指定字段相符（省略的字段不检查；
// exitCode nil 断言 null，否则断言数值）。
func assertAudit(t *testing.T, dir string, want map[string]any) {
	t.Helper()
	lines := auditLines(t, dir)
	if len(lines) != 1 {
		t.Fatalf("审计条数 = %d, want 1: %v", len(lines), lines)
	}
	for k, w := range want {
		got, ok := lines[0][k]
		if !ok {
			t.Errorf("审计缺键 %s: %v", k, lines[0])
			continue
		}
		switch wv := w.(type) {
		case nil:
			if got != nil {
				t.Errorf("audit.%s = %v, want null", k, got)
			}
		default:
			if fmt.Sprint(got) != fmt.Sprint(wv) {
				t.Errorf("audit.%s = %v, want %v", k, got, wv)
			}
		}
	}
}

// auditReset 清空审计目录（多段断言间隔离）。
func auditReset(t *testing.T, dir string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, "audit.log")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// ---------- 安全门串联（server.py:78-95 _safety_gate）----------

// 黄金路径：黑名单 → BLACKLISTED；low → 放行；高危无令牌 → confirmation_required
// → 带令牌重调放行 → 复用同令牌 → INVALID_TOKEN（一次性）。
func TestSafetyGate(t *testing.T) {
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	dir := withAuditDir(t)

	t.Run("黑名单→BLACKLISTED 拦截 + 审计(confirmed=false)", func(t *testing.T) {
		got := SafetyGate("shell_execute", "", "rm -rf /", "localhost", "", "执行命令: rm -rf /")
		want := result.Err(result.CodeBlacklisted, "命令被安全策略禁止: rm -rf /", "该命令不可执行，请使用替代方案")
		if got != want {
			t.Fatalf("= %s\nwant %s", got, want)
		}
		assertAudit(t, dir, map[string]any{
			"host": "localhost", "tool": "shell_execute", "command": "rm -rf /",
			"exit_code": nil, "confirmed": false, "session_id": nil, "error_code": "BLACKLISTED",
		})
		auditReset(t, dir)
	})

	t.Run("low 风险→放行（空串）", func(t *testing.T) {
		if got := SafetyGate("shell_execute", "", "echo ok", "localhost", "", "d"); got != "" {
			t.Fatalf("low 应放行, got %s", got)
		}
	})

	t.Run("kill 1 无令牌→confirmation_required→带令牌放行→复用同令牌 INVALID_TOKEN", func(t *testing.T) {
		desc := "执行命令: kill 1"
		blocked := SafetyGate("shell_execute", "", "kill 1", "localhost", "", desc)
		var env struct {
			Success bool `json:"success"`
			Data    struct {
				Status      string `json:"status"`
				Token       string `json:"token"`
				Risk        string `json:"risk"`
				Description string `json:"description"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(blocked), &env); err != nil {
			t.Fatalf("confirmation_required 信封非法: %v\n%s", err, blocked)
		}
		if env.Success || env.Data.Status != "confirmation_required" || env.Data.Token == "" ||
			env.Data.Risk != "high" || env.Data.Description != desc {
			t.Fatalf("信封形态不符: %s", blocked)
		}
		// 字节级钉点（紧凑 JSON 形态同 result 包 golden；token 值随机）
		if !strings.HasPrefix(blocked, `{"success":false,"data":{"status":"confirmation_required","token":"`) {
			t.Fatalf("字节形态不符: %s", blocked)
		}
		token := env.Data.Token

		if got := SafetyGate("shell_execute", "", "kill 1", "localhost", token, desc); got != "" {
			t.Fatalf("有效令牌应放行, got %s", got)
		}
		// 一次性：复用同令牌 → INVALID_TOKEN（pop 在校验之前，无差别消费）
		want := result.Err(result.CodeInvalidToken, "确认令牌无效、已过期或与当前操作不匹配", "请重新发起操作获取新令牌")
		if got := SafetyGate("shell_execute", "", "kill 1", "localhost", token, desc); got != want {
			t.Fatalf("复用令牌 = %s\nwant %s", got, want)
		}
	})

	t.Run("令牌三重绑定（tool/action/host 任一不符→INVALID_TOKEN）", func(t *testing.T) {
		store := NewTokenStore()
		// 门只在非 low 风险时校验令牌——绑定错配用例须选非 low action
		tok := store.Create("service_manager", "stop", "web1", "d")
		// tool/action 不符
		if got := SafetyGate("file_manager", "delete", "rm -f /tmp/x", "web1", tok, "d"); got == "" {
			t.Fatal("tool/action 不符应拦截")
		}
		tok = store.Create("service_manager", "stop", "web1", "d")
		// host 不符
		if got := SafetyGate("service_manager", "stop", "systemctl stop nginx", "web2", tok, "d"); got == "" {
			t.Fatal("host 不符应拦截")
		}
	})
}

// ---------- 确认令牌流程对拍（NOTES.md 第 7 节的 Go 侧证据）----------

// TestTokenFlowParity 对拍 Python 侧 kill 1 流程（terminal-assistant server
// 模块直调 _dispatch 桩的同名三步），信封形态应逐字节同形（token 随机值豁免）。
// 运行 `go test -run TestTokenFlowParity -v` 取证，输出经 token 掩模后与
// Python 驱动脚本输出 diff。
func TestTokenFlowParity(t *testing.T) {
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	withCheckHostFn(t, func(string) error { return nil })
	withDispatch(t, ExecResult{Stdout: "stubbed", Stderr: "", ExitCode: 0}, nil)

	handler := shellExecuteHandler()
	// 掩模正则 `\s*` 兼容 Python json.dumps（带空格）与 Go 紧凑 JSON 两种形态
	tokenRe := regexp.MustCompile(`"token":\s*"[0-9a-f]{32}"`)
	mask := func(s string) string { return tokenRe.ReplaceAllString(s, `"token":"<TOKEN>"`) }

	call := func(args map[string]any) string {
		t.Helper()
		text, isErr := callTool(t, handler, args)
		if isErr {
			t.Fatalf("不应 isError: %s", text)
		}
		return text
	}

	r1 := call(map[string]any{"host": "localhost", "command": "kill 1"})
	var env struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(r1), &env); err != nil || env.Data.Token == "" {
		t.Fatalf("R1 期望 confirmation_required: %s", r1)
	}
	masked := mask(r1)
	if !strings.Contains(masked, `"token":"<TOKEN>"`) {
		t.Fatalf("掩模应命中（紧凑 JSON）: %s", masked)
	}
	t.Logf("R1: %s", masked)

	r2 := call(map[string]any{"host": "localhost", "command": "kill 1", "confirm_token": env.Data.Token})
	t.Logf("R2: %s", mask(r2))

	r3 := call(map[string]any{"host": "localhost", "command": "kill 1", "confirm_token": env.Data.Token})
	t.Logf("R3: %s", mask(r3))

	// 形态断言（与 Python R2/R3 的同位字段）
	if !strings.Contains(r2, `"success":true`) {
		t.Fatalf("R2 应为放行 OK 信封: %s", r2)
	}
	if !strings.Contains(r3, `"code":"INVALID_TOKEN"`) {
		t.Fatalf("R3 应为 INVALID_TOKEN: %s", r3)
	}
}

// ---------- shlexSplit（CPython shlex.split 实测对照，2026-09-13 python3.14）----------

func TestShlexSplit(t *testing.T) {
	cases := []struct {
		in      string
		want    []string
		wantErr string
	}{
		{"ipv4.addr 192.168.1.5 24", []string{"ipv4.addr", "192.168.1.5", "24"}, ""},
		{"con ipv4.address 192.168.1.10/24 gw 192.168.1.1", []string{"con", "ipv4.address", "192.168.1.10/24", "gw", "192.168.1.1"}, ""},
		{`add br0 con-name "my conn" ifname eth0`, []string{"add", "br0", "con-name", "my conn", "ifname", "eth0"}, ""},
		{`add br0 con-name 'my conn'`, []string{"add", "br0", "con-name", "my conn"}, ""},
		{"mod ens160  ipv4.method manual", []string{"mod", "ens160", "ipv4.method", "manual"}, ""},
		{`unbalanced "quote here`, nil, "No closing quotation"},
		{`a \ b`, []string{"a", " b"}, ""},
		{`x"y z`, nil, "No closing quotation"},
		{"trail   ", []string{"trail"}, ""},
		{`echo "it's"`, []string{"echo", "it's"}, ""},
		{"", []string{}, ""},
		{"  ", []string{}, ""},
		{"one", []string{"one"}, ""},
		{`a "" b`, []string{"a", "", "b"}, ""},
		{"a=b c=d", []string{"a=b", "c=d"}, ""},
		{`echo "a\"b"`, []string{"echo", `a"b`}, ""},
		{`echo "a\\b"`, []string{"echo", `a\b`}, ""},
		{`echo "a\$b"`, []string{"echo", `a\$b`}, ""}, // 引号内反斜杠仅转义引号与自身
		{`echo 'a\nb'`, []string{"echo", `a\nb`}, ""}, // 单引号内反斜杠字面
		{`a\`, nil, "No escaped character"},           // 尾随转义符
		{`\a\ b`, []string{"a b"}, ""},                // 转义可跨状态起始
		{`a 'b''c'`, []string{"a", "bc"}, ""},         // 引号紧邻拼接
	}
	for _, c := range cases {
		got, err := shlexSplit(c.in)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("shlexSplit(%q) err = %v, want %q", c.in, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("shlexSplit(%q) 意外错误: %v", c.in, err)
			continue
		}
		if got == nil {
			got = []string{}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("shlexSplit(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ---------- shell_execute（server.py:156-163）----------

func TestShellExecute(t *testing.T) {
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	dir := withAuditDir(t)
	handler := shellExecuteHandler()

	t.Run("echo ok 全链路：OK 信封 + 审计 exit_code=0 confirmed=false", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{Stdout: "ok\n", Stderr: "", ExitCode: 0}, nil)
		text, isErr := callTool(t, handler, map[string]any{"host": "localhost", "command": "echo ok"})
		if isErr {
			t.Fatalf("不应 isError: %s", text)
		}
		want := `{"success":true,"data":{"stdout":"ok\n","stderr":"","exit_code":0}}`
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		if len(*calls) != 1 || (*calls)[0] != (dispatchCall{"localhost", "echo ok", 30, ""}) {
			t.Fatalf("dispatch 调用 = %v", *calls)
		}
		assertAudit(t, dir, map[string]any{
			"host": "localhost", "tool": "shell_execute", "command": "echo ok",
			"exit_code": 0, "confirmed": false, "session_id": nil,
		})
		auditReset(t, dir)
	})

	t.Run("rm -rf / 端到端→BLACKLISTED 且不触达 executor", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "command": "rm -rf /"})
		if !strings.Contains(text, "BLACKLISTED") || !strings.Contains(text, "命令被安全策略禁止: rm -rf /") {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 0 {
			t.Fatalf("黑名单不应触达 executor: %v", *calls)
		}
		auditReset(t, dir)
	})

	t.Run("kill 1 无令牌→confirmation_required 信封（不执行）→带令牌放行 confirmed=true→复用 INVALID_TOKEN", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{Stdout: "signalled", ExitCode: 0}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "command": "kill 1"})
		if !strings.Contains(text, `"status":"confirmation_required"`) || !strings.Contains(text, `"risk":"high"`) ||
			!strings.Contains(text, `"description":"执行命令: kill 1"`) {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 0 {
			t.Fatalf("确认前不应执行: %v", *calls)
		}
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatal(err)
		}
		auditReset(t, dir)

		text, _ = callTool(t, handler, map[string]any{"host": "localhost", "command": "kill 1", "confirm_token": env.Data.Token})
		if !strings.Contains(text, `"stdout":"signalled"`) {
			t.Fatalf("带令牌应放行: %s", text)
		}
		assertAudit(t, dir, map[string]any{"tool": "shell_execute", "command": "kill 1", "exit_code": 0, "confirmed": true})
		auditReset(t, dir)

		text, _ = callTool(t, handler, map[string]any{"host": "localhost", "command": "kill 1", "confirm_token": env.Data.Token})
		if !strings.Contains(text, `"code":"INVALID_TOKEN"`) {
			t.Fatalf("复用令牌应 INVALID_TOKEN: %s", text)
		}
		if len(*calls) != 1 {
			t.Fatalf("INVALID_TOKEN 不应执行: %v", *calls)
		}
	})

	t.Run("timeout 参数透传给 executor", func(t *testing.T) {
		withCheckHostFn(t, func(string) error { return nil })
		calls := withDispatch(t, ExecResult{}, nil)
		callTool(t, handler, map[string]any{"host": "h1", "command": "ls", "timeout": 7})
		if (*calls)[0].timeout != 7 {
			t.Fatalf("timeout = %d, want 7", (*calls)[0].timeout)
		}
	})
}

// ---------- ssh_execute（server.py:166-173）----------

func TestSSHExecute(t *testing.T) {
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := sshExecuteHandler()

	t.Run("session_id 透传 + 显式空 confirm_token 视同已确认（is not None 语义）", func(t *testing.T) {
		dir := withAuditDir(t)
		calls := withDispatch(t, ExecResult{Stdout: "up"}, nil)
		text, _ := callTool(t, handler, map[string]any{
			"host": "web1", "command": "uptime", "session_id": "abc123def456",
			"timeout": 5, "confirm_token": "",
		})
		if !strings.Contains(text, `"stdout":"up"`) {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 1 || (*calls)[0] != (dispatchCall{"web1", "uptime", 5, "abc123def456"}) {
			t.Fatalf("dispatch = %v", *calls)
		}
		assertAudit(t, dir, map[string]any{"confirmed": true, "session_id": "abc123def456"})
	})

	t.Run("高危命令走门（无 session 时 check_host 先行）", func(t *testing.T) {
		withCheckHostFn(t, func(string) error { return nil })
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "web1", "command": "rm -rf /tmp/x"})
		if !strings.Contains(text, `"status":"confirmation_required"`) {
			t.Fatalf("rm -rf 应为 high: %s", text)
		}
		if len(*calls) != 0 {
			t.Fatalf("确认前不应执行: %v", *calls)
		}
	})
}

// ---------- terminal_session（server.py:176-206，无安全门）----------

func TestTerminalSession(t *testing.T) {
	withAuditDir(t)
	withIsLocalFn(t, func(host string) bool { return host == "localhost" })
	withCheckHostFn(t, func(host string) error {
		if host == "dead" {
			return errors.New("host dead 不可达: SSH 端口 22 连接失败 (refused)")
		}
		return nil
	})
	s := fakeSessions(t)
	withSessionPool(t, s)
	handler := terminalSessionHandler()

	t.Run("create 缺 host→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"action": "create"})
		want := result.Err(result.CodeInvalidParams, "create 操作需要 host 参数", "请传入目标主机地址")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("create 本机→NOT_SUPPORTED", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"action": "create", "host": "localhost"})
		want := result.Err(result.CodeNotSupported, "本机不支持持久会话", "对本地目标请改用 shell_execute 直接执行命令")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("create 不可达→HOST_UNREACHABLE + 审计", func(t *testing.T) {
		dir := withAuditDir(t)
		text, _ := callTool(t, handler, map[string]any{"action": "create", "host": "dead"})
		if !strings.Contains(text, `"code":"HOST_UNREACHABLE"`) || !strings.Contains(text, "host dead 不可达") {
			t.Fatalf("= %s", text)
		}
		assertAudit(t, dir, map[string]any{
			"host": "dead", "tool": "terminal_session", "command": "create",
			"exit_code": nil, "confirmed": false, "error_code": "HOST_UNREACHABLE",
		})
	})

	t.Run("create 成功→_ok({session_id, host}) + 审计 exit_code=0；list 可见；close 闭环", func(t *testing.T) {
		dir := withAuditDir(t)
		text, _ := callTool(t, handler, map[string]any{"action": "create", "host": "web1"})
		var env struct {
			Data struct {
				SessionID string `json:"session_id"`
				Host      string `json:"host"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil || env.Data.SessionID == "" || env.Data.Host != "web1" {
			t.Fatalf("= %s (err %v)", text, err)
		}
		if len(env.Data.SessionID) != 12 {
			t.Fatalf("session_id 长度 = %d, want 12", len(env.Data.SessionID))
		}
		assertAudit(t, dir, map[string]any{
			"host": "web1", "tool": "terminal_session", "command": "create",
			"exit_code": 0, "confirmed": false, "session_id": env.Data.SessionID,
		})

		text, _ = callTool(t, handler, map[string]any{"action": "list"})
		var list struct {
			Data struct {
				Sessions []map[string]any `json:"sessions"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &list); err != nil {
			t.Fatal(err)
		}
		if len(list.Data.Sessions) != 1 || list.Data.Sessions[0]["session_id"] != env.Data.SessionID ||
			list.Data.Sessions[0]["cwd"] != "/" || list.Data.Sessions[0]["host"] != "web1" {
			t.Fatalf("list = %s", text)
		}

		text, _ = callTool(t, handler, map[string]any{"action": "close", "session_id": env.Data.SessionID})
		if text != `{"success":true,"data":{"closed":"`+env.Data.SessionID+`"}}` {
			t.Fatalf("close = %s", text)
		}
	})

	t.Run("close 缺 session_id→INVALID_PARAMS（suggestion 空串仍在）", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"action": "close"})
		want := `{"success":false,"error":{"code":"INVALID_PARAMS","message":"close 操作需要 session_id 参数","suggestion":""}}`
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("close 未知→SESSION_NOT_FOUND", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"action": "close", "session_id": "ghost0000001"})
		want := result.Err(result.CodeSessionNotFound, "会话 ghost0000001 不存在", "")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("非法 action→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"action": "purge"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: purge", "可选: create, close, list")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})
}

// ---------- service_manager（server.py:209-220）----------

func TestServiceManager(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := serviceManagerHandler()

	t.Run("非法 action→INVALID_PARAMS（sorted 白名单）", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "service": "sshd", "action": "bogus"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: bogus", "可选: disable, enable, restart, start, status, stop")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("status→命令 systemctl status sshd，low 直接执行", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{Stdout: "active"}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "service": "sshd", "action": "status"})
		if !strings.Contains(text, `"stdout":"active"`) {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 1 || (*calls)[0].command != "systemctl status sshd" {
			t.Fatalf("dispatch = %v", *calls)
		}
	})

	t.Run("restart→systemctl restart nginx（low：restart 不在分级集合且命令不命中高危）", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "web1", "service": "nginx", "action": "restart"})
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		if (*calls)[0].command != "systemctl restart nginx" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})

	t.Run("stop→HIGH→confirmation_required；服务名经 shlex.quote", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "web1", "service": "my svc", "action": "stop"})
		if !strings.Contains(text, `"status":"confirmation_required"`) ||
			!strings.Contains(text, `"description":"对 web1 上的 my svc 服务执行 stop"`) {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 0 {
			t.Fatalf("确认前不应执行: %v", *calls)
		}
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatal(err)
		}
		text, _ = callTool(t, handler, map[string]any{"host": "web1", "service": "my svc", "action": "stop", "confirm_token": env.Data.Token})
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("带令牌应放行: %s", text)
		}
		if (*calls)[0].command != "systemctl stop 'my svc'" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})
}

// ---------- file_manager（server.py:223-255）----------

func TestFileManager(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := fileManagerHandler()

	getToken := func(t *testing.T, args map[string]any) map[string]any {
		t.Helper()
		text, _ := callTool(t, handler, args)
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil || env.Data.Token == "" {
			t.Fatalf("期望 confirmation_required: %s", text)
		}
		out := map[string]any{}
		for k, v := range args {
			out[k] = v
		}
		out["confirm_token"] = env.Data.Token
		return out
	}

	t.Run("非法 action→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "touch", "path": "/tmp/x"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: touch", "可选: chmod, chown, delete, list, read, write")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("write 缺 content→INVALID_PARAMS（suggestion 空串）", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "write", "path": "/tmp/x"})
		want := `{"success":false,"error":{"code":"INVALID_PARAMS","message":"write 操作需要 content 参数","suggestion":""}}`
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("write→base64 stdin 编码；medium→确认；带令牌后命令正确", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "localhost", "action": "write", "path": "/tmp/f.txt", "content": "你好"})
		text, _ := callTool(t, handler, args)
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		// base64("你好") = 5L2g5aW9
		if (*calls)[0].command != "printf %s '5L2g5aW9' | base64 -d > /tmp/f.txt" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})

	t.Run("read/list→low 直接执行", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		callTool(t, handler, map[string]any{"host": "localhost", "action": "read", "path": "/etc/hosts"})
		callTool(t, handler, map[string]any{"host": "localhost", "action": "list", "path": "/tmp"})
		if (*calls)[0].command != "cat /etc/hosts" || (*calls)[1].command != "ls -la /tmp" {
			t.Fatalf("commands = %q, %q", (*calls)[0].command, (*calls)[1].command)
		}
	})

	t.Run("delete→HIGH 确认；rm -f 不入黑名单", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "localhost", "action": "delete", "path": "/tmp/f.txt"})
		text, _ := callTool(t, handler, args)
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		if (*calls)[0].command != "rm -f /tmp/f.txt" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})

	t.Run("chmod 非法 mode→INVALID_PARAMS；755→medium 确认", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "chmod", "path": "/tmp/x", "mode": "9"})
		want := result.Err(result.CodeInvalidParams, "chmod 需要 3-4 位八进制 mode", "如 755 或 4755")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "localhost", "action": "chmod", "path": "/tmp/x", "mode": "4755"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[0].command != "chmod 4755 /tmp/x" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})

	t.Run("chown 非法 owner→INVALID_PARAMS；root:root→命令正确", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "chown", "path": "/tmp/x", "owner": "1root"})
		want := result.Err(result.CodeInvalidParams, "chown 需要 owner[:group] 格式", "如 root 或 root:root")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "localhost", "action": "chown", "path": "/tmp/x", "owner": "root:root"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[0].command != "chown root:root /tmp/x" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})
}

// ---------- config_manager（server.py:258-295）----------

func TestConfigManager(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := configManagerHandler()

	getToken := func(t *testing.T, args map[string]any) map[string]any {
		t.Helper()
		text, _ := callTool(t, handler, args)
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil || env.Data.Token == "" {
			t.Fatalf("期望 confirmation_required: %s", text)
		}
		out := map[string]any{}
		for k, v := range args {
			out[k] = v
		}
		out["confirm_token"] = env.Data.Token
		return out
	}

	t.Run("非法 action→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/a", "action": "diff"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: diff", "可选: backup, read, restore, set")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("set 缺 key/value→INVALID_PARAMS；key 非法→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/a", "action": "set"})
		want := `{"success":false,"error":{"code":"INVALID_PARAMS","message":"set 操作需要 key 和 value 参数","suggestion":""}}`
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		text, _ = callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/a", "action": "set", "key": "9K", "value": "v"})
		want = result.Err(result.CodeInvalidParams, "key 必须为合法标识符", "如 Hostname、SSH_USER")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("set：先备份后 sed；sed 转义 \\/& 顺序", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "web1", "path": "/etc/app.conf", "action": "set", "key": "URL", "value": "a/b&c\\d"})
		text, _ := callTool(t, handler, args)
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		if len(*calls) != 2 {
			t.Fatalf("应先备份后 sed: %v", *calls)
		}
		if (*calls)[0].command != "cp /etc/app.conf /etc/app.conf.bak.$(date +%Y%m%d%H%M%S)" {
			t.Fatalf("backup = %q", (*calls)[0].command)
		}
		wantSed := `sed -i 's/^URL\s*=.*/URL=a\/b\&c\\d/' /etc/app.conf`
		if (*calls)[1].command != wantSed {
			t.Fatalf("sed = %q\nwant %q", (*calls)[1].command, wantSed)
		}
	})

	t.Run("set 空串 value 允许（value is None 才拒绝）", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "web1", "path": "/etc/a", "action": "set", "key": "K", "value": ""})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		wantSed := `sed -i 's/^K\s*=.*/K=/' /etc/a`
		if (*calls)[1].command != wantSed {
			t.Fatalf("sed = %q\nwant %q", (*calls)[1].command, wantSed)
		}
	})

	t.Run("set 备份 rc!=0→BACKUP_FAILED + 审计；不执行 sed", func(t *testing.T) {
		dir := withAuditDir(t)
		calls := withDispatch(t, ExecResult{Stderr: "cp: cannot stat", ExitCode: 1}, nil)
		args := getToken(t, map[string]any{"host": "web1", "path": "/etc/a", "action": "set", "key": "K", "value": "v"})
		text, _ := callTool(t, handler, args)
		want := result.Err(result.CodeBackupFailed, "备份失败: cp: cannot stat", "请检查路径存在性与权限")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		if len(*calls) != 1 {
			t.Fatalf("备份失败不应执行 sed: %v", *calls)
		}
		assertAudit(t, dir, map[string]any{
			"host": "web1", "tool": "config_manager", "error_code": "BACKUP_FAILED",
			"exit_code": 1, "confirmed": true,
		})
		if !strings.Contains(auditLines(t, dir)[0]["command"].(string), ".bak.$(date") {
			t.Fatalf("审计应记备份命令: %v", auditLines(t, dir)[0])
		}
	})

	t.Run("set 备份 dispatch 异常→SSH_ERROR 备份执行失败（不审计）", func(t *testing.T) {
		dir := withAuditDir(t)
		withDispatch(t, ExecResult{}, errors.New("boom"))
		args := getToken(t, map[string]any{"host": "web1", "path": "/etc/a", "action": "set", "key": "K", "value": "v"})
		text, _ := callTool(t, handler, args)
		want := result.Err(result.CodeSSHError, "备份执行失败: boom", "请检查目标主机连通性")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
		if lines := auditLines(t, dir); len(lines) != 0 {
			t.Fatalf("备份异常分支不应审计: %v", lines)
		}
	})

	t.Run("backup/restore/read 命令构造", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/app.conf", "action": "backup"})
		callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/app.conf", "action": "restore"})
		callTool(t, handler, map[string]any{"host": "localhost", "path": "/etc/app.conf", "action": "read"})
		if (*calls)[0].command != "cp /etc/app.conf /etc/app.conf.bak.$(date +%Y%m%d%H%M%S)" {
			t.Fatalf("backup = %q", (*calls)[0].command)
		}
		wantRestore := `cp "$(ls -t /etc/app.conf.bak.* 2>/dev/null | head -1)" /etc/app.conf`
		if (*calls)[1].command != wantRestore {
			t.Fatalf("restore = %q\nwant %q", (*calls)[1].command, wantRestore)
		}
		if (*calls)[2].command != "cat /etc/app.conf" {
			t.Fatalf("read = %q", (*calls)[2].command)
		}
	})
}

// ---------- package_manager（server.py:298-320）----------

func TestPackageManager(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := packageManagerHandler()

	t.Run("非法 action→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "search"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: search", "可选: info, install, list, remove, update")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("install 缺 package→INVALID_PARAMS（suggestion 空串）", func(t *testing.T) {
		for _, a := range []string{"install", "remove", "update"} {
			text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": a})
			want := fmt.Sprintf(`{"success":false,"error":{"code":"INVALID_PARAMS","message":"%s 操作需要 package 参数","suggestion":""}}`, a)
			if text != want {
				t.Fatalf("%s: = %s\nwant %s", a, text, want)
			}
		}
	})

	t.Run("list/info 无 package→strip 后无尾空格，low 直接执行", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		callTool(t, handler, map[string]any{"host": "localhost", "action": "list"})
		callTool(t, handler, map[string]any{"host": "localhost", "action": "info"})
		if (*calls)[0].command != "yum list installed" || (*calls)[1].command != "yum info" {
			t.Fatalf("= %q, %q", (*calls)[0].command, (*calls)[1].command)
		}
	})

	t.Run("install→medium 确认；带令牌后 yum install -y", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "web1", "action": "install", "package": "nginx"})
		if !strings.Contains(text, `"description":"在 web1 上install软件包 nginx"`) {
			t.Fatalf("= %s", text)
		}
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil {
			t.Fatal(err)
		}
		text, _ = callTool(t, handler, map[string]any{"host": "web1", "action": "install", "package": "nginx", "confirm_token": env.Data.Token})
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		if (*calls)[0].command != "yum install -y nginx" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})
}

// ---------- system_manager（server.py:323-360）----------

func TestSystemManager(t *testing.T) {
	withCheckHostFn(t, func(string) error { return nil })
	base := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	withStore(t, base)
	withAuditDir(t)
	handler := systemManagerHandler()

	getToken := func(t *testing.T, args map[string]any) map[string]any {
		t.Helper()
		text, _ := callTool(t, handler, args)
		var env struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(text), &env); err != nil || env.Data.Token == "" {
			t.Fatalf("期望 confirmation_required: %s", text)
		}
		out := map[string]any{}
		for k, v := range args {
			out[k] = v
		}
		out["confirm_token"] = env.Data.Token
		return out
	}

	t.Run("非法 action→INVALID_PARAMS", func(t *testing.T) {
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "reboot"})
		want := result.Err(result.CodeInvalidParams, "不支持的 action: reboot", "可选: dns, hostname, info, network, time")
		if text != want {
			t.Fatalf("= %s\nwant %s", text, want)
		}
	})

	t.Run("hostname/time：无 params 走查询；有 params 经 shlex.quote；medium 确认", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "web1", "action": "hostname"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[0].command != "hostnamectl" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
		args = getToken(t, map[string]any{"host": "web1", "action": "hostname", "params": "web 01"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[1].command != "hostnamectl set-hostname 'web 01'" {
			t.Fatalf("command = %q", (*calls)[1].command)
		}
		args = getToken(t, map[string]any{"host": "web1", "action": "time", "params": "12:00:00"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[2].command != "timedatectl set-time 12:00:00" {
			t.Fatalf("command = %q", (*calls)[2].command)
		}
	})

	t.Run("network：无 params→ip addr show；params 经 shlexSplit+quote；非法引号→INVALID_PARAMS", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "web1", "action": "network"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[0].command != "ip addr show" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
		args = getToken(t, map[string]any{"host": "web1", "action": "network", "params": `add br0 con-name "my conn" ifname eth0`})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		want := `nmcli connection modify add br0 con-name 'my conn' ifname eth0`
		if (*calls)[1].command != want {
			t.Fatalf("command = %q\nwant %q", (*calls)[1].command, want)
		}

		withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "web1", "action": "network", "params": `unbalanced "q`})
		wantErr := result.Err(result.CodeInvalidParams, `非法 network params: unbalanced "q`, "请检查引号配对")
		if text != wantErr {
			t.Fatalf("= %s\nwant %s", text, wantErr)
		}
	})

	t.Run("dns：无 params→resolv.conf；合法 IP 追加；非法→INVALID_PARAMS", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		args := getToken(t, map[string]any{"host": "web1", "action": "dns"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[0].command != "cat /etc/resolv.conf" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
		args = getToken(t, map[string]any{"host": "web1", "action": "dns", "params": "192.168.1.53"})
		if ok, _ := callTool(t, handler, args); !strings.Contains(ok, `"success":true`) {
			t.Fatalf("= %s", ok)
		}
		if (*calls)[1].command != "echo 'nameserver 192.168.1.53' >> /etc/resolv.conf" {
			t.Fatalf("command = %q", (*calls)[1].command)
		}

		text, _ := callTool(t, handler, map[string]any{"host": "web1", "action": "dns", "params": "999.bad"})
		wantErr := result.Err(result.CodeInvalidParams, "非法 DNS 地址: 999.bad", "需为合法 IPv4/IPv6 地址")
		if text != wantErr {
			t.Fatalf("= %s\nwant %s", text, wantErr)
		}
	})

	t.Run("info→low 直接执行复合命令", func(t *testing.T) {
		calls := withDispatch(t, ExecResult{}, nil)
		text, _ := callTool(t, handler, map[string]any{"host": "localhost", "action": "info"})
		if !strings.Contains(text, `"success":true`) {
			t.Fatalf("= %s", text)
		}
		if (*calls)[0].command != "uname -a && cat /etc/os-release && free -h && df -h" {
			t.Fatalf("command = %q", (*calls)[0].command)
		}
	})
}

// ---------- execAndLog 错误映射（server.py:109-153 _exec_and_log）----------

func TestExecAndLogErrors(t *testing.T) {
	withAuditDir(t)
	withCheckHostFn(t, func(string) error { return nil })

	cases := []struct {
		name    string
		err     error
		code    string
		msg     string
		sug     string
		wantSub string // msg 含 Python KeyError repr 形态标记
	}{
		{"sudo 哨兵（服务器层上送 Python SudoPasswordError 原文）", sshx.ErrSudoPassword, "SUDO_PASSWORD_REQUIRED",
			"命令需要 sudo 密码，请配置 NOPASSWD 或使用 pkexec 执行", "请在目标主机为目标用户配置 NOPASSWD sudo，或使用 pkexec/直接写入等无需密码的方式", ""},
		{"本地超时", &parityError{msg: "命令执行超时 (30s): sleep 30", target: errExecutionTimeout}, "EXECUTION_TIMEOUT",
			"命令执行超时 (30s): sleep 30", "请检查命令是否需要交互输入，或增加 timeout 参数", ""},
		{"会话过期（Python str(KeyError) 带 repr 引号）", fmt.Errorf("%w: 会话 abc 不存在或已过期", ErrSessionExpired), "SESSION_EXPIRED",
			"'SESSION_EXPIRED: 会话 abc 不存在或已过期'", "请重新创建会话", "'"},
		{"host 必填", &parityError{msg: "未提供 host；host 现为必填参数", target: errHostRequired}, "INVALID_PARAMS",
			"未提供 host；host 现为必填参数", "请显式传入 host 参数", ""},
		{"auth 字样", errors.New("ssh: unable to authenticate"), "AUTH_FAILED",
			"SSH 认证失败: ssh: unable to authenticate", "请检查 AIOPS_SSH_USER 和 AIOPS_SSH_KEY_PATH 配置", ""},
		{"其余→SSH_ERROR", errors.New("dial refused"), "SSH_ERROR",
			"执行失败: dial refused", "请检查目标主机网络连通性", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := withAuditDir(t)
			withDispatch(t, ExecResult{}, c.err)
			got := execAndLog("web1", "shell_execute", "", "cmd", 30, "", false)
			var env struct {
				Error struct {
					Code       string `json:"code"`
					Message    string `json:"message"`
					Suggestion string `json:"suggestion"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(got), &env); err != nil {
				t.Fatalf("信封非法: %v\n%s", err, got)
			}
			if env.Error.Code != c.code || env.Error.Suggestion != c.sug {
				t.Fatalf("= %s", got)
			}
			if !strings.Contains(env.Error.Message, c.msg) && (c.wantSub == "" || !strings.Contains(env.Error.Message, c.msg)) {
				t.Fatalf("message = %q, want %q", env.Error.Message, c.msg)
			}
			assertAudit(t, dir, map[string]any{"tool": "shell_execute", "error_code": c.code, "exit_code": nil})
		})
	}

	t.Run("HOST_UNREACHABLE 预检", func(t *testing.T) {
		dir := withAuditDir(t)
		withCheckHostFn(t, func(string) error { return errors.New("host dead 不可达: refused") })
		got := execAndLog("dead", "shell_execute", "", "cmd", 30, "", false)
		want := result.Err(result.CodeHostUnreachable, "host dead 不可达: refused", "请检查目标主机地址与 SSH 端口可达性")
		if got != want {
			t.Fatalf("= %s\nwant %s", got, want)
		}
		assertAudit(t, dir, map[string]any{"host": "dead", "error_code": "HOST_UNREACHABLE"})
	})

	t.Run("session_id 非空跳过 check_host", func(t *testing.T) {
		called := false
		withCheckHostFn(t, func(string) error { called = true; return nil })
		withDispatch(t, ExecResult{Stdout: "ok"}, nil)
		got := execAndLog("h", "ssh_execute", "", "cmd", 30, "sid1", false)
		if !strings.Contains(got, `"stdout":"ok"`) {
			t.Fatalf("= %s", got)
		}
		if called {
			t.Fatal("会话路径不应 check_host")
		}
	})
}

// ---------- 注册（8 工具，name/required 与 Python FastMCP 对齐）----------

func TestRegisterEightTools(t *testing.T) {
	srv := serverkit.Build("terminal-assistant", "0.1.0", Register)
	metas := serverkit.Tools("terminal-assistant")
	wantOrder := []string{
		"shell_execute", "ssh_execute", "terminal_session", "service_manager",
		"file_manager", "config_manager", "package_manager", "system_manager",
	}
	if len(metas) != len(wantOrder) {
		t.Fatalf("注册数 = %d, want %d: %v", len(metas), len(wantOrder), metas)
	}
	for i, w := range wantOrder {
		if metas[i].Name != w {
			t.Errorf("第 %d 个工具 = %s, want %s", i, metas[i].Name, w)
		}
	}

	// required 集合（对拍 harness 的 tools/list 归一面）
	raw := srv.HandleMessage(context.Background(), []byte(
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Required []string `json:"required"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatal(err)
	}
	wantRequired := map[string][]string{
		"shell_execute":    {"command", "host"},
		"ssh_execute":      {"command", "host"},
		"terminal_session": {"action"},
		"service_manager":  {"action", "host", "service"},
		"file_manager":     {"action", "host", "path"},
		"config_manager":   {"action", "host", "path"},
		"package_manager":  {"action", "host"},
		"system_manager":   {"action", "host"},
	}
	for _, tl := range resp.Result.Tools {
		want, ok := wantRequired[tl.Name]
		if !ok {
			t.Errorf("多注册的工具 %s", tl.Name)
			continue
		}
		got := append([]string(nil), tl.InputSchema.Required...)
		slices.Sort(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s required = %v, want %v", tl.Name, got, want)
		}
	}
	if len(resp.Result.Tools) != len(wantRequired) {
		t.Fatalf("tools/list 数 = %d, want %d", len(resp.Result.Tools), len(wantRequired))
	}
}
