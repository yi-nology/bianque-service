// ACP 入站桥单测：httptest 假扁鹊服务（创建/轮询/追问三端点）+ 内存 stdio——
// initialize/session/new/session/prompt 全流程、method-not-found、追问复用会话。
package acp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func fakeBianque(t *testing.T, calls *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	sessionStatus := "running"
	report := ""
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/sessions" && r.Method == http.MethodPost:
			sessionStatus = "running"
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"session_id": "sess-fake-1"}})
		case r.URL.Path == "/api/v1/sessions/sess-fake-1" && r.Method == http.MethodGet:
			if sessionStatus == "running" {
				sessionStatus = "succeeded" // 首次轮询即终态（测试不等真实节拍）
				report = "# 诊断报告\n\n磁盘正常。"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"session": map[string]any{
					"session_id": "sess-fake-1", "status": sessionStatus, "final_report": report,
				},
			}})
		case r.URL.Path == "/api/v1/sessions/sess-fake-1/input" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 404})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runRPC(t *testing.T, opts Options, lines []string) string {
	t.Helper()
	in := strings.NewReader(strings.Join(lines, "\n") + "\n")
	var out strings.Builder
	if err := Serve(in, &out, opts); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	return out.String()
}

func TestACPLifecycle(t *testing.T) {
	var calls []string
	srv := fakeBianque(t, &calls)
	out := runRPC(t, Options{BaseURL: srv.URL, Expert: "platform/ask-ops"}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"acs-x","prompt":"磁盘告警排查一下"}}`,
	})
	if !strings.Contains(out, `"protocolVersion":1`) {
		t.Fatalf("initialize 应回 protocolVersion 1: %s", out)
	}
	if !strings.Contains(out, `"sessionId":"acs-`) {
		t.Fatalf("session/new 应派发会话号: %s", out)
	}
	if !strings.Contains(out, `"stopReason":"end_of_turn"`) {
		t.Fatalf("prompt 应以 end_of_turn 收束: %s", out)
	}
	if !strings.Contains(out, "磁盘正常") {
		t.Fatalf("agent_message_chunk 应承载定稿报告: %s", out)
	}
	if !strings.Contains(out, `"sessionUpdate":"agent_message_chunk"`) {
		t.Fatalf("应发 session/update 通知: %s", out)
	}
	// 建会话带 pinned_expert（请求体在服务端已消费；以调用序断言桥接路径）。
	joined := strings.Join(calls, ",")
	if !strings.Contains(joined, "POST /api/v1/sessions,GET /api/v1/sessions/sess-fake-1") {
		t.Fatalf("桥接调用序不符: %s", joined)
	}
}

func TestACPFollowupReusesSession(t *testing.T) {
	var calls []string
	srv := fakeBianque(t, &calls)
	out := runRPC(t, Options{BaseURL: srv.URL, Expert: "platform/ask-ops"}, []string{
		`{"jsonrpc":"2.0","id":1,"method":"session/prompt","params":{"sessionId":"acs-1","prompt":"第一问"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/prompt","params":{"sessionId":"acs-1","prompt":"第二问（追问）"}}`,
	})
	if strings.Count(out, `"stopReason":"end_of_turn"`) != 2 {
		t.Fatalf("两轮都应收束: %s", out)
	}
	// 第二问不得再建会话：建会话端点（路径恰为 /api/v1/sessions）只出现一次，
	// input 出现一次——子串计数会误吞 input 路径，按精确匹配算。
	creates, inputs := 0, 0
	for _, c := range calls {
		switch c {
		case "POST /api/v1/sessions":
			creates++
		case "POST /api/v1/sessions/sess-fake-1/input":
			inputs++
		}
	}
	if creates != 1 || inputs != 1 {
		t.Fatalf("追问应复用会话走 input: creates=%d inputs=%d calls=%v", creates, inputs, calls)
	}
}

func TestACPMethodNotFound(t *testing.T) {
	out := runRPC(t, Options{BaseURL: "http://127.0.0.1:1"}, []string{
		`{"jsonrpc":"2.0","id":9,"method":"fs/read","params":{}}`,
		`{"jsonrpc":"2.0","id":10,"method":"session/load","params":{}}`,
	})
	if strings.Count(out, "-32601") != 2 {
		t.Fatalf("未支持方法应回 -32601: %s", out)
	}
}

func TestACPNoiseLineSkipped(t *testing.T) {
	out := runRPC(t, Options{BaseURL: "http://127.0.0.1:1"}, []string{
		`not a json rpc line`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
	})
	if !strings.Contains(out, `"protocolVersion":1`) {
		t.Fatalf("噪声行后应继续处理: %s", out)
	}
}
