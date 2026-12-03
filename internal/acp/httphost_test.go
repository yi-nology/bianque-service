// httpHost 传输面补测（补 pkgcov ratchet 里 acp 的 71.2% vs 基线 73.6%）。
//
// httpHost 是 ACP 客户端↔扁鹊服务的传输层：入口/主机缺省、鉴权头、POST/GET
// 的错误面、建会话的载荷形状。这几处错了不报错（要么默默带错 host，要么把 4xx
// 当成正常返回），所以用 httptest 打真 HTTP 钉住。
package acp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gkacp "github.com/yi-nology/gopkg/acp"
)

func TestHTTPHostEntryAndHostDefaults(t *testing.T) {
	h := &httpHost{opts: Options{}}
	if got := h.entryOrDefault(); got != "incident" {
		t.Errorf("入口缺省 = %q，期望 incident", got)
	}
	if got := h.hostOrDefault(); got != "localhost" {
		t.Errorf("主机缺省 = %q，期望 localhost", got)
	}
	h2 := &httpHost{opts: Options{Entry: "e1", Host: "h1"}}
	if got := h2.entryOrDefault(); got != "e1" {
		t.Errorf("显式入口 = %q，期望 e1", got)
	}
	if got := h2.hostOrDefault(); got != "h1" {
		t.Errorf("显式主机 = %q，期望 h1", got)
	}
}

func TestHTTPHostAuthHeaderOnlyWhenTokenPresent(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://x/", nil)
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	(&httpHost{opts: Options{}}).auth(req)
	if req.Header.Get("Authorization") != "" {
		t.Errorf("无 token 时不应带 Authorization 头，实际 %q", req.Header.Get("Authorization"))
	}

	req2, err := http.NewRequest(http.MethodGet, "http://x/", nil)
	if err != nil {
		t.Fatalf("造请求失败: %v", err)
	}
	(&httpHost{opts: Options{Token: "tk"}}).auth(req2)
	if got := req2.Header.Get("Authorization"); got != "Bearer tk" {
		t.Errorf("Authorization = %q，期望 %q", got, "Bearer tk")
	}
}

func TestHTTPHostCreateSessionPayloadAndShape(t *testing.T) {
	var got map[string]any
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/sessions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":{\"session_id\":\"sess-1\"}}"))
	}))
	defer srv.Close()

	h := &httpHost{opts: Options{BaseURL: srv.URL, Expert: "io-analysis", Token: "tk"}, client: srv.Client()}
	id, err := h.CreateSession(context.Background(), gkacp.SessionRequest{Input: "看看磁盘"})
	if err != nil {
		t.Fatalf("CreateSession 失败: %v", err)
	}
	if id != "sess-1" {
		t.Errorf("会话 id = %q，期望 sess-1", id)
	}
	if got["entry"] != "incident" {
		t.Errorf("载荷 entry = %v，期望缺省 incident", got["entry"])
	}
	if got["host"] != "localhost" {
		t.Errorf("载荷 host = %v，期望缺省 localhost", got["host"])
	}
	if got["expert_slug"] != "io-analysis" {
		t.Errorf("载荷 expert_slug = %v，期望 io-analysis", got["expert_slug"])
	}
	if got["input"] != "看看磁盘" {
		t.Errorf("载荷 input = %v，期望原样透传", got["input"])
	}
	if gotAuth != "Bearer tk" {
		t.Errorf("请求未带 Bearer 头，实际 %q", gotAuth)
	}
}

func TestHTTPHostCreateSessionMissingSessionIDIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"data\":{}}"))
	}))
	defer srv.Close()

	h := &httpHost{opts: Options{BaseURL: srv.URL}, client: srv.Client()}
	if _, err := h.CreateSession(context.Background(), gkacp.SessionRequest{Input: "x"}); err == nil {
		t.Error("响应缺 session_id 时应报错（不得返回空 id 静默继续）")
	}
}

func TestHTTPHostPostAndGetSurfaceServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	defer srv.Close()

	h := &httpHost{opts: Options{BaseURL: srv.URL}, client: srv.Client()}
	if err := h.postJSON(context.Background(), "/api/v1/sessions", map[string]any{}, nil); err == nil {
		t.Error("POST 5xx 应报错")
	} else if !strings.Contains(err.Error(), "500") {
		t.Errorf("POST 错误 = %v，期望含状态码 500", err)
	}
	var out map[string]any
	if err := h.getJSON(context.Background(), "/api/v1/sessions/x", &out); err == nil {
		t.Error("GET 5xx 应报错")
	} else if !strings.Contains(err.Error(), "500") {
		t.Errorf("GET 错误 = %v，期望含状态码 500", err)
	}
}
