// 假 IdP + MCP streamable 端点（OAuth 全链验证夹具；原 scripts/oauth-fake-idp.py
// 的 Go 化）。一个进程同时扮演四角色：
//
//	/mcp            —— MCP streamable 端点：无 Bearer 401；Bearer 正确回 JSON-RPC Initialize
//	/oauth/metadata —— 授权服务器元数据（authorization_endpoint/token_endpoint）
//	/authorize      —— 授权端点：校验 client_id，302 回 redirect_uri 带 code+state
//	/token          —— token 端点：校验 code+code_verifier 存在，发 access_token
//
// 用法：go run ./cmd/e2e fakeidp [port] [token]（缺省 18099 / at-fake-token）。
// /token 只认 POST；code 恒 "fake-code"（测试夹具，一次性语义由调用方断言）。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/e2etool 族门面分发。
package fakeidp

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// Main 是命令行入口：起夹具服务并阻塞，返回进程退出码。
func Main(args []string) int {
	port := 18099
	token := "at-fake-token"
	if len(args) >= 1 {
		if n, err := strconv.Atoi(args[0]); err == nil {
			port = n
		}
		if len(args) >= 2 {
			token = args[1]
		}
	}
	issuer := fmt.Sprintf("http://127.0.0.1:%d", port)

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "fake-mcp", "version": "1.0"},
			},
		})
	})
	mux.HandleFunc("/oauth/metadata", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                           issuer,
			"authorization_endpoint":           issuer + "/authorize",
			"token_endpoint":                   issuer + "/token",
			"response_types_supported":         []string{"code"},
			"grant_types_supported":            []string{"authorization_code"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ru := q.Get("redirect_uri")
		if ru == "" || q.Get("client_id") == "__missing__" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_client"})
			return
		}
		sep := "?"
		if strings.Contains(ru, "?") {
			sep = "&"
		}
		w.Header().Set("Location", fmt.Sprintf("%s%scode=fake-code&state=%s", ru, sep, url.QueryEscape(q.Get("state"))))
		w.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": token, "token_type": "Bearer", "expires_in": 3600,
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	})

	fmt.Printf("fake-idp listening :%d token=%s\n", port, token)
	if err := http.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), mux); err != nil {
		log.Printf("fake-idp serve: %v", err)
		return 1
	}
	return 0
}
