package search

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
)

func searxngJSON(results string) string {
	return `{"query":"test","results":[` + results + `]}`
}

func TestSearxngSearchParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(searxngJSON(`{"title":"Kubernetes 概念","url":"https://k8s.io","content":"容器编排"},` +
			`{"title":"缺 content","url":"https://x.example"},` +
			`{"title":"","url":"https://skip.example","content":"无标题应跳过"},` +
			`{"title":"LVM 指南","url":"https://lvm.example","content":"逻辑卷"}`)))
	}))
	defer srv.Close()
	s := NewSearxng(srv.URL, time.Second, WithTestFixture())
	got, err := s.Search(context.Background(), "什么是容器编排", 2)
	if err != nil {
		t.Fatalf("检索不应失败: %v", err)
	}
	if len(got) != 2 || got[0].Title != "Kubernetes 概念" || got[0].URL != "https://k8s.io" {
		t.Fatalf("结果不符: %+v", got)
	}
}

func TestSearxngSearchEmptyAndErrors(t *testing.T) {
	// 空结果：空切片 + nil error（调用方按"无命中"处理，不降级报错）
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	got, err := NewSearxng(srv.URL, time.Second, WithTestFixture()).Search(context.Background(), "q", 5)
	if err != nil || len(got) != 0 {
		t.Fatalf("空结果应 nil error，得到: %v %+v", err, got)
	}

	// 非 JSON（实例未开 format=json 时 SearXNG 返回 HTML）
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>search page</html>"))
	}))
	defer srv2.Close()
	if _, err := NewSearxng(srv2.URL, time.Second, WithTestFixture()).Search(context.Background(), "q", 5); err == nil {
		t.Fatal("HTML 响应应报错（提示检查 format=json）")
	}

	// HTTP 500
	srv3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv3.Close()
	if _, err := NewSearxng(srv3.URL, time.Second, WithTestFixture()).Search(context.Background(), "q", 5); err == nil {
		t.Fatal("HTTP 500 应报错")
	}

	// 空 query 拒绝
	if _, err := NewSearxng(srv.URL, time.Second, WithTestFixture()).Search(context.Background(), "  ", 5); err == nil {
		t.Fatal("空 query 应报错")
	}
}

func TestSearxngAsTool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("format") != "json" {
			t.Errorf("必须请求 format=json，得到: %s", r.FormValue("format"))
		}
		_, _ = w.Write([]byte(searxngJSON(`{"title":"条目A","url":"https://a.example","content":"要点A"}`)))
	}))
	defer srv.Close()
	s := NewSearxng(srv.URL, time.Second, WithTestFixture())
	inv, ok := s.AsTool().(tool.InvokableTool)
	if !ok {
		t.Fatal("AsTool 应返回 InvokableTool")
	}
	out, err := inv.InvokableRun(context.Background(), `{"query":"测试"}`)
	if err != nil {
		t.Fatalf("工具调用不应失败: %v", err)
	}
	if !strings.Contains(out, "条目A") || !strings.Contains(out, "https://a.example") {
		t.Fatalf("工具输出应含标题与 URL: %s", out)
	}
}
