package serverkit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerFakes 在 r 上注册两个假工具（名字保证排序：alpha_tool < zulu_tool）。
func registerFakes(r *Registrar) {
	r.Add(mcp.NewTool("alpha_tool",
		mcp.WithDescription("Alpha tool description"),
		mcp.WithString("host", mcp.Required(), mcp.Description("target host")),
		mcp.WithNumber("port", mcp.Description("ssh port")),
	), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("ok"), nil
	})
	r.Add(mcp.NewTool("zulu_tool",
		mcp.WithDescription("Zulu tool description"),
		mcp.WithBoolean("force", mcp.Description("force run")),
	), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("ok"), nil
	})
}

func resetRegistry() {
	regMu.Lock()
	defer regMu.Unlock()
	toolReg = map[string][]ToolMeta{}
}

// toJSON 把 HandleMessage 返回的 JSONRPCMessage 归一成 map 便于断言。
func toJSON(t *testing.T, msg mcp.JSONRPCMessage) map[string]any {
	t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal response %s: %v", b, err)
	}
	return m
}

func mustHandle(t *testing.T, srv *server.MCPServer, req string) map[string]any {
	t.Helper()
	return toJSON(t, srv.HandleMessage(context.Background(), json.RawMessage(req)))
}

// fakeListener 顶替真实 stdio，验证 Run 的装配链路。
type fakeListener struct {
	called bool
	stdin  io.Reader
	stdout io.Writer
}

func (f *fakeListener) Listen(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	f.called, f.stdin, f.stdout = true, stdin, stdout
	return nil
}

func TestRunAssemblesAndRegisters(t *testing.T) {
	resetRegistry()
	fake := &fakeListener{}
	old := newListener
	newListener = func(*server.MCPServer) listener { return fake }
	t.Cleanup(func() { newListener = old })

	err := Run("run-srv", "0.1.0", registerFakes)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !fake.called {
		t.Fatal("Run did not start the stdio listener")
	}
	if fake.stdin == nil || fake.stdout == nil {
		t.Fatal("listener must be wired to stdin/stdout")
	}
	got := Tools("run-srv")
	if len(got) != 2 {
		t.Fatalf("Tools(run-srv) = %d tools, want 2", len(got))
	}
	want := []ToolMeta{{Name: "alpha_tool", Desc: "Alpha tool description"}, {Name: "zulu_tool", Desc: "Zulu tool description"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tools(run-srv) = %+v, want %+v", got, want)
	}
	if other := Tools("unknown-srv"); other != nil {
		t.Fatalf("Tools(unknown-srv) = %+v, want nil", other)
	}
}

// listenerFunc 便于测试内联构造 listener。
type listenerFunc func(context.Context, io.Reader, io.Writer) error

func (f listenerFunc) Listen(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	return f(ctx, stdin, stdout)
}

// TestRunGracefulOnSignal 验证 SIGINT 触发优雅退出：Run 返回 nil（exit 0）而非错误。
func TestRunGracefulOnSignal(t *testing.T) {
	resetRegistry()
	started := make(chan struct{})
	old := newListener
	newListener = func(*server.MCPServer) listener {
		return listenerFunc(func(ctx context.Context, _ io.Reader, _ io.Writer) error {
			close(started)
			<-ctx.Done()
			return ctx.Err() // 模拟 mcp-go Listen 被 ctx 取消时的返回
		})
	}
	t.Cleanup(func() { newListener = old })

	errCh := make(chan error, 1)
	go func() { errCh <- Run("sig-srv", "0.1.0", func(*Registrar) {}) }()
	<-started
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatalf("kill SIGINT: %v", err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run after SIGINT = %v, want nil (graceful)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after SIGINT")
	}
}

func TestInitializeResponse(t *testing.T) {
	resetRegistry()
	srv := Build("ask-ops", "0.1.0", registerFakes)
	resp := mustHandle(t, srv, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize response missing result: %v", resp)
	}
	info, ok := result["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("missing serverInfo: %v", result)
	}
	if info["name"] != "ask-ops" {
		t.Errorf("serverInfo.name = %v, want ask-ops", info["name"])
	}
	if info["version"] != "0.1.0" {
		t.Errorf("serverInfo.version = %v, want 0.1.0", info["version"])
	}
	if resp["jsonrpc"] != "2.0" || resp["id"] != float64(1) {
		t.Errorf("bad envelope: jsonrpc=%v id=%v", resp["jsonrpc"], resp["id"])
	}
}

func TestToolsListResponse(t *testing.T) {
	resetRegistry()
	srv := Build("script-assistant", "0.1.0", registerFakes)
	resp := mustHandle(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)

	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/list response missing result: %v", resp)
	}
	tools, ok := result["tools"].([]any)
	if !ok {
		t.Fatalf("missing tools: %v", result)
	}
	if len(tools) != 2 {
		t.Fatalf("tools/list returned %d tools, want 2", len(tools))
	}
	// mcp-go 按名称排序，tools[0] 必为 alpha_tool。
	first, ok := tools[0].(map[string]any)
	if !ok {
		t.Fatalf("tools[0] not an object: %v", tools[0])
	}
	if first["name"] != "alpha_tool" {
		t.Errorf("tools[0].name = %v, want alpha_tool", first["name"])
	}
	if first["description"] != "Alpha tool description" {
		t.Errorf("tools[0].description = %v, want original description", first["description"])
	}
	schema, ok := first["inputSchema"].(map[string]any)
	if !ok {
		t.Fatalf("missing inputSchema: %v", first)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("missing inputSchema.properties: %v", schema)
	}
	host, ok := props["host"].(map[string]any)
	if !ok {
		t.Fatalf("missing properties.host: %v", props)
	}
	if host["type"] != "string" {
		t.Errorf("properties.host.type = %v, want string", host["type"])
	}
	if host["description"] != "target host" {
		t.Errorf("properties.host.description = %v, want 'target host'", host["description"])
	}
	if req := schema["required"]; !reflect.DeepEqual(req, []any{"host"}) {
		t.Errorf("inputSchema.required = %v, want [host]", req)
	}
	// 第二个工具的 boolean 属性。
	second := tools[1].(map[string]any)
	zschema := second["inputSchema"].(map[string]any)
	zprops := zschema["properties"].(map[string]any)
	force := zprops["force"].(map[string]any)
	if force["type"] != "boolean" {
		t.Errorf("zulu_tool force type = %v, want boolean", force["type"])
	}
}

