package flow

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
)

// TestLLMStepPublishesViaConstructors 钉住「steps_llm.go 的 LLM 事件已改走构造器」。
//
// 为什么需要它：载荷是 map[string]any，编译器对键面一无所知——把 Pub(...) 改回
// 裸 map 字面量照样编译、照样跑，只有前端类型面静默失配。两半判据合起来才成立：
//
//  1. 这 7 类事件的常量名不得再出现在本文件——出现即意味着有人绕开构造器重拼载荷；
//  2. 六个构造器必须都在用——只做第 1 半会允许「整段删掉发布」这种「更干净」的退化。
//
// 为什么不做全量集合相等：P1 只迁 7 类，其余事件（attempt_retried / todo_updated …）
// 仍是裸载荷字面量。集合相等会在每次新增（合法的）未类型化事件时变红——那是把
// 「P1 的进度」误钉成「永久的全域不变量」。禁止集只列已迁的这几类。
func TestLLMStepPublishesViaConstructors(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "steps_llm.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 steps_llm.go: %v", err)
	}

	forbidden := map[string]bool{
		"EventReasoning":      true, // reasoning  → events.Reasoning
		"EventAgentText":      true, // text       → events.Text
		"EventReasoningDelta": true, // reasoning_delta → events.ReasoningDelta
		"EventTextDelta":      true, // text_delta → events.TextDelta
		"EventToolCall":       true, // tool_call  → events.ToolCall
		"EventToolResult":     true, // tool_result → events.ToolResult
	}
	used := map[string]bool{}
	var violations []string

	ast.Inspect(f, func(n ast.Node) bool {
		se, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := se.X.(*ast.Ident)
		if !ok {
			return true
		}
		switch id.Name {
		case "eventbus":
			if forbidden[se.Sel.Name] {
				violations = append(violations, "eventbus."+se.Sel.Name)
			}
		case "events":
			used[se.Sel.Name] = true
		}
		return true
	})

	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("以下事件仍以裸载荷发布（应改走 events 构造器 + PubEvent）：\n  %s",
			strings.Join(violations, "\n  "))
	}

	for _, want := range []string{"Reasoning", "Text", "ReasoningDelta", "TextDelta", "ToolCall", "ToolResult"} {
		if !used[want] {
			t.Fatalf("构造器 events.%s 未被使用——发布点可能被删或有分支漏迁", want)
		}
	}
}
