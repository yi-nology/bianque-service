package mcpcall

// mcpcall 的命令面契约单测。
//
// 判据面是**进程退出码 + stdout/stderr 的落点与形态**——这个夹具被 e2e 脚本
// 按字面量 grep（jx 同哲学），所以「结果落 stdout 还是 stderr」「退出码是几」
// 就是它的契约本身，不是实现细节。故每条用例都钉三件套：退出码、落点、形态。
//
// 三条纪律（都是踩过的坑）：
//
//   - **绝不把非法 flag 传进 Main**：flag 面是 flag.ExitOnError，非法 flag 会
//     直接 os.Exit 杀掉测试二进制。那条路径只能靠子进程观测
//     （见 TestMainInvalidFlagExitsInSubprocess）。
//   - **不占固定端口**：MCP Server 用 httptest 的随机端口；网络失败面用
//     127.0.0.1:1（无人监听 → connection refused），不与并行会话互踩。
//   - **不自己造判据**：MCP Server 用的是 mcp-go 自己的实现，桩服务器也按
//     JSON-RPC 2.0 说话——测试里另造一份「MCP 长得像」的实现，等于把
//     契约抄成两份，漂移了没人知道。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/oagentkit/runtime/procx"
)

// mcpCapture 跑一次 fn，把退出码、stdout、stderr 三件套原样取回。
//
// mcpcall 用 fmt.Println 写 stdout、用 fmt.Fprintln(os.Stderr, ...) 写诊断，
// 两者都走**包级变量** os.Stdout / os.Stderr，故这里替换变量而不是替换 fd：
// 替换 fd 会漏掉写到旧 fd 的日志，替换变量才与真实调用路径一致。
func mcpCapture(t *testing.T, fn func() int) (int, string, string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()

	outCh := make(chan string, 1)
	errCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(outR)
		outCh <- string(b)
	}()
	go func() {
		b, _ := io.ReadAll(errR)
		errCh <- string(b)
	}()

	code := fn()

	os.Stdout, os.Stderr = oldOut, oldErr
	_ = outW.Close()
	_ = errW.Close()
	out, errOut := <-outCh, <-errCh
	_ = outR.Close()
	_ = errR.Close()
	return code, out, errOut
}

// mcpStartServer 起一个真的 MCP Server（Streamable HTTP），返回 host:port。
//
// 用 httptest 的随机端口：e2e 段的固定端口会与并行会话互踩（AGENTS.md 纪律）。
// 三个工具分别覆盖三条不同的输出分支：文本内容 / 空结果 / 非文本内容。
func mcpStartServer(t *testing.T) string {
	t.Helper()
	s := server.NewMCPServer("mcpcall-test", "0.1.0")
	s.AddTool(mcp.NewTool("echo", mcp.WithDescription("回显 x"), mcp.WithString("x")),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			x, _ := req.GetArguments()["x"].(string)
			return mcp.NewToolResultText("echo:" + x), nil
		})
	s.AddTool(mcp.NewTool("empty", mcp.WithDescription("空结果")),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		})
	s.AddTool(mcp.NewTool("image", mcp.WithDescription("非文本内容")),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				mcp.ImageContent{Type: "image", Data: "AA==", MIMEType: "image/png"},
			}}, nil
		})
	ts := httptest.NewServer(server.NewStreamableHTTPServer(s))
	t.Cleanup(ts.Close)
	return strings.TrimPrefix(ts.URL, "http://")
}

// mcpStartStub 起一个最小 JSON-RPC 桩：initialize 成功，tools/list 恒失败。
//
// 为什么需要它：真 MCP Server 的 tools/list 不会失败（没有工具就返回空数组），
// 「tools/list 失败 ⇒ 退出码 1」这条契约用真 server 观测不到。
// 附带返回最近一次请求的 Authorization 头——token 面的断言需要它。
func mcpStartStub(t *testing.T) (string, func() string) {
	t.Helper()
	var mu sync.Mutex
	var auth string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		auth = r.Header.Get("Authorization")
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if len(req.ID) == 0 { // 通知（initialized）无回包
			w.WriteHeader(http.StatusAccepted)
			return
		}
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		fail := func(msg string) {
			write(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"error": map[string]any{"code": -32601, "message": msg},
			})
		}
		switch req.Method {
		case "server/discover":
			// 客户端先探 modern 协议；这里报错把它逼回 legacy initialize 握手。
			fail("stub 不支持 server/discover")
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"protocolVersion": mcp.LATEST_LEGACY_PROTOCOL_VERSION,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "stub", "version": "0"},
			}})
		default:
			fail("stub 拒绝 " + req.Method)
		}
	})
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return strings.TrimPrefix(ts.URL, "http://"), func() string {
		mu.Lock()
		defer mu.Unlock()
		return auth
	}
}

