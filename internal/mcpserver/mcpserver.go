// Package mcpserver — MCP Server 形态（批次九十六，G6；对标 k8sgpt serve --mcp /
// MaxKB 双向）：把平台能力（建会话/追问/状态/报告/记忆检索）暴露为 MCP server，
// 供 IDE/IM/外部平台编排调用。
//
// 治理口径（装包≠开洞同纪律）：
//   - **缺省硬关**：conf mcp_server.enabled=false（缺省）时零监听零行为；
//   - **token 必填**：enabled 而 token 空=启动即失败（裸奔 MCP=任意内网进程可建会话
//     烧 token）；每请求常量时间比对 Bearer；
//   - **工具白名单**：六工具全走 service 治理链（审批/配额/输入标准化与告警同语义，
//     机器身份 creator=mcp:server）——凭证/技能写面/包管理永不上架；
//   - **机器路径**：Viewer 零值=机器身份（与 automation/alerts 同语义，不参与配额）。
//
// 传输：Streamable HTTP（mcp-go v1.1.1），独立端口非主服务面；MCP Server 形态挂自己
// 的 net/http，不经 hertz（主服务面面 cookie/控制台语义无关）。
package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// Version MCP serverInfo.version（随包 API 面；工具集变更时递增）。
const Version = "0.1.0"

// Config conf mcp_server 的服务侧形态。
type Config struct {
	Token string
	Addr  string
}

// Enabled 三态判据：enabled+token 由装配侧保证（token 空=拒绝启动）。
func (c Config) AddrOrDefault() string {
	if c.Addr != "" {
		return c.Addr
	}
	return "127.0.0.1:8976"
}

// Server MCP 形态（sessions/memory 经 service 治理链；token 逐请求校验）。
type Server struct {
	sessions *session.SessionSvc
	memory   *content.MemorySvc
	token    string
	addr     string
	mcp      *server.MCPServer
}

// New 构造（token 空=panic 级错误由装配侧拒绝；此处防御性降级为恒 401）。
func New(sessions *session.SessionSvc, memory *content.MemorySvc, cfg Config) *Server {
	s := &Server{sessions: sessions, memory: memory, token: cfg.Token, addr: cfg.AddrOrDefault()}
	s.mcp = server.NewMCPServer("bianque", Version)
	s.registerTools()
	return s
}

// Handler 带鉴权的 Streamable HTTP 处理器（run.go 装配进独立 net/http）。
func (s *Server) Handler() http.Handler {
	raw := server.NewStreamableHTTPServer(s.mcp)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bianque-mcp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		raw.ServeHTTP(w, r)
	})
}

// Start 阻塞监听（run.go 后台协程；端口占用=启动失败上抛）。超时/头部上限对齐主
// 服务面（批次一百六十四）：慢速连接资源耗尽守卫；不设 WriteTimeout——Streamable
// HTTP 是长响应流，按响应起点计的写超时会掐断正常流。
func (s *Server) Start() error {
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	return srv.ListenAndServe()
}

// authorized 常量时间比对 Bearer token（时序侧信道防护，同 alert webhook 面）。
func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	auth := r.Header.Get("Authorization")
	bearer, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || bearer == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(bearer), []byte(s.token)) == 1
}

// machineViewer MCP 会话的机器身份（与 automation/alerts 同语义：零 Viewer=机器路径，
// 不参与配额、不受审批分离钳制；creator 前缀 mcp: 留痕）。
func machineViewer() identity.Viewer { return identity.Viewer{} }

// registerTools 六工具白名单（缺一不补——工具面稳定，治理黄金表可枚举）。
func (s *Server) registerTools() {
	s.mcp.AddTool(mcp.NewTool("list_sessions",
		mcp.WithDescription("List recent bianque sessions (id/status/title/host, newest first)."),
		mcp.WithNumber("limit", mcp.Description("max entries (default 20)")),
	), s.toolListSessions)

	s.mcp.AddTool(mcp.NewTool("get_session",
		mcp.WithDescription("Fetch one bianque session: status + final report (truncated at 4000 chars)."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("session id")),
	), s.toolGetSession)

	s.mcp.AddTool(mcp.NewTool("create_session",
		mcp.WithDescription("Create a bianque diagnostic session (governed chain: approvals/quotas apply as with alerts). entry: incident|patrol|query."),
		mcp.WithString("entry", mcp.Required(), mcp.Description("incident|patrol|query|healthcheck")),
		mcp.WithString("input", mcp.Required(), mcp.Description("user input text")),
		mcp.WithString("host", mcp.Description("target host (optional)")),
		mcp.WithString("cluster", mcp.Description("k8s cluster credential name (optional, mutually exclusive with host)")),
		mcp.WithString("expert_slug", mcp.Description("explicit expert/chain slug (optional)")),
	), s.toolCreateSession)

	s.mcp.AddTool(mcp.NewTool("append_input",
		mcp.WithDescription("Append a follow-up input to a bianque session (queued if running)."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("session id")),
		mcp.WithString("text", mcp.Required(), mcp.Description("follow-up text")),
	), s.toolAppendInput)

	s.mcp.AddTool(mcp.NewTool("run_status",
		mcp.WithDescription("Get bianque session run status (status + current step)."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("session id")),
	), s.toolRunStatus)

	s.mcp.AddTool(mcp.NewTool("search_memory",
		mcp.WithDescription("Search bianque layered memory (patient-profile fact cards): confirmed root causes, executed changes, preferences."),
		mcp.WithString("query", mcp.Required(), mcp.Description("keyword query (space separated tokens, substring match)")),
		mcp.WithString("subject", mcp.Description("anchor: host name or cluster name (optional)")),
	), s.toolSearchMemory)
}

