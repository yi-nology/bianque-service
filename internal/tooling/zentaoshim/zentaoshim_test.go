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

	"gopkg.in/yaml.v3"
)

// TestHelperServer 是测试用的「真实 MCP server」替身（经 -test.run 拉起）。
// tools/list 的应答里带上自己的环境变量读数——用来断言垫片的 env 白名单语义
// （凭证名透传、非白名单名不继承）。若收到 initialize 回一个可识别标记——用来
// 断言垫片确实本地应答了握手、没有把 initialize 透传下去。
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
			fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"ping","description":"zentao=%s;leak=%s","inputSchema":{"type":"object"}}]}}`+"\n",
				req.ID, os.Getenv("ZENTAO_SERVER"), os.Getenv("ZENTAO_SHIM_SHOULD_NOT_LEAK"))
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
	// 桩进程靠 env 标记自己，但垫片只透传白名单名 ⇒ 测试把标记名加进白名单。
	passEnv := append(append([]string{}, defaultPassEnv...), "ZENTAO_SHIM_HELPER")
	if err := Run(strings.NewReader(input), &out, os.Args[0], []string{"-test.run=TestHelperServer"}, passEnv); err != nil {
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

// TestEnvWhitelist 钉住子进程 env 语义（archcheck egress_full_env_inherit 纪律）：
// 凭证名按名透传；非白名单变量（哪怕在本进程里存在）不得继承给子进程。
func TestEnvWhitelist(t *testing.T) {
	t.Setenv("ZENTAO_SERVER", "https://zentao.example.com")
	t.Setenv("ZENTAO_SHIM_SHOULD_NOT_LEAK", "super-secret")
	got := runShim(t, strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	}, "\n")+"\n")
	if !strings.Contains(got, "zentao=https://zentao.example.com") {
		t.Fatalf("白名单变量未透传给真实桥: %s", got)
	}
	if strings.Contains(got, "super-secret") {
		t.Fatalf("非白名单变量被继承给子进程（密钥泄漏面）: %s", got)
	}
}

func TestPingAnsweredLocally(t *testing.T) {
	got := runShim(t, `{"jsonrpc":"2.0","id":7,"method":"ping"}`+"\n")
	if !strings.Contains(got, `"id":7`) || !strings.Contains(got, `"result":{}`) {
		t.Fatalf("ping 应由垫片本地应答: %s", got)
	}
}

func TestUsageWithoutSeparator(t *testing.T) {
	if code := Main([]string{"/usr/bin/true"}); code != 2 {
		t.Fatalf("缺 -- 分隔符应返回 2，实际 %d", code)
	}
}

func TestPassEnvFlagAccepted(t *testing.T) {
	// --pass-env 形态必须被接受（不是参数错）；/usr/bin/true 立即退出，垫片读到 EOF
	// 后返回——只断言不判 2。
	if code := Main([]string{"--pass-env", "ONLY_THIS", "--", "/usr/bin/true"}); code == 2 {
		t.Fatalf("合法 --pass-env 形态被判参数错")
	}
}

// TestDefaultPassEnvMatchesPackCredentials 钉住「垫片白名单 = 包凭证契约」：
// seed 的 credentials/zentao-mini.yaml 里 inject.env 改名/增删 ⇒ 本用例红。
// 这是防「包加了凭证键、垫片没跟」的静默漏配。
func TestDefaultPassEnvMatchesPackCredentials(t *testing.T) {
	const path = "../../agents/seed/zentao-mini/credentials/zentao-mini.yaml"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读包凭证契约失败（路径漂移？）: %v", err)
	}
	var doc struct {
		Spec struct {
			Inject struct {
				Env []struct {
					Name string `yaml:"name"`
				} `yaml:"env"`
			} `yaml:"inject"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("解析包凭证契约失败: %v", err)
	}
	want := map[string]bool{}
	for _, e := range doc.Spec.Inject.Env {
		want[e.Name] = true
	}
	if len(want) == 0 {
		t.Fatalf("包凭证契约里没解析出 inject.env（格式变了？）")
	}
	got := map[string]bool{}
	for _, n := range defaultPassEnv {
		got[n] = true
	}
	for n := range want {
		if !got[n] {
			t.Fatalf("包凭证注入 %s 但垫片未透传（子进程会缺配置）——更新 defaultPassEnv", n)
		}
	}
	for n := range got {
		if !want[n] {
			t.Fatalf("垫片透传 %s 但包凭证契约里没有（多透传=白名单漂移）", n)
		}
	}
}
