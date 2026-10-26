package bianque

// SDK 单测（批次四百四十九）：对一份 httptest 假服务端验契约——
// 请求路径/方法/请求体、响应解析、SSE 帧与游标、错误体转 error。
//
// 为什么要有这层用例：SDK 是**给别的程序用的**，它的形状错了不会在本仓任何门禁里
// 露出来（仓内没人调它）⇒ 只有对着契约钉住，才不会变成「文档看着对、接上去 404」。
//
// ⚠ 契约漂移的钉法：本测试**不复用** extapi 的线上类型（sdk 不得 import 仓内
// 包——它要给外部程序用，拖平台进去就等于拖半个扁鹊进宿主二进制）⇒ 契约靠
// 「同一份 JSON 字段名」对齐，漂了就红。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newFake(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var paths []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/workflows", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"workflows":[{"slug":"workflow/custom/t","name":"测试链","enabled":true,"source":"custom"}]}`))
	})
	mux.HandleFunc("POST /v1/runs", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		paths = append(paths, fmt.Sprintf("body=%v", body))
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"run_id":"sess-1","workflow":"workflow/custom/t","status":"created"}`))
	})
	mux.HandleFunc("GET /v1/runs/sess-1", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"run_id":"sess-1","status":"succeeded","report":"结论"}`))
	})
	mux.HandleFunc("GET /v1/runs/sess-1/report", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		_, _ = w.Write([]byte(`{"run_id":"sess-1","status":"succeeded","report":"全文结论"}`))
	})
	mux.HandleFunc("POST /v1/runs/sess-1/questions", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		paths = append(paths, fmt.Sprintf("body=%v", body))
		_, _ = w.Write([]byte(`{"run_id":"sess-1","question":"再问","answer":"答复","status":"succeeded"}`))
	})
	mux.HandleFunc("GET /v1/runs/sess-1/events", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("id: 7\nevent: text_delta\ndata: {\"type\":\"text_delta\",\"text\":\"片段\"}\n\n"))
		_, _ = w.Write([]byte("id: 8\nevent: turn_ended\ndata: {\"type\":\"turn_ended\",\"status\":\"succeeded\"}\n\n"))
		if fl != nil {
			fl.Flush()
		}
	})
	mux.HandleFunc("GET /v1/boom", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"炸了"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &paths
}

func TestClientWorkflows(t *testing.T) {
	srv, paths := newFake(t)
	c := New(srv.URL, "tok")
	ws, err := c.Workflows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ws) != 1 || ws[0].Slug != "workflow/custom/t" || !ws[0].Enabled {
		t.Fatalf("工作流解析不对: %+v", ws)
	}
	if (*paths)[0] != "GET /v1/workflows" {
		t.Fatalf("路径不对: %v", *paths)
	}
}

func TestClientRun(t *testing.T) {
	srv, paths := newFake(t)
	c := New(srv.URL, "tok")
	run, err := c.Run(context.Background(), "workflow/custom/t",
		RunOptions{Input: "看下内存", Cluster: "106"})
	if err != nil {
		t.Fatal(err)
	}
	if run.RunID != "sess-1" || run.Status != "created" {
		t.Fatalf("运行解析不对: %+v", run)
	}
	// 工作流标识必须**原样**出现在请求体里（slug 含斜杠，不能进路径段）。
	joined := strings.Join(*paths, "|")
	if !strings.Contains(joined, "workflow:workflow/custom/t") {
		t.Fatalf("请求体应带 workflow: %s", joined)
	}
	if !strings.Contains(joined, "cluster:106") {
		t.Fatalf("请求体应带 cluster: %s", joined)
	}
}

func TestClientRunValidates(t *testing.T) {
	srv, _ := newFake(t)
	c := New(srv.URL, "tok")
	if _, err := c.Run(context.Background(), "", RunOptions{Input: "x"}); err == nil {
		t.Fatal("空工作流标识应报错")
	}
	if _, err := c.Run(context.Background(), "s", RunOptions{Input: " "}); err == nil {
		t.Fatal("空输入应报错")
	}
	if _, err := c.Run(context.Background(), "s", RunOptions{Input: "x", Host: "h", Cluster: "c"}); err == nil {
		t.Fatal("host+cluster 同传应报错")
	}
}

func TestClientGetAndReport(t *testing.T) {
	srv, _ := newFake(t)
	c := New(srv.URL, "tok")
	run, err := c.Get(context.Background(), "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if !run.Terminal() || run.Report != "结论" {
		t.Fatalf("运行快照不对: %+v", run)
	}
	rep, err := c.Report(context.Background(), "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if rep != "全文结论" {
		t.Fatalf("报告应取全文，得 %q", rep)
	}
}

func TestClientAsk(t *testing.T) {
	srv, paths := newFake(t)
	c := New(srv.URL, "tok")
	ans, err := c.Ask(context.Background(), "sess-1", "哪个进程最吃内存？", AskOptions{Wait: true})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Answer != "答复" || ans.Status != "succeeded" {
		t.Fatalf("答复解析不对: %+v", ans)
	}
	joined := strings.Join(*paths, "|")
	if !strings.Contains(joined, "question:哪个进程最吃内存？") {
		t.Fatalf("请求体应带 question: %s", joined)
	}
	if !strings.Contains(joined, "wait:true") {
		t.Fatalf("请求体应带 wait: %s", joined)
	}
}

func TestClientEvents(t *testing.T) {
	srv, paths := newFake(t)
	c := New(srv.URL, "tok")
	ch, err := c.Events(context.Background(), "sess-1", 5)
	if err != nil {
		t.Fatal(err)
	}
	var got []Event
	for ev := range ch {
		got = append(got, ev)
	}
	if len(got) != 2 {
		t.Fatalf("应收到两帧，得 %d（%+v）", len(got), got)
	}
	if got[0].Type != "text_delta" || got[0].Text != "片段" || got[0].ID != 7 {
		t.Fatalf("首帧解析不对: %+v", got[0])
	}
	if got[1].Type != "turn_ended" || got[1].Status != "succeeded" || got[1].ID != 8 {
		t.Fatalf("末帧解析不对: %+v", got[1])
	}
	if !strings.Contains(strings.Join(*paths, "|"), "after=5") {
		t.Fatalf("事件流应带游标 after: %v", *paths)
	}
}

func TestClientAPIError(t *testing.T) {
	srv, _ := newFake(t)
	c := New(srv.URL, "tok")
	// 借 404 路径探错误体（假服务端给 boom 400 语义：error 体转 error）。
	err := c.do(context.Background(), http.MethodGet, "/v1/boom", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "炸了") {
		t.Fatalf("错误体应转 error，得 %v", err)
	}
}

func TestClientWaitTimeout(t *testing.T) {
	// 永不终态的运行：Wait 应在超时后返回错误（而不是无限挂）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"run_id":"sess-1","status":"running"}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "tok")
	_, err := c.Wait(context.Background(), "sess-1", WaitOptions{Timeout: 300 * time.Millisecond, Interval: 50 * time.Millisecond})
	if err == nil {
		t.Fatal("超时应报错")
	}
}
