// ask_user 工具参数面测试（批次二百五十一）：必填校验/会话归属/结局翻译
// （answered 直传，declined|timeout 带「按假设继续」指令——预算收敛语义在工具面显形）。
package tools

import (
	"context"
	"strings"
	"testing"
)

func TestAskUserToolAnswered(t *testing.T) {
	tl, err := NewAskUser(func(ctx context.Context, sessionID, question, assumption string, options []string) (string, string, error) {
		if sessionID != "sess-x" || question == "" || assumption == "" {
			t.Fatalf("缝参数不符: %s %q %q", sessionID, question, assumption)
		}
		return "B 机", "answered", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tl.InvokableRun(mkMetaCtx("sess-x"), `{"question":"目标是哪个？","assumption":"缺省按 A","options":["A 机","B 机"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"outcome":"answered"`) || !strings.Contains(out, "B 机") {
		t.Fatalf("回答直传不符: %s", out)
	}
	if strings.Contains(out, "instruction") {
		t.Fatalf("answered 不应携带兜底指令: %s", out)
	}
}

func TestAskUserToolFallbacks(t *testing.T) {
	tl, _ := NewAskUser(func(ctx context.Context, sessionID, question, assumption string, options []string) (string, string, error) {
		return "", "timeout", nil
	})
	out, err := tl.InvokableRun(mkMetaCtx("sess-x"), `{"question":"在吗？","assumption":"按无人值守继续"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "timeout") || !strings.Contains(out, "按无人值守继续") || !strings.Contains(out, "instruction") {
		t.Fatalf("超窗应带假设指令: %s", out)
	}
}

func TestAskUserToolValidation(t *testing.T) {
	tl, _ := NewAskUser(func(ctx context.Context, sessionID, question, assumption string, options []string) (string, string, error) {
		t.Fatal("参数校验失败不应触缝")
		return "", "", nil
	})
	cases := []struct {
		c    context.Context
		body string
		want string
	}{
		{context.Background(), `{"question":"q","assumption":"a"}`, "无法归属会话"},
		{mkMetaCtx("sess-x"), `{"question":" ","assumption":"a"}`, "question 不能为空"},
		{mkMetaCtx("sess-x"), `{"question":"q"}`, "assumption 必填"},
	}
	for _, c := range cases {
		out, err := tl.InvokableRun(c.c, c.body)
		if err != nil {
			t.Fatalf("%s: 工具不得硬报错: %v", c.want, err)
		}
		if !strings.Contains(out, c.want) {
			t.Fatalf("应含 %q: %s", c.want, out)
		}
	}
}
