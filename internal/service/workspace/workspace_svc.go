// 控制台工作区面（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）。
//
// 工作区 = **会话诊断目标主机的文件系统视图**（远端只读）。与「会话产物 artifact」
// 是两个域：产物在平台侧，工作区在**目标主机侧**。
//
// ⭐ 执行面复用 terminal-assistant 的 `file_manager` 工具（经 mcpclient 走 MCP
// 协议边界，**不直接 import tools/sshx**——那是 service→tools 的反向链，门禁看不见
// 的隐性债）。复用而非重写的理由：terminalx 已有会话池/危险命令闸/审计/ShellQuote，
// 自己重写一套等于把这些安全面绕过去。
//
// ⭐ 只读面：只调 action=list / action=read（两者在 terminalx 的风险分级里是
// **RiskLow**，不走确认闸）。**写面不走本域**——远端写仍走 terminalx 的受审闸门
// （RiskMedium/RiskHigh），与 LLM 侧同一道闸。
package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	ekiterrors "github.com/oekit/pkg/errors"

	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	"github.com/oekit/logx"
	"github.com/yi-nology/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/service/hostdiag"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// 常量。
const (
	// MCPServerTerminal 执行面 MCP server 名（tools/servers/terminalx 的注册名）。
	MCPServerTerminal = "terminal-assistant"
	// ToolFileManager 文件管理工具名。
	ToolFileManager = "file_manager"
	// DefaultMaxBytes 单次读取缺省上限。
	DefaultMaxBytes = 256 * 1024
	// MaxBytesCeiling 读取上限的硬顶（请求超过则被钳到这里）。
	MaxBytesCeiling = 2 * 1024 * 1024
)

// ErrUnavailable 工具面不可用（未启用/缺工具/服务不可达）。
var ErrUnavailable = errors.New("workspace: 目标主机文件面不可用")

// Entry 目录/文件条目（服务侧视图模型；handler 转 IDL 视图）。
type Entry struct {
	Name       string
	Path       string
	Type       string // dir|file|link|other
	Size       int64
	Mode       string
	Owner      string
	Group      string
	ModifiedAt string
	Hidden     bool
}

// ListResult 列目录结果。
type ListResult struct {
	Path    string
	Host    string
	Entries []Entry
	Note    string
}

// ReadResult 读文件结果。
type ReadResult struct {
	Path      string
	Content   string
	Truncated bool
	Size      int64
	Mime      string
	Binary    bool
}

// Svc 工作区服务。
type Svc struct {
	sessions *session.SessionSvc
	// poolFn 活池 provider（治理热换面后立即用新池——与 HostSvc 同款）。
	poolFn func() *agentkitmcp.Pool
	log    logx.Logger
	// archiveRoot 目标主机文件改动归档根目录（阶段六）；空=该能力未开启。
	archiveRoot string
}

// New 构造工作区服务。
//
// @param archiveRoot 目标主机文件改动归档根目录（阶段六）；空=该能力未开启
//
//	（控制台「改动」面据此显示「未开启」而不是「没有改动」）。
func New(sessions *session.SessionSvc, poolFn func() *agentkitmcp.Pool, log logx.Logger, archiveRoot string) *Svc {
	return &Svc{sessions: sessions, poolFn: poolFn, log: log, archiveRoot: archiveRoot}
}

// archiveRootOf 归档根目录（装配面注入）。
func (s *Svc) archiveRootOf() string { return s.archiveRoot }

func (s *Svc) activePool() *agentkitmcp.Pool {
	if s.poolFn != nil {
		return s.poolFn()
	}
	return nil
}

// hostOf 取会话的目标主机（空串=本机，与会话 Host 语义同）。
func (s *Svc) hostOf(ctx context.Context, sessionID string) (string, error) {
	if s.sessions == nil {
		return "", errors.New("workspace: 会话服务未装配")
	}
	sess, _, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if sess == nil {
		return "", errors.New("workspace: 会话不存在")
	}
	return sess.Host, nil
}

