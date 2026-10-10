// Package serverkit 是 5 个 MCP server（ask-ops/terminal-assistant/security-assistant/
// script-assistant/knowledge-base）共用的 mcp-go stdio 装配层：
// 统一的工具注册入口（Registrar）、子命令启动骨架（Run）与注册表快照（Tools，
// 供 manifest/selfcheck 消费）。
//
// stdout 纯净铁律：stdout 只承载 JSON-RPC 响应，任何日志一律写 stderr，
// 格式对齐 Python 端 "%(asctime)s %(levelname)s %(name)s: %(message)s"。
//
// 约束：每进程单 server——包级注册表快照（Tools）按 serverName 全局存放，
// 同进程混跑多个 server 会使快照归属混淆；manifest/selfcheck 经 Build 注册时
// 同样一次只注册一个 server。
package serverkit

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// ToolMeta 单个工具的注册快照，供 manifest/selfcheck 子命令枚举（Task 5 消费）。
// ReadOnly 取自注册时的 readOnlyHint 注解（serverkit.ReadOnly()）——治理清单
// （manifest）据此显式标注只读/变更面，pack-lint 最小权限规则与人工审计同源消费。
type ToolMeta struct {
	Name     string
	Desc     string
	ReadOnly bool `yaml:"readonly,omitempty"`
}

// Registrar 收集某个 server 的全部工具：包装 mcp-go 的 AddTool，
// 同时把注册项记入包内注册表，使 Run/注册后可经 Tools() 查询。
type Registrar struct {
	srv    *server.MCPServer
	server string
}

// Add 注册一个工具及其 handler：先按 outputSchema 注册表自动挂接声明（registry.go，
// 声明单源；手设不一致=panic），再入 mcp-go server 并记入包内注册表快照
// （快照含 readOnlyHint 注解——manifest 治理面标注只读/变更的单源）。
func (r *Registrar) Add(t mcp.Tool, h server.ToolHandlerFunc) {
	attachOutputSchema(r.server, &t)
	r.srv.AddTool(t, h)
	ro := t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
	recordTools(r.server, ToolMeta{Name: t.Name, Desc: t.Description, ReadOnly: ro})
}

// ReadOnly 声明「只读幂等、非破坏」注解（批次五十六，作为 mcp.NewTool 的
// ToolOption 使用）。消费面：宿主审计门据此豁免动词启发式误报（readOnly 显式
// 覆盖 Mutating 判定）、url server annotations 并发档据此读读并行、控制台据此
// 标 low 风险徽标。只用于不修改目标环境状态的采集/查询类工具——执行/写类工具
// 保持 mcp-go 缺省（readOnly=false/destructive=true），宁缺勿错。
func ReadOnly() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(true)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
	}
}

// toolReg serverName → 注册快照（按 Add 调用顺序）。
var (
	regMu   sync.Mutex
	toolReg = map[string][]ToolMeta{}
)

func recordTools(serverName string, metas ...ToolMeta) {
	regMu.Lock()
	defer regMu.Unlock()
	toolReg[serverName] = append(toolReg[serverName], metas...)
}

// Tools 返回某 server 已注册工具的快照副本；未注册返回 nil。
func Tools(serverName string) []ToolMeta {
	regMu.Lock()
	defer regMu.Unlock()
	src := toolReg[serverName]
	if len(src) == 0 {
		return nil
	}
	out := make([]ToolMeta, len(src))
	copy(out, src)
	return out
}

// listener 抽象 stdio 传输，测试可替换为 fake。
type listener interface {
	Listen(ctx context.Context, stdin io.Reader, stdout io.Writer) error
}

var newListener = func(s *server.MCPServer) listener { return server.NewStdioServer(s) }

// Build 构造 MCPServer 并让 register 注册全部工具（Registrar.Add 逐个记入注册表
// 快照），不启动 stdio 即返回——main 包的 manifest/selfcheck 在不阻塞于真实 stdio
// 的前提下完成注册，随后经 Tools() 查询快照、或对返回的 MCPServer 做 HandleMessage
// 内存断言；Run 内部也复用本入口。
func Build(serverName, apiVersion string, register func(*Registrar)) *server.MCPServer {
	return BuildNamed(serverName, serverName, apiVersion, register)
}