func TestToolsSnapshotIsCopy(t *testing.T) {
	resetRegistry()
	srv := Build("snap", "0.1.0", registerFakes)
	_ = srv
	got := Tools("snap")
	got[0] = ToolMeta{Name: "tampered"}
	if again := Tools("snap"); again[0].Name != "alpha_tool" {
		t.Fatalf("Tools returned live slice, registry mutated: %+v", again)
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := map[string]logLevel{
		"DEBUG": levelDebug, "debug": levelDebug,
		"INFO": levelInfo, "": levelInfo,
		"WARNING": levelWarning, "warn": levelWarning,
		"ERROR": levelError, "error": levelError,
		"bogus": levelInfo, // 非法值回落 INFO
	}
	for in, want := range cases {
		if got := parseLogLevel(in); got != want {
			t.Errorf("parseLogLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLoggerFormatAndFilter(t *testing.T) {
	var buf bytes.Buffer
	l := &stdLogger{w: &buf, lvl: parseLogLevel("WARNING")}
	l.logf(levelInfo, "should be filtered")
	if buf.Len() != 0 {
		t.Fatalf("INFO leaked at WARNING level: %q", buf.String())
	}
	l.logf(levelError, "boom %d", 42)
	line := buf.String()
	pat := `^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} ERROR bianque-tools: boom 42\n$`
	if !regexp.MustCompile(pat).MatchString(line) {
		t.Fatalf("log line %q does not match %q", line, pat)
	}
}

// TestStdioEndToEnd 用真实 StdioServer 走一遍 initialize+tools/list，
// 验证 stdout 只有 JSON-RPC 响应（对应手工冒烟的内存等价路径）。
func TestStdioEndToEnd(t *testing.T) {
	resetRegistry()
	srv := Build("knowledge-base", "0.1.0", registerFakes)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var out bytes.Buffer
	stdio := server.NewStdioServer(srv)
	if err := stdio.Listen(context.Background(), in, &out); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("stdout has %d response lines, want 2: %q", len(lines), out.String())
	}
	// stdio 服务端并发处理请求：initialize 与 tools/list 的响应可能乱序——
	// 按 id 匹配而非按行位置断言（此前按位置断言在乱序时 panic，flaky 实锤）。
	byID := map[int]map[string]any{}
	for _, ln := range lines {
		var resp struct {
			ID     int            `json:"id"`
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal([]byte(ln), &resp); err != nil {
			t.Fatalf("响应行非 JSON-RPC: %v (%q)", err, ln)
		}
		if _, dup := byID[resp.ID]; resp.ID != 0 && dup {
			t.Fatalf("响应 id=%d 重复", resp.ID)
		}
		byID[resp.ID] = resp.Result
	}
	if len(byID) != 2 {
		t.Fatalf("应恰有 id=1/2 两条响应, got %v", byID)
	}
	info, ok := byID[1]["serverInfo"].(map[string]any)
	if !ok {
		t.Fatalf("initialize 响应缺 serverInfo: %v", byID[1])
	}
	if info["name"] != "knowledge-base" || info["version"] != "0.1.0" {
		t.Errorf("serverInfo = %v, want knowledge-base/0.1.0", info)
	}
	tools, ok := byID[2]["tools"].([]any)
	if !ok {
		t.Fatalf("tools/list 响应缺 tools: %v", byID[2])
	}
	if len(tools) != 2 {
		t.Errorf("tools/list via stdio = %d tools, want 2", len(tools))
	}
}
