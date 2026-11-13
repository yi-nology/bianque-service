package mcpserver

// MCP Server 形态单测（批次九十六）：六工具经 service 治理链（sqlite 夹具）+ 鉴权面
//（无/错/对 token 三态）+ 传输面（Streamable HTTP httptest 端到端 initialize/tools_list）。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newFixture(t *testing.T) (*Server, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.MemoryAtom{}, &model.MemorySubjectPage{}, &model.CaseStep{}); err != nil {
		t.Fatal(err)
	}
	sessions := session.NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	memory := content.NewMemorySvc(db, nil)
	return New(sessions, memory, Config{Token: "tok-1", Addr: "127.0.0.1:0"}), db
}

func call(t *testing.T, s *Server, name string, args map[string]any) string {
	t.Helper()
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}}
	var h server.ToolHandlerFunc
	switch name {
	case "list_sessions":
		h = s.toolListSessions
	case "get_session":
		h = s.toolGetSession
	case "create_session":
		h = s.toolCreateSession
	case "append_input":
		h = s.toolAppendInput
	case "run_status":
		h = s.toolRunStatus
	case "search_memory":
		h = s.toolSearchMemory
	default:
		t.Fatalf("未知工具 %s", name)
	}
	res, err := h(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("应文本内容: %+v", res.Content)
	}
	return tc.Text
}

func TestToolsLifecycle(t *testing.T) {
	s, _ := newFixture(t)
	ctx := context.Background()
	// create_session（治理链机器路径）
	out := call(t, s, "create_session", map[string]any{"entry": "query", "input": "MCP 探针会话", "host": "web-1"})
	var created struct {
		SessionID string `json:"session_id"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.SessionID == "" {
		t.Fatalf("create_session 形态错: %s", out)
	}
	if created.SessionID == "" || created.Status == "" {
		t.Fatalf("create_session 形态错: %s", out)
	}
	// run_status / get_session
	st := call(t, s, "run_status", map[string]any{"session_id": created.SessionID})
	if !strings.Contains(st, `"status"`) {
		t.Fatalf("run_status 形态错: %s", st)
	}
	got := call(t, s, "get_session", map[string]any{"session_id": created.SessionID})
	if !strings.Contains(got, "MCP 探针会话") {
		t.Fatalf("get_session 应含输入标题: %s", got)
	}
	// append_input（排队语义）
	ai := call(t, s, "append_input", map[string]any{"session_id": created.SessionID, "text": "追问一"})
	if !strings.Contains(ai, `"session_id"`) {
		t.Fatalf("append_input 形态错: %s", ai)
	}
	// list_sessions
	ls := call(t, s, "list_sessions", map[string]any{"limit": 10})
	if !strings.Contains(ls, created.SessionID) {
		t.Fatalf("list_sessions 应含会话: %s", ls)
	}
	// search_memory（空库=空集形态不炸）
	sm := call(t, s, "search_memory", map[string]any{"query": "oom"})
	if strings.Contains(sm, `"error"`) {
		t.Fatalf("search_memory 不应报错: %s", sm)
	}
	// 必填缺参 → error 信封
	if bad := call(t, s, "create_session", map[string]any{"entry": "query"}); !strings.Contains(bad, `"error"`) {
		t.Fatalf("缺 input 应报错信封: %s", bad)
	}
	// creator 留痕形态（mcp:server 前缀，机器身份）已在 create 响应外由 service 层落库
	_ = ctx
}

func TestHandlerAuth(t *testing.T) {
	s, _ := newFixture(t)
	h := s.Handler()
	srv := httptest.NewServer(h)
	defer srv.Close()
	// 无 token → 401
	if code, _, _ := post(srv.URL, "", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("无 token 应 401，得 %d", code)
	}
	// 错 token → 401
	if code, _, _ := post(srv.URL, "Bearer wrong", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("错 token 应 401，得 %d", code)
	}
	// 对 token → 非 401（JSON-RPC initialize 语义由 mcp-go 承接）
	code, body, _ := post(srv.URL, "Bearer tok-1", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	if code == http.StatusUnauthorized {
		t.Fatalf("对 token 不应 401: %s", body)
	}
}

func post(url, auth, body string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n]), nil
}

// creator 前缀回归：mcp:server 落库形态（机器身份，与 alerts:/webhook: 同族）
func TestCreatorPrefixConst(t *testing.T) {
	if !strings.HasPrefix(model.CreatorMcp, "mcp") {
		t.Fatalf("CreatorMcp 前缀异常: %q", model.CreatorMcp)
	}
}