// TestMainNoPositionalArgPrintsUsage 缺位置参数 ⇒ 用法提示进 stderr、退出码 2。
//
// 落点是契约的一半：用法提示若落 stdout，会污染 e2e 脚本对结果的 grep。
func TestMainNoPositionalArgPrintsUsage(t *testing.T) {
	code, out, errOut := mcpCapture(t, func() int { return Main(nil) })
	if code != 2 {
		t.Fatalf("缺位置参数应退出码 2，得 %d", code)
	}
	if out != "" {
		t.Errorf("用法提示不该落 stdout（会污染结果 grep），得 %q", out)
	}
	if !strings.Contains(errOut, "用法: mcpcall") {
		t.Errorf("stderr 应含用法提示，得 %q", errOut)
	}
}

// TestMainUnknownMethodRejected 未知 method ⇒ 退出码 2、诊断进 stderr。
func TestMainUnknownMethodRejected(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/bogus"})
	})
	if code != 2 {
		t.Fatalf("未知 method 应退出码 2，得 %d", code)
	}
	if out != "" {
		t.Errorf("未知 method 不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "未知 method: tools/bogus") {
		t.Errorf("stderr 应指出未知 method，得 %q", errOut)
	}
}

// TestMainToolsListPrintsToolNames tools/list ⇒ stdout 单行 JSON（工具名数组）。
//
// 断言「单行」是因为 e2e 脚本按行取结果；断言「数组」是因为它必须能被下游
// 直接当工具名清单用。
func TestMainToolsListPrintsToolNames(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/list"})
	})
	if code != 0 {
		t.Fatalf("tools/list 应成功，得退出码 %d（stderr=%q）", code, errOut)
	}
	if errOut != "" {
		t.Errorf("成功路径不该有 stderr，得 %q", errOut)
	}
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("输出应是单行 JSON，得 %q", out)
	}
	var names []string
	if err := json.Unmarshal([]byte(out), &names); err != nil {
		t.Fatalf("输出应是 JSON 字符串数组: %v（原文 %q）", err, out)
	}
	sort.Strings(names)
	want := []string{"echo", "empty", "image"}
	if len(names) != len(want) {
		t.Fatalf("工具名清单应含 %v，得 %v", want, names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("工具名清单应含 %v，得 %v", want, names)
		}
	}
}

// TestMainToolsCallPrintsRawText tools/call ⇒ stdout 是结果文本原文（不是 JSON 包裹）。
//
// 「原文」是这条命令存在的理由：e2e 脚本要直接 grep 工具返回的正文，
// 若被 JSON 包一层，grep 就得先解包——那正是 jx 之类工具的活，不该由调用面强加。
func TestMainToolsCallPrintsRawText(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call", "-name", "echo", "-args", `{"x":"hi"}`})
	})
	if code != 0 {
		t.Fatalf("tools/call 应成功，得退出码 %d（stderr=%q）", code, errOut)
	}
	if out != "echo:hi\n" {
		t.Fatalf("tools/call 应输出结果文本原文 %q，得 %q", "echo:hi\n", out)
	}
}

// TestMainToolsCallRequiresName tools/call 缺 -name ⇒ 退出码 2、诊断进 stderr。
func TestMainToolsCallRequiresName(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call"})
	})
	if code != 2 {
		t.Fatalf("tools/call 缺 -name 应退出码 2，得 %d", code)
	}
	if out != "" {
		t.Errorf("参数错误不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "tools/call 需 -name") {
		t.Errorf("stderr 应指出缺 -name，得 %q", errOut)
	}
}

