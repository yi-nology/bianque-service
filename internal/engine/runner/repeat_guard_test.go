package runner

// 循环卫生守卫单测（批次二百八十八，对标 dsh repeat-tool-reminder）：档位命中/
// 档间静默/参数序无关规范化/换参重新计数/排除清单/非法 JSON 回退/错误结果同提醒。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// errFakeTool 恒失败工具（同参重复失败=最典型循环，提醒必须同样到位）。
type errFakeTool struct{ out string }

func (f errFakeTool) Info(_ context.Context) (*schema.ToolInfo, error) { return nil, nil }
func (f errFakeTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return f.out, errors.New("boom")
}

func TestRepeatGuardThresholdCadence(t *testing.T) {
	st := newRepeatState()
	g := WithRepeatGuard(st, "get_logs", fakeTool{out: "same"}).(tool.InvokableTool)
	ctx := context.Background()
	const args = `{"path":"/var/log/messages","tail":200}`

	for i := 1; i <= 8; i++ {
		out, _ := g.InvokableRun(ctx, args)
		reminded := strings.Contains(out, "重复调用提醒")
		want := i == 3 || i == 5 || i == 8
		if reminded != want {
			t.Fatalf("第 %d 次提醒=%v，期望 %v: %q", i, reminded, want, out)
		}
		if want && !strings.Contains(out, "same") {
			t.Fatalf("提醒是追加不是替换（第 %d 次原文丢失）: %q", i, out)
		}
	}
	// 档位之后（9+）不再提醒（提醒自身也占上下文）。
	out, _ := g.InvokableRun(ctx, args)
	if strings.Contains(out, "重复调用提醒") {
		t.Fatal("第 9 次不应再提醒")
	}
}

func TestRepeatGuardArgNormalization(t *testing.T) {
	st := newRepeatState()
	g := WithRepeatGuard(st, "prom_query", fakeTool{out: "v"}).(tool.InvokableTool)
	ctx := context.Background()

	// 属性序无关：{"a":1,"b":2} 与 {"b":2,"a":1} 是同键。
	for i := 0; i < 2; i++ {
		if out, _ := g.InvokableRun(ctx, `{"a":1,"b":2}`); strings.Contains(out, "重复调用提醒") {
			t.Fatal("前 2 次不应提醒")
		}
	}
	out, _ := g.InvokableRun(ctx, `{"b":2,"a":1}`)
	if !strings.Contains(out, "第 3 次") {
		t.Fatalf("属性序不同应算同一键（第 3 次提醒）: %q", out)
	}
	// 数组序敏感：[1,2] 与 [2,1] 是不同键。
	for i := 0; i < 2; i++ {
		out, _ = g.InvokableRun(ctx, `{"q":[1,2]}`)
		if strings.Contains(out, "重复调用提醒") {
			t.Fatal("新键前 2 次不应提醒")
		}
	}
	out, _ = g.InvokableRun(ctx, `{"q":[2,1]}`)
	if strings.Contains(out, "重复调用提醒") {
		t.Fatalf("数组序不同应算不同键: %q", out)
	}
	// 非法 JSON 参数：按原文回退，字面相同仍计数。
	for i := 0; i < 3; i++ {
		out, _ = g.InvokableRun(ctx, `not-json`)
		if i < 2 && strings.Contains(out, "重复调用提醒") {
			t.Fatal("非法 JSON 前 2 次不应提醒")
		}
		if i == 2 && !strings.Contains(out, "重复调用提醒") {
			t.Fatal("非法 JSON 字面相同第 3 次应提醒")
		}
	}
}

func TestRepeatGuardExcludeAndErrorPath(t *testing.T) {
	st := newRepeatState()
	// 排除清单：todo 族原样返回（不装饰）。
	f := fakeTool{out: "t"}
	if _, ok := WithRepeatGuard(st, "todo_plan", f).(repeatGuardTool); ok {
		t.Fatal("todo_plan 不应被装饰")
	}
	// 错误结果同样提醒（同参重复失败是最典型循环）。
	g := WithRepeatGuard(st, "run_readonly_command", errFakeTool{out: "partial"}).(tool.InvokableTool)
	ctx := context.Background()
	var lastOut string
	var lastErr error
	for i := 0; i < 3; i++ {
		lastOut, lastErr = g.InvokableRun(ctx, `{"cmd":"systemctl status x"}`)
	}
	if lastErr == nil {
		t.Fatal("错误应透传")
	}
	if !strings.Contains(lastOut, "重复调用提醒") {
		t.Fatalf("失败结果第 3 次也应提醒: %q", lastOut)
	}
}

// 环节隔离：不同 Run 的状态互不串数（每次 Run 新建 state）。
func TestRepeatStateIsolation(t *testing.T) {
	g1 := WithRepeatGuard(newRepeatState(), "x", fakeTool{out: "a"}).(tool.InvokableTool)
	g2 := WithRepeatGuard(newRepeatState(), "x", fakeTool{out: "a"}).(tool.InvokableTool)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		g1.InvokableRun(ctx, `{}`)
	}
	out, _ := g2.InvokableRun(ctx, `{}`)
	if strings.Contains(out, "重复调用提醒") {
		t.Fatal("独立状态不应被另一 Run 的计数污染")
	}
}