// BuildNamed 同 Build，但 serverInfo.name 可与注册快照键（部署配置名）解耦：
// security-assistant 的 Python 端为 FastMCP("security-mcp")（serverInfo 名），
// 而配置/清单键为 security-assistant。
func BuildNamed(infoName, serverName, apiVersion string, register func(*Registrar)) *server.MCPServer {
	srv := server.NewMCPServer(infoName, apiVersion)
	register(&Registrar{srv: srv, server: serverName})
	return srv
}

// Run 装配并启动一个 stdio MCP server：初始化 stderr 日志 → 注册全部工具 →
// 监听 SIGINT/SIGTERM 的 ctx 下 Listen(os.Stdin, os.Stdout)。
// stdin 关闭（EOF）或收到信号时返回；返回值决定子命令的退出码。
func Run(serverName, apiVersion string, register func(*Registrar)) error {
	return RunNamed(serverName, serverName, apiVersion, register)
}

// RunNamed 同 Run，但 serverInfo.name = infoName（与快照键解耦，见 BuildNamed）。
// 生命周期日志行用 infoName；错误包装保持 serverName
// （对齐 main.go 子命令/manifest 的配置键视角，如 security-assistant）。
func RunNamed(infoName, serverName, apiVersion string, register func(*Registrar)) error {
	initLogging()
	logf(levelInfo, "%s starting (api-version %s, stdio)", infoName, apiVersion)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := BuildNamed(infoName, serverName, apiVersion, register)

	if err := newListener(srv).Listen(ctx, os.Stdin, os.Stdout); err != nil {
		if ctx.Err() != nil {
			// SIGINT/SIGTERM 触发的优雅退出：视作正常结束（子命令 exit 0）。
			logf(levelInfo, "%s stopped by signal", infoName)
			return nil
		}
		return fmt.Errorf("server %s: %w", serverName, err)
	}
	logf(levelInfo, "%s stopped", infoName)
	return nil
}

// ---- stderr 日志----

type logLevel int

const (
	levelDebug logLevel = iota
	levelInfo
	levelWarning
	levelError
)

func (l logLevel) String() string {
	switch l {
	case levelDebug:
		return "DEBUG"
	case levelInfo:
		return "INFO"
	case levelWarning:
		return "WARNING"
	default:
		return "ERROR"
	}
}

// parseLogLevel 解析 LOG_LEVEL（大小写不敏感）；空/非法值回落 INFO。
func parseLogLevel(s string) logLevel {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "DEBUG":
		return levelDebug
	case "INFO", "":
		return levelInfo
	case "WARN", "WARNING":
		return levelWarning
	case "ERROR":
		return levelError
	default:
		return levelInfo
	}
}

// stdLogger 带级别过滤的 stderr 日志，时间布局 2006-01-02 15:04:05.000
// 。
type stdLogger struct {
	mu  sync.Mutex
	w   io.Writer
	lvl logLevel
}

// stdlog 包级 logger 槽位；atomic 保证 initLogging 的整体替换对并发 logf 可见
// （仅写 stderr，绝不触碰 stdout）。
var stdlog atomic.Pointer[stdLogger]

func init() { stdlog.Store(&stdLogger{w: os.Stderr, lvl: levelInfo}) }

func initLogging() {
	stdlog.Store(&stdLogger{w: os.Stderr, lvl: parseLogLevel(os.Getenv("LOG_LEVEL"))})
}

func logf(lvl logLevel, format string, args ...any) {
	stdlog.Load().logf(lvl, format, args...)
}

func (l *stdLogger) logf(lvl logLevel, format string, args ...any) {
	if lvl < l.lvl {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.w, "%s %s bianque-tools: %s\n",
		time.Now().Format("2006-01-02 15:04:05.000"), lvl, fmt.Sprintf(format, args...))
}
