package runner

// 执行进程浮层·runner 半区全链（真 ReAct 循环）：脚本模型首轮调 todo_plan、次轮收敛
// 为合规报告，OnTodos 应收到替换后全量清单——装配接线（assemble→工具→回调）的集成
// 证明。事件发布半区（scheduler s.pub → bq_event 落库+SSE 广播）为既有单源出口
// （OnContext 同管道），本测试不重复覆盖。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func TestRunOnTodosFiresThroughReact(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemTodoStore()
	r := NewRunner(reg, nil, llm.NewStaticRouter(&scriptedCallModel{
		toolName: "todo_plan",
		toolArgs: `{"todos":[{"content":"采集内存证据","status":"done"},{"content":"定论根因","status":"in_progress"}]}`,
		inner:    llm.NewMockChatModel(),
	})).WithTodoStore(store)

	var got [][]Todo
	report, rerr := r.Run(context.Background(), RunRequest{
		AgentSlug:   "specialists/io-analysis",
		SessionID:   "s-react-todo",
		Instruction: "先维护任务清单，再给出结论。",
		OnTodos:     func(todos []Todo) { got = append(got, todos) },
	})
	if rerr != nil {
		t.Fatalf("ReAct 应收敛: %v", rerr)
	}
	if report == nil {
		t.Fatal("应产出报告")
	}
	if len(got) != 1 {
		t.Fatalf("todo_plan 生效应恰一次回调: %d", len(got))
	}
	if len(got[0]) != 2 || got[0][0].Content != "采集内存证据" || got[0][0].Status != "done" {
		t.Fatalf("回调清单不符: %+v", got[0])
	}
	// 清单同时落 store（下一轮 todo_reminder 注入的数据源）。
	if g := store.Get("s-react-todo"); len(g) != 2 || g[1].Status != "in_progress" {
		t.Fatalf("store 终态不符: %+v", g)
	}
}