// call 执行一次 file_manager 工具调用，返回 stdout。
func (s *Svc) call(ctx context.Context, host, action, p string) (string, error) {
	pool := s.activePool()
	if pool == nil {
		return "", ErrUnavailable
	}
	args, err := json.Marshal(map[string]any{
		"host":   host,
		"action": action,
		"path":   p,
	})
	if err != nil {
		return "", err
	}
	out, _, reason := hostdiag.InvokeMCPTool(ctx, pool, "目标主机文件", MCPServerTerminal, ToolFileManager, string(args))
	if reason != "" {
		return "", fmt.Errorf("%w: %s", ErrUnavailable, reason)
	}
	return extractStdout(out)
}

// okEnvelope terminalx 的 _ok/_err 信封（{success, data, error}）。Error 用指针：
// 区分「无 error 键」与「空 error」（两者都须走载荷片段兜底，不得空尾）。
type okEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
		ExitCode int    `json:"exit_code"`
	} `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// extractStdout 从工具返回文本里取 stdout（_ok 信封；失败信封转错误）。
//
// 形态史（判据演进）：mcpkit 池缺省返回**完整 RPC result JSON**（{"jsonrpc":…,
// "result":{…}}）——顶层包装也是合法 JSON 但**没有 success 键**，候选段直接往
// 信封 struct 上 unmarshal（未知键忽略 ⇒ 恒「解析成功」）会把包装层当成
// Success=false 的失败信封 ⇒ 一切正常返回都变成「工具失败：」空尾 500（生产实弹，
// 2026-11-03）。两道修正：
//
//  1. 剥包装走 harness protocol.PayloadCandidates 骨架（structuredContent 优先 /
//     content 文本内层 / 裸串兜底）——与 executors/credential/hostdiag 三处同构；
//  2. 解析谓词要求候选段**顶层显式带 success 键**才算信封——严格区分「失败信封」
//     与「压根不是信封」（包装层/纯文本观察），后者不得拍成空尾失败。
//
// ⭐ 批次五百一十九起池开 TextResult（mcpkit#39）：InvokableRun 返回已是剥壳后的
// **terminalx _ok 信封文本**（第一层 RPC 壳由池内单源剥掉）——PayloadCandidates
// 的多形态兼容（success 键判别+裸串兜底）对信封文本照常命中，判据不变；本注释
// 保留形态史供排障。空 error 兜底：失败信封没给 message/code 时带载荷片段（判读原则：裁决文本是
// 唯一可诊断信息，永不空尾）。
func extractStdout(out string) (string, error) {
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return "", errors.New("workspace: 工具返回空")
	}
	for _, seg := range extractCandidates(trimmed) {
		env, ok := parseEnvelope(seg)
		if !ok {
			continue
		}
		if env.Success {
			return env.Data.Stdout, nil
		}
		msg := ""
		if env.Error != nil {
			msg = env.Error.Message
			if msg == "" {
				msg = env.Error.Code
			}
		}
		if msg == "" {
			msg = tail(seg, 160)
		}
		return "", ekiterrors.Newf("workspace: 工具失败：%s", msg)
	}
	return "", ekiterrors.Newf("workspace: 工具返回不可解析：%s", tail(trimmed, 160))
}

// extractCandidates 候选段序列：protocol 剥包装（structuredContent 优先 / content
// 文本内层 / 裸串兜底）+ 旧行为的逐行 JSON 段兜底（工具多段文本场景保留）。
func extractCandidates(trimmed string) []string {
	return append(protocol.PayloadCandidates(trimmed, true), splitJSONCandidates(trimmed)...)
}

// parseEnvelope 解析 terminalx 信封。ok=false 表示该段**不是信封**（非 JSON 对象，
// 或顶层没有 success 键）——与「是信封但 success=false（工具失败）」严格区分。
//
// ⭐ 变异锚点（已实测）：去掉 success 键探测 ⇒ 非信封文本/包装层重新被当失败信封，
// TestExtractStdout非信封文本不可解析带片段 必红（彼时错误从「不可解析+真因」
// 退化成「工具失败：<包装层片段>」）。注意 PayloadCandidates 候选序是
// structuredContent/text 内层在前、裸串在后——包装层测试（TestExtractStdout
// MCP包装层*）红在**剥包装缺失**（变异 extractCandidates 时触发），两个变异各钉
// 各的判据面，勿混。
func parseEnvelope(seg string) (okEnvelope, bool) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(seg), &probe); err != nil {
		return okEnvelope{}, false
	}
	if _, has := probe["success"]; !has {
		return okEnvelope{}, false
	}
	var env okEnvelope
	if err := json.Unmarshal([]byte(seg), &env); err != nil {
		return okEnvelope{}, false
	}
	return env, true
}

// tail 载荷尾部片段（诊断用；s 短于 n 时原样返回）。
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

// splitJSONCandidates 从多行文本里挑出可能的 JSON 段。
func splitJSONCandidates(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		out = append(out, s)
	}
	return out
}

// List 列目标主机目录。
func (s *Svc) List(ctx context.Context, sessionID, p string) (*ListResult, error) {
	host, err := s.hostOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	dir := normalizeRemotePath(p)
	stdout, err := s.call(ctx, host, "list", dir)
	if err != nil {
		return nil, err
	}
	entries := parseLSLong(stdout, dir)
	return &ListResult{Path: dir, Host: host, Entries: entries}, nil
}

// Read 读目标主机文件。
func (s *Svc) Read(ctx context.Context, sessionID, p string, maxBytes int) (*ReadResult, error) {
	host, err := s.hostOf(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	file := normalizeRemotePath(p)
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxBytes > MaxBytesCeiling {
		maxBytes = MaxBytesCeiling
	}
	stdout, err := s.call(ctx, host, "read", file)
	if err != nil {
		return nil, err
	}
	// ⚠️ 截断按**字节**（不是 rune）——多字节字符被切半会乱码；故先按字节截，
	// 再把尾部不完整的 UTF-8 序列退掉（不吐替换符）。
	buf := []byte(stdout)
	truncated := false
	if len(buf) > maxBytes {
		buf = buf[:maxBytes]
		truncated = true
	}
	buf = trimIncompleteUTF8(buf)
	text := string(buf)
	return &ReadResult{
		Path:      file,
		Content:   text,
		Truncated: truncated,
		Size:      int64(len(buf)),
		Mime:      guessMime(file),
		Binary:    looksBinary(text),
	}, nil
}

// normalizeRemotePath 归一远端路径（空=根；相对路径按根解释；去掉结尾斜杠）。
func normalizeRemotePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return path.Clean(p)
}

// trimIncompleteUTF8 去掉尾部不完整的多字节序列（截断时避免半个字符乱码）。
//
// ⭐ 判据用 `utf8.DecodeLastRune`：**只有当尾部真的解不出完整 rune 时才退字节**。
// （早先的实现按「往前找起始字节」判断——那会把**完整**的多字节串也裁掉：
// "扁鹊诊断" 末字节是续字节，往前碰到起始字节就误判成「半个字符」。）
func trimIncompleteUTF8(b []byte) []byte {
	for len(b) > 0 {
		r, size := utf8.DecodeLastRune(b)
		if r != utf8.RuneError || size > 1 {
			// 尾部是完整 rune（含合法的 U+FFFD，size=3）⇒ 不用裁。
			return b
		}
		// 尾部解不出完整 rune ⇒ 可能是被截断的半个字符，退一个字节再看。
		b = b[:len(b)-1]
	}
	return b
}

// looksBinary 粗判二进制（含 NUL 字节 ⇒ 二进制）。
func looksBinary(s string) bool {
	return strings.ContainsRune(s, 0)
}

// guessMime 按扩展名粗判 mime（前端只用来选预览方式）。
func guessMime(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".txt", ".log":
		return "text/plain"
	case ".md", ".markdown":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".yaml", ".yml":
		return "application/yaml"
	case ".sh", ".bash":
		return "text/x-shellscript"
	case ".conf", ".ini", ".toml":
		return "text/plain"
	case ".py":
		return "text/x-python"
	case ".go":
		return "text/x-go"
	case ".js", ".ts", ".tsx", ".jsx":
		return "text/javascript"
	case ".html", ".htm":
		return "text/html"
	case ".csv":
		return "text/csv"
	case ".xml":
		return "application/xml"
	case ".gz", ".tgz", ".zip", ".xz", ".bz2":
		return "application/octet-stream"
	default:
		return "text/plain"
	}
}

// atoiSafe 字符串转 int64（失败=0）。
func atoiSafe(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