// ── 工具实现（结果 JSON 文本透传；错误走 error 信封与 datasources 同形态）──

func (s *Server) toolListSessions(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	limit := req.GetInt("limit", 20)
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.sessions.ListSummaries(ctx, limit, machineViewer())
	if err != nil {
		return serverkit.StructuredRawResult(result.BareError(err.Error())), nil
	}
	type row struct {
		SessionID string `json:"session_id"`
		Status    string `json:"status"`
		Title     string `json:"title"`
		Host      string `json:"host,omitempty"`
		UpdatedAt string `json:"updated_at"`
	}
	out := make([]row, 0, len(rows))
	for _, r := range rows {
		out = append(out, row{r.SessionID, r.Status, r.Title, r.Host, r.UpdatedAt.Format(time.RFC3339)})
	}
	return serverkit.StructuredRawResult(mustJSON(out)), nil
}

func (s *Server) toolGetSession(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	sid, err := req.RequireString("session_id")
	if err != nil {
		return textErr(err), nil
	}
	sess, _, err := s.sessions.Get(ctx, sid)
	if err != nil {
		return textErr(err), nil
	}
	report := sess.FinalReport
	truncated := false
	if len(report) > 4000 {
		report, truncated = report[:4000], true
	}
	out := map[string]any{
		"session_id": sess.SessionID, "status": sess.Status, "entry": sess.Entry,
		"title": sess.Title, "host": sess.Host, "creator": sess.Creator,
		"final_report": report, "report_truncated": truncated,
	}
	return serverkit.StructuredRawResult(mustJSON(out)), nil
}

func (s *Server) toolCreateSession(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	entry, err := req.RequireString("entry")
	if err != nil {
		return textErr(err), nil
	}
	input, err := req.RequireString("input")
	if err != nil {
		return textErr(err), nil
	}
	sess, err := s.sessions.Create(ctx, entry, input,
		strings.TrimSpace(req.GetString("host", "")),
		strings.TrimSpace(req.GetString("cluster", "")),
		strings.TrimSpace(req.GetString("expert_slug", "")),
		"", "", model.CreatorMcp+"server", machineViewer())
	if err != nil {
		return textErr(err), nil
	}
	return serverkit.StructuredRawResult(mustJSON(map[string]string{
		"session_id": sess.SessionID, "case_id": sess.CaseID, "status": sess.Status,
	})), nil
}

func (s *Server) toolAppendInput(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	sid, err := req.RequireString("session_id")
	if err != nil {
		return textErr(err), nil
	}
	text, err := req.RequireString("text")
	if err != nil {
		return textErr(err), nil
	}
	sess, _, err := s.sessions.InjectInput(ctx, sid, text, false, machineViewer())
	if err != nil {
		return textErr(err), nil
	}
	return serverkit.StructuredRawResult(mustJSON(map[string]string{
		"session_id": sess.SessionID, "status": sess.Status,
	})), nil
}

func (s *Server) toolRunStatus(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	sid, err := req.RequireString("session_id")
	if err != nil {
		return textErr(err), nil
	}
	sess, _, err := s.sessions.Get(ctx, sid)
	if err != nil {
		return textErr(err), nil
	}
	return serverkit.StructuredRawResult(mustJSON(map[string]any{
		"session_id": sess.SessionID, "status": sess.Status,
		"current_step": sess.CurrentStep, "title": sess.Title,
	})), nil
}

func (s *Server) toolSearchMemory(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	query, err := req.RequireString("query")
	if err != nil {
		return textErr(err), nil
	}
	if s.memory == nil {
		return serverkit.StructuredRawResult(`{"error":"记忆面未装配"}`), nil
	}
	// 复用 memory_search 工具闭包（同一检索/排序/预算语义，单一事实源）。
	args := fmt.Sprintf(`{"query":%q,"subject":%q}`, query, strings.TrimSpace(req.GetString("subject", "")))
	invokable, iok := s.memory.SearchTool().(tool.InvokableTool)
	if !iok {
		return serverkit.StructuredRawResult(`{"error":"memory_search 不可调用"}`), nil
	}
	out, err := invokable.InvokableRun(ctx, args)
	if err != nil {
		return textErr(err), nil
	}
	return serverkit.StructuredRawResult(out), nil
}

// ── 小助手 ──

func textErr(err error) *mcp.CallToolResult {
	return serverkit.StructuredRawResult(result.BareError(err.Error()))
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"error":"marshal"}`
	}
	return string(b)
}