// TestMainToolsCallRejectsInvalidArgsJSON -args 不是合法 JSON ⇒ 退出码 2。
//
// 落点同样重要：参数错误若落 stdout，e2e 脚本会把错误串当结果 grep。
func TestMainToolsCallRejectsInvalidArgsJSON(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call", "-name", "echo", "-args", `{bad`})
	})
	if code != 2 {
		t.Fatalf("-args 非法 JSON 应退出码 2，得 %d", code)
	}
	if out != "" {
		t.Errorf("参数错误不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "args JSON 非法") {
		t.Errorf("stderr 应指出 args JSON 非法，得 %q", errOut)
	}
}

// TestMainToolsCallEmptyResultRejected 空结果 ⇒ 退出码 1（不是 0）。
//
// 「空结果」不是成功：e2e 脚本按退出码判断成败，空结果若返回 0，等于把
// 「什么都没拿到」报成「拿到了」。
func TestMainToolsCallEmptyResultRejected(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call", "-name", "empty"})
	})
	if code != 1 {
		t.Fatalf("空结果应退出码 1，得 %d", code)
	}
	if out != "" {
		t.Errorf("空结果不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "空结果") {
		t.Errorf("stderr 应指出空结果，得 %q", errOut)
	}
}

// TestMainToolsCallNonTextContentIsJSON 非文本内容 ⇒ stdout 输出 JSON 数组。
//
// 文本内容走「原文」分支，非文本内容没有原文可给，只能落 JSON——
// 这一支不许被前面的文本分支吞掉。
func TestMainToolsCallNonTextContentIsJSON(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call", "-name", "image"})
	})
	if code != 0 {
		t.Fatalf("非文本内容应成功，得退出码 %d（stderr=%q）", code, errOut)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("非文本内容应输出 JSON 数组: %v（原文 %q）", err, out)
	}
	if len(items) != 1 || items[0]["type"] != "image" {
		t.Fatalf("JSON 数组应是 image 内容，得 %q", out)
	}
}

// TestMainToolsCallUnknownToolFails 调用不存在的工具 ⇒ 退出码 1、诊断进 stderr。
func TestMainToolsCallUnknownToolFails(t *testing.T) {
	addr := mcpStartServer(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/call", "-name", "nope"})
	})
	if code != 1 {
		t.Fatalf("调用不存在的工具应退出码 1，得 %d", code)
	}
	if out != "" {
		t.Errorf("调用失败不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "tools/call:") {
		t.Errorf("stderr 应以 tools/call: 起头，得 %q", errOut)
	}
}

// TestMainToolsListServerError 列表失败 ⇒ 退出码 1、诊断进 stderr。
func TestMainToolsListServerError(t *testing.T) {
	addr, _ := mcpStartStub(t)
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "tools/list"})
	})
	if code != 1 {
		t.Fatalf("tools/list 失败应退出码 1，得 %d", code)
	}
	if out != "" {
		t.Errorf("tools/list 失败不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "tools/list:") {
		t.Errorf("stderr 应以 tools/list: 起头，得 %q", errOut)
	}
}

// TestMainTokenSentAsBearer -token ⇒ 请求头带 Authorization: Bearer <token>。
//
// token 面是夹具的鉴权面：漏带 token 时服务端 401，客户端报的却是别的错，
// 排查成本极高——这里把「token 真的进了请求头」钉死。
func TestMainTokenSentAsBearer(t *testing.T) {
	addr, lastAuth := mcpStartStub(t)
	_, _, _ = mcpCapture(t, func() int {
		return Main([]string{"-addr", addr, "-token", "tok-1", "tools/list"})
	})
	if got := lastAuth(); got != "Bearer tok-1" {
		t.Fatalf("请求头应是 %q，得 %q", "Bearer tok-1", got)
	}
}

// TestMainUnreachableAddrFailsClosed 目标不可达 ⇒ 退出码 1，且错误串指到目标地址。
//
// 「指到目标地址」是排障面：e2e 脚本连不上时，报错必须让人一眼看出连的是哪个
// host:port，否则只能回去猜参数。
func TestMainUnreachableAddrFailsClosed(t *testing.T) {
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", "127.0.0.1:1", "tools/list"})
	})
	if code != 1 {
		t.Fatalf("目标不可达应退出码 1，得 %d", code)
	}
	if out != "" {
		t.Errorf("连接失败不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "initialize:") {
		t.Errorf("stderr 应说明失败发生在 initialize，得 %q", errOut)
	}
	if !strings.Contains(errOut, "127.0.0.1:1") {
		t.Errorf("错误串应指到目标地址 127.0.0.1:1，得 %q", errOut)
	}
}

