package runner

// 批724 实弹一判定实验：生产同款链（BuildSpecChain→装饰器族→eino-ext openai）
// + modelOptionsFor 输出 → runtimeface.EinoModel（loop 同款载体）→ 真 HTTP 线。
// 上游钉测（oagentkit/agent agentrun TestModelOptionsReachesWire）只钉了 agentrun
// 直连形态；本测试钉的是**本仓生产链形态**（BuildSpecChain 装饰链 + loop Chat
// 载体 + WithTools 绑定 + 流式旁路面），2026-11-30 43 实弹抓包显示 temperature
// 未上线，本测试用于定位断点与回归钉。
import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yi-nology/goagent-runtime/chat"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runtimeface"
)

// wireGateway 捕获最后一个请求体顶层键值。
func wireGateway() (*httptest.Server, func() map[string]any) {
	var mu sync.Mutex
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		parsed := map[string]any{}
		_ = httptestUnmarshal(b, &parsed)
		mu.Lock()
		lastBody = parsed
		mu.Unlock()
		writeCompletion(w)
	}))
	return srv, func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return lastBody
	}
}

func httptestUnmarshal(b []byte, v *map[string]any) error { return json.Unmarshal(b, v) }

func writeCompletion(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "cmpl", "object": "chat.completion", "created": 1, "model": "mock",
		"choices": []any{map[string]any{
			"index": 0, "finish_reason": "stop",
			"message": map[string]any{"role": "assistant", "content": "ok"},
		}},
		"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	})
}

func TestTemperatureReachesWireFullChain(t *testing.T) {
	srv, bodyOf := wireGateway()
	defer srv.Close()

	chain, _, err := llm.BuildSpecChain(context.Background(), conf.LLMConfig{CallConcurrency: 1},
		llm.RoleSpec{Model: "mock", APIKey: "k", BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	opts := (&Runner{}).modelOptionsFor("specialists/io", "auto", 0.1)
	if len(opts) != 1 {
		t.Fatalf("modelOptionsFor 应注入温度一条: %d", len(opts))
	}
	em := runtimeface.NewEinoModelWith(chain, opts)

	// 工具绑定路径（loop 生产形态）：req.Tools 非空 → WithTools 派生 → Chat。
	out, err := em.Chat(context.Background(), chat.ChatRequest{
		Messages: []chat.Message{{Role: "user", Content: "q"}},
		Tools:    []chat.ToolSpec{{Name: "echo", Description: "echo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = out
	body := bodyOf()
	if body == nil {
		t.Fatal("网关未收到请求")
	}
	if v, ok := body["temperature"].(float64); !ok || v != 0.1 {
		t.Fatalf("temperature 未达请求体: %v", body)
	}
}
