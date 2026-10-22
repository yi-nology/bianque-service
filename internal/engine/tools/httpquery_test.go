package tools

// http_query 单测（批次一百八十六）：假 Lookup + httptest 实弹——钉路径形态（必须 /
// 开头）、目标钉死（Lookup 给什么 base_url 就打哪，path 只追加）、鉴权器应用、非 2xx
// 照实回传、截断、出站守卫拒绝、lookup 未装配。凭证解密/类型判定在组合根闭包，本包
// 不依赖 credentials（engine policy 红线）——那半截由 run.go 装配与凭证侧单测覆盖。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
)

func runQuery(t *testing.T, lookup Lookup, guard URLGuard, args HTTPQueryArgs) httpQueryResult {
	t.Helper()
	tl, err := NewHTTPQuery(lookup, guard)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tl.InvokableRun(context.Background(), mustJSON(t, args))
	if err != nil {
		t.Fatal(err)
	}
	var res httpQueryResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("出参非 JSON: %v\n%s", err, raw)
	}
	return res
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHTTPQueryEndToEnd(t *testing.T) {
	gotPath, gotAuth, gotQuery := "", "", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotQuery = r.URL.Path, r.Header.Get("PRIVATE-TOKEN"), r.URL.Query().Get("search")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("PRIVATE-TOKEN") != "tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"projects":[1,2,3]}`))
	}))
	defer srv.Close()

	lookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{Label: "gitlab-prod", BaseURL: srv.URL, Auth: func(r *http.Request) {
			r.Header.Set("PRIVATE-TOKEN", "tok-1")
		}}, nil
	}
	res := runQuery(t, lookup, egress.Probe, HTTPQueryArgs{Credential: "gitlab-prod", Path: "/api/v4/projects", Query: map[string]string{"search": "demo"}})
	if !res.OK || res.Status != http.StatusOK || gotPath != "/api/v4/projects" || gotAuth != "tok-1" || gotQuery != "demo" {
		t.Fatalf("查询异常: %+v path=%s auth=%q q=%q", res, gotPath, gotAuth, gotQuery)
	}
	if !strings.Contains(res.Body, "projects") || res.ContentType == "" {
		t.Fatalf("响应体/类型缺失: %+v", res)
	}

	// 凭据坏 → 401 照实回传（ok=false + body 带语义，专家可判读）
	badLookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{Label: "gitlab-prod", BaseURL: srv.URL, Auth: func(r *http.Request) {
			r.Header.Set("PRIVATE-TOKEN", "wrong")
		}}, nil
	}
	res2 := runQuery(t, badLookup, egress.Probe, HTTPQueryArgs{Credential: "gitlab-prod", Path: "/api/v4/projects"})
	if res2.OK || res2.Status != http.StatusUnauthorized || !strings.Contains(res2.Body, "401") {
		t.Fatalf("401 应照实回传: %+v", res2)
	}
}

func TestHTTPQueryGuardrails(t *testing.T) {
	lookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{Label: "x", BaseURL: "http://rearly.invalid"}, nil
	}
	// path 形态
	for _, bad := range []string{"", "api/v4/x", "https://evil.example.com/x"} {
		res := runQuery(t, lookup, egress.Probe, HTTPQueryArgs{Credential: "x", Path: bad})
		if res.OK || !strings.Contains(res.Error, "/ 开头") {
			t.Fatalf("path=%q 应拒: %+v", bad, res)
		}
	}
	// lookup 失败（实例不存在/禁用语义在组合根）
	failLookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{}, fmt.Errorf("凭证实例 %q 不存在或未启用", "ghost")
	}
	res := runQuery(t, failLookup, egress.Probe, HTTPQueryArgs{Credential: "ghost", Path: "/x"})
	if res.OK || !strings.Contains(res.Error, "不存在或未启用") {
		t.Fatalf("lookup 错误应透传: %+v", res)
	}
	// 出站守卫
	res = runQuery(t, lookup, egress.UserDriven, HTTPQueryArgs{Credential: "x", Path: "/x"})
	if res.OK || !strings.Contains(res.Error, "出站守卫") {
		t.Fatalf("守卫拒绝应透传: %+v", res)
	}
	// 未装配
	res = runQuery(t, nil, egress.Probe, HTTPQueryArgs{Credential: "x", Path: "/x"})
	if res.OK || !strings.Contains(res.Error, "未装配") {
		t.Fatalf("nil lookup 应报未装配: %+v", res)
	}
}

// 截断：body 超 64KB 截断并置 truncated。
func TestHTTPQueryTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 80<<10)))
	}))
	defer srv.Close()
	lookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{Label: "big", BaseURL: srv.URL}, nil
	}
	res := runQuery(t, lookup, egress.Probe, HTTPQueryArgs{Credential: "big", Path: "/big"})
	if res.OK && (!res.Truncated || len(res.Body) != httpQueryBodyLimit) {
		t.Fatalf("应截断至 64KB: truncated=%v len=%d", res.Truncated, len(res.Body))
	}
}

// 容错查询参数（批次二百二十六追加一，实弹 sess-1008-pz499je8）：LLM 把 per_page 写成
// JSON number、simple 写成 bool——标准 map[string]string unmarshal 硬失败炸整轮
// 工具调用；coerce 后应正常出请求，非标量值丢键不炸。原始 JSON 直灌 InvokableRun
// （模拟 LLM 真实载荷形态，不过 Go 结构体字面量）。
func TestHTTPQueryTolerantQueryArgs(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	lookup := func(context.Context, string) (HTTPQueryTarget, error) {
		return HTTPQueryTarget{Label: "om-gitlab", BaseURL: srv.URL}, nil
	}
	tl, err := NewHTTPQuery(lookup, egress.Probe)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"credential":"om-gitlab","path":"/api/v4/projects/1516/pipelines","query":{"per_page":20,"simple":true,"search":"demo","page":2,"weird":[1,2],"obj":{"a":1},"nothing":null}}`
	out, rerr := tl.InvokableRun(context.Background(), raw)
	if rerr != nil {
		t.Fatalf("数值/布尔 query 不应炸工具调用: %v", rerr)
	}
	var res httpQueryResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("出参非 JSON: %v\n%s", err, out)
	}
	if !res.OK {
		t.Fatalf("应成功: %+v", res)
	}
	for k, want := range map[string]string{"per_page": "20", "simple": "true", "search": "demo", "page": "2"} {
		if got := gotQuery.Get(k); got != want {
			t.Fatalf("query %s 应 coerce 为 %q，实得 %q", k, want, got)
		}
	}
	for _, k := range []string{"weird", "obj", "nothing"} {
		if got := gotQuery.Get(k); got != "" {
			t.Fatalf("非标量值 %s 应丢键，实得 %q", k, got)
		}
	}
}