// TestMainInvalidAddrIsClientError 地址本身非法 ⇒ 退出码 1，诊断带 client: 前缀。
//
// 形态上是「客户端建连失败」而不是「服务端拒绝」：两者都非零，但排障方向不同
// （前者是参数写错，后者是服务没起来）。
func TestMainInvalidAddrIsClientError(t *testing.T) {
	code, out, errOut := mcpCapture(t, func() int {
		return Main([]string{"-addr", "127.0.0.1:notaport", "tools/list"})
	})
	if code != 1 {
		t.Fatalf("非法地址应退出码 1，得 %d", code)
	}
	if out != "" {
		t.Errorf("建连失败不该有 stdout，得 %q", out)
	}
	if !strings.Contains(errOut, "client:") {
		t.Errorf("stderr 应以 client: 起头，得 %q", errOut)
	}
	if !strings.Contains(errOut, "notaport") {
		t.Errorf("错误串应回显出错的地址段，得 %q", errOut)
	}
}

// mcpFlagProbeEnv 子进程探针开关：置位时该测试进程改走「喂非法 flag」那条路。
const mcpFlagProbeEnv = "BIANQUE_MCPCALL_FLAG_PROBE"

// TestMainInvalidFlagExitsInSubprocess 非法 flag ⇒ 进程退出码 2 + flag 的用法输出。
//
// 为什么必须起子进程：flag 面用的是 flag.ExitOnError，非法 flag 会让 flag 包
// 直接 os.Exit——在测试进程里调它等于把测试二进制杀掉（连带同包其它用例一起红）。
// 故这条契约只能在子进程里观测。
//
// 顺带钉住一个事实：Main 里 `if err := fs.Parse(args); err != nil { return 2 }`
// 这一段**不可达**——ExitOnError 时 Parse 永远不返回错误，退出由 flag 包负责。
func TestMainInvalidFlagExitsInSubprocess(t *testing.T) {
	if os.Getenv(mcpFlagProbeEnv) == "1" {
		// 子进程：flag 包会在这里 os.Exit(2)，本行之后不执行。
		Main([]string{"-bogus"})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainInvalidFlagExitsInSubprocess$")
	cmd.Env = procx.ChildEnv([]string{mcpFlagProbeEnv + "=1"})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &bytes.Buffer{}
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("子进程应以非零退出码结束，得 err=%v（stderr=%q）", err, stderr.String())
	}
	if ee.ExitCode() != 2 {
		t.Fatalf("非法 flag 应退出码 2，得 %d（stderr=%q）", ee.ExitCode(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "flag provided but not defined: -bogus") {
		t.Errorf("stderr 应含 flag 的报错，得 %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Usage of mcpcall:") {
		t.Errorf("stderr 应含 flag 的用法输出，得 %q", stderr.String())
	}
}

// TestMainHelpExitsZero -h ⇒ 退出码 0、用法输出进 stderr。
//
// 与非法 flag 的对照：-h 是「问用法」，退出码必须是 0——
// e2e 脚本用 -h 自检时，拿到非零会被当成工具坏了。
func TestMainHelpExitsZero(t *testing.T) {
	if os.Getenv(mcpFlagProbeEnv) == "help" {
		Main([]string{"-h"})
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainHelpExitsZero$")
	cmd.Env = procx.ChildEnv([]string{mcpFlagProbeEnv + "=help"})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &bytes.Buffer{}
	err := cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("-h 应退出码 0，得 %d（stderr=%q）", ee.ExitCode(), stderr.String())
		}
		t.Fatalf("跑子进程失败: %v", err)
	}
	if !strings.Contains(stderr.String(), "Usage of mcpcall:") {
		t.Errorf("stderr 应含 flag 的用法输出，得 %q", stderr.String())
	}
}
