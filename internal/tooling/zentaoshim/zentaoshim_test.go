package zentaoshim

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestHelperServer 是测试用的「真实 MCP server」替身（经 -test.run 拉起）。
// 只实现 tools/list；若收到 initialize 会回一个可识别标记——用来断言垫片
// 确实本地应答了握手、没有把 initialize 透传下去。
func TestHelperServer(t *testing.T) {
	if os.Getenv("ZENTAO_SHIM_HELPER") != "1" {
		return
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	out := bufio.NewWriter(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		switch req.Method {
		case "tools/list":
			fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"ping","inputSchema":{"type":"object"}}]}}`+"\n", req.ID)
		case "initialize":
			fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"helper-saw-initialize","capabilities":{},"serverInfo":{"name":"helper","version":"0"}}}`+"\n", req.ID)
		}
		_ = out.Flush()
	}
	// 跳过 testing 框架的 PASS 输出（会污染垫片的行协议）。
	os.Exit(0)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// runShim 把 input 喂给垫片，返回客户端侧收到的全部行。
func runShim(t *testing.T, input string) string {
	t.Helper()
	t.Setenv("ZENTAO_SHIM_HELPER", "1")
	var out syncBuffer
	if err := Run(strings.NewReader(input), &out, os.Args[0], []string{"-test.run=TestHelperServer"}); err != nil {
		t.Fatalf("Run 失败: %v（输出=%s）", err, out.String())
	}
	return out.String()
}

func TestInitializeAnsweredLocally(t *testing.T) {
	got := runShim(t, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"t","version":"0"},"_meta":{"io.modelcontextprotocol/protocolVersion":""}}}`+"\n")
	if !strings.Contains(got, `"protocolVersion":"2026-07-28"`) {
		t.Fatalf("initialize 未声明现代协议版本: %s", got)
	}
	if strings.Contains(got, "helper-saw-initialize") {
		t.Fatalf("initialize 被透传到真实桥（桥会 -32601 拒绝）: %s", got)
	}
	if !strings.Contains(got, `"id":1`) {
		t.Fatalf("initialize 应答未回显请求 id: %s", got)
	}
}

func TestToolsListPassthrough(t *testing.T) {
	got := runShim(t, strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`,
	}, "\n")+"\n")
	if !strings.Contains(got, `"name":"ping"`) {
		t.Fatalf("tools/list 未透传到真实桥或应答未回传: %s", got)
	}
	if strings.Contains(got, "notifications/initialized") {
		t.Fatalf("通知不应出现应答: %s", got)
	}
	if c := strings.Count(got, "\n"); c != 2 {
		t.Fatalf("应恰好两行应答（initialize + tools/list），实际 %d 行: %s", c, got)
	}
}

func TestPingAnsweredLocally(t *testing.T) {
	got := runShim(t, `{"jsonrpc":"2.0","id":7,"method":"ping"}`+"\n")
	if !strings.Contains(got, `"id":7`) || !strings.Contains(got, `"result":{}`) {
		t.Fatalf("ping 应由垫片本地应答: %s", got)
	}
}

func TestUsageWithoutSeparator(t *testing.T) {
	if code := Main([]string{"/bin/true"}); code != 2 {
		t.Fatalf("缺 -- 分隔符应返回 2，实际 %d", code)
	}
}
