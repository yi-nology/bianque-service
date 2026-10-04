package runner

// 会话任务清单单测（批次四十八）：全量替换语义 / 状态校验 / 格式化 / 工具调用回路。
// runner 集成路径（ReAct 内真调工具）由既有 mock 套件形态覆盖成本高——工具本体
// InvokableRun 直测即等价（与 ReAct 消费同一入口）。

import (
	"context"
	"strings"
	"testing"
)

func TestTodoStoreReplaceAndGet(t *testing.T) {
	s := NewMemTodoStore()
	if got := s.Get("s1"); len(got) != 0 {
		t.Fatalf("初始应为空: %v", got)
	}
	out := s.Replace("s1", []Todo{
		{Content: "采集内存证据", Status: "done"},
		{Content: "定位根因", Status: "in_progress"},
		{Content: "给出结论", Status: "pending"},
	})
	if len(out) != 3 {
		t.Fatalf("替换应返回全量: %d", len(out))
	}
	got := s.Get("s1")
	if len(got) != 3 || got[0].Content != "采集内存证据" {
		t.Fatalf("跨调用读取应一致: %v", got)
	}
	// 会话隔离
	if got := s.Get("s2"); len(got) != 0 {
		t.Fatalf("其他会话不应有清单: %v", got)
	}
}

func TestTodoWriteToolValidation(t *testing.T) {
	s := NewMemTodoStore()
	w := &todoWriteTool{store: s, sessionID: "s1"}

	// 非法 status
	if _, err := w.InvokableRun(context.Background(),
		`{"todos":[{"content":"x","status":"doing"}]}`); err == nil {
		t.Fatal("非法 status 应报错")
	}
	// 空 content
	if _, err := w.InvokableRun(context.Background(),
		`{"todos":[{"content":"","status":"done"}]}`); err == nil {
		t.Fatal("空 content 应报错")
	}
	// 非法 JSON
	if _, err := w.InvokableRun(context.Background(), `not-json`); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
	// 合法写入
	if out, err := w.InvokableRun(context.Background(),
		`{"todos":[{"content":"采集证据","status":"done"},{"content":"定论根因","status":"in_progress"}]}`); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(out, "已更新") {
		t.Fatalf("写确认文案异常: %q", out)
	}
	if got := s.Get("s1"); len(got) != 2 || got[0].Status != "done" {
		t.Fatalf("清单应落 store: %v", got)
	}
}

func TestTodoWriteOnTodosCallback(t *testing.T) {
	s := NewMemTodoStore()
	var got [][]Todo
	w := &todoWriteTool{store: s, sessionID: "s1", onTodos: func(todos []Todo) {
		got = append(got, todos)
	}}

	// 校验失败不回调——事件面只反映生效的替换。
	if _, err := w.InvokableRun(context.Background(), `{"todos":[{"content":"x","status":"doing"}]}`); err == nil {
		t.Fatal("非法 status 应报错")
	}
	if len(got) != 0 {
		t.Fatalf("校验失败不应回调: %v", got)
	}

	// 生效替换回调全量清单，且与 store 终态一致。
	if _, err := w.InvokableRun(context.Background(),
		`{"todos":[{"content":"采集证据","status":"done"},{"content":"定论根因","status":"pending"}]}`); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0]) != 2 || got[0][0].Status != "done" {
		t.Fatalf("回调应携带替换后全量清单: %v", got)
	}
	if g := s.Get("s1"); len(g) != 2 || g[1].Status != "pending" {
		t.Fatalf("store 终态不符: %v", g)
	}

	// nil 回调安全（存量装配路径零行为漂移）。
	plain := &todoWriteTool{store: s, sessionID: "s1"}
	if _, err := plain.InvokableRun(context.Background(), `{"todos":[{"content":"收尾","status":"pending"}]}`); err != nil {
		t.Fatal(err)
	}
}

func TestTodoReadAndFormat(t *testing.T) {
	s := NewMemTodoStore()
	r := &todoReadTool{store: s, sessionID: "s1"}
	if out, _ := r.InvokableRun(context.Background(), "{}"); out != "任务清单为空" {
		t.Fatalf("空清单文案异常: %q", out)
	}
	s.Replace("s1", []Todo{
		{Content: "采集证据", Status: "done"},
		{Content: "定论根因", Status: "in_progress"},
	})
	out, _ := r.InvokableRun(context.Background(), "{}")
	for _, want := range []string{"☑ 采集证据", "▶ 定论根因"} {
		if !strings.Contains(out, want) {
			t.Fatalf("读取输出缺 %q: %q", want, out)
		}
	}
}

func TestFormatTodosInjection(t *testing.T) {
	// 提醒注入格式：runner.Run 会把它前置到 system——格式里带清单头与勾选状态；
	// 批次一百三十四：三条时点纪律必须随注入下达（治「第二轮模型不调 todo_plan、
	// 浮层挂旧清单」——提醒原是无指令快照，对标 ZCode todo_reminder 只搬注入没搬指令）。
	todos := []Todo{{Content: "采集证据", Status: "done"}, {Content: "定论根因", Status: "pending"}}
	got := FormatTodos(todos)
	if !strings.HasPrefix(got, "【当前任务清单】") || !strings.Contains(got, "☑ 采集证据") || !strings.Contains(got, "□ 定论根因") {
		t.Fatalf("注入格式异常: %q", got)
	}
	for _, want := range []string{"重建清单", "立即标 done", "收口为 done"} {
		if !strings.Contains(got, want) {
			t.Fatalf("提醒缺时点纪律 %q: %q", want, got)
		}
	}
	if FormatTodos(nil) != "" {
		t.Fatal("空清单应返回空串")
	}
}
