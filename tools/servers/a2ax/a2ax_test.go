// A2A 出向桥单测：假对端（httptest）走通 card 拉取与 message/send 全链。
package a2ax

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestTruncateValidUTF8 截断不得产出非法 UTF-8（批次四百七十九红判据先行：
// 旧裸 s[:n] 字节切会在多字节字符中间下刀，中文 agent 文本必踩——修复前
// utf8.ValidString 在「预算落在汉字中间」的输入上为 false）。
func TestTruncateValidUTF8(t *testing.T) {
	// 3 字节/字 × 1000 字 = 3000 字节；预算 3001 落在字符 1001 的首字节处。
	in := strings.Repeat("测", 1000) + "尾巴"
	for budget := 1; budget <= len(in); budget++ {
		out := truncate(in, budget)
		if !utf8.ValidString(out) {
			t.Fatalf("预算 %d 产出非法 UTF-8: %q", budget, out)
		}
	}
	if got := truncate("短", 4000); got != "短" {
		t.Fatalf("预算内不应截断: %q", got)
	}
}

func TestFetchCardAndSendTask(t *testing.T) {
	var endpoint string
	var h http.HandlerFunc = func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/agent-card.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":        "remote-ops",
				"description": "远端运维 agent",
				"url":         endpoint,
				"version":     "0.3.0",
				"skills":      []map[string]any{{"id": "s1", "name": "巡检", "description": "全量巡检"}},
			})
		case "/rpc":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			var rpc struct {
				Method string `json:"method"`
				Params struct {
					Message struct {
						Parts []struct {
							Text string `json:"text"`
						} `json:"parts"`
					} `json:"message"`
				} `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			if rpc.Method != "message/send" {
				t.Errorf("method = %q", rpc.Method)
			}
			if len(rpc.Params.Message.Parts) == 0 || rpc.Params.Message.Parts[0].Text != "巡检一下" {
				t.Errorf("message parts 异常: %+v", rpc.Params.Message)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"id":"task-1","kind":"task","status":{"state":"completed"},"artifacts":[{"parts":[{"kind":"text","text":"巡检完成：未见异常"}]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	endpoint = srv.URL + "/rpc"

	card, err := fetchCard(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if card.Name != "remote-ops" || card.URL != srv.URL+"/rpc" {
		t.Fatalf("card 解析异常: %+v", card)
	}
	res, err := sendTask(context.Background(), srv.URL, "巡检一下")
	if err != nil {
		t.Fatal(err)
	}
	if res.State != "completed" || res.ID != "task-1" || !contains(res.Text, "未见异常") {
		t.Fatalf("task 结果异常: %+v", res)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
