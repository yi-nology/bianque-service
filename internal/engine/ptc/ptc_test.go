// PTC 执行器单测（批三百零五）：完成值 JSON 契约/失败是结果字段不是异常/三预算闸/
// 归并黄金形态（N 次绑定→小结果，程序把大输出「洗」小的账目在 CallLog 不缺）/
// JS 子集边界（对象参数序列化、标识符净化）。
package ptc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// echo 绑定：回显参数（记账形态断言用）。
func echo(name string) Binding {
	return Binding{Name: name, Call: func(_ context.Context, args string) (string, error) {
		return "OUT<" + args + ">", nil
	}}
}

func failing(name, msg string) Binding {
	return Binding{Name: name, Call: func(_ context.Context, _ string) (string, error) {
		return "", errors.New(msg)
	}}
}

func TestRunReturnContract(t *testing.T) {
	ctx := context.Background()
	// return 值=JSON 可序列化；undefined→null
	r := Run(ctx, `return 42`, nil, Options{})
	if !r.OK || r.Value != "42" {
		t.Fatalf("数字 return 不符: %+v", r)
	}
	r = Run(ctx, `return {a: 1, b: "x"}`, nil, Options{})
	if !r.OK || r.Value != `{"a":1,"b":"x"}` {
		t.Fatalf("对象 return 序列化不符: %+v", r)
	}
	r = Run(ctx, ``, nil, Options{})
	if !r.OK || r.Value != "null" {
		t.Fatalf("无 return 应为 null: %+v", r)
	}
	// 顶层 await 可用（async IIFE）
	r = Run(ctx, `const v = await host.echo("x"); return v`, []Binding{echo("echo")}, Options{})
	if !r.OK || r.Value != `"OUT<x>"` {
		t.Fatalf("await 绑定返回不符: %+v", r)
	}
}

// 多指标归并黄金形态（golden 对拍的微形）：5 次采集只回一个小结果——原始输出不过
// 模型面，CallLog 账目不缺（程序「洗」小结果的审计面）。
func TestRunAggregationGolden(t *testing.T) {
	var calls int
	big := Binding{Name: "metrics", Call: func(_ context.Context, args string) (string, error) {
		calls++
		return strings.Repeat("M", 4096) + args, nil // 大原始输出
	}}
	prog := `
let max = 0;
for (let i = 0; i < 5; i++) {
  const out = await host.metrics('{"host":"h' + i + '"}');
  const n = out.length;
  if (n > max) max = n;
}
return { hosts: 5, maxLen: max };`
	r := Run(context.Background(), prog, []Binding{big}, Options{})
	wantLen := 4096 + len(`{"host":"h0"}`) // big 绑定=4096 M + 参数原文
	if !r.OK || r.Value != fmt.Sprintf(`{"hosts":5,"maxLen":%d}`, wantLen) {
		t.Fatalf("归并结果不符: %+v", r)
	}
	if calls != 5 || r.Calls != 5 || len(r.CallLog) != 5 {
		t.Fatalf("调用账目不符: calls=%d r=%+v", calls, r)
	}
	if r.Bytes != 5*wantLen {
		t.Fatalf("字节账目不符: %d", r.Bytes)
	}
}

// 失败是结果字段不是异常：JS 抛错/绑定失败/拒绝——恒 Result 不 panic。
func TestRunFailureIsField(t *testing.T) {
	ctx := context.Background()
	r := Run(ctx, `throw new Error("boom")`, nil, Options{})
	if r.OK || r.ErrorKind != "runtime" || !strings.Contains(r.Error, "boom") {
		t.Fatalf("JS 抛错应落字段: %+v", r)
	}
	// 绑定失败可被程序捕获（try/catch 纪律）
	r = Run(ctx, `try { await host.bad("x"); return "caught"; } catch (e) { return "caught:" + String(e).slice(0, 6); }`,
		[]Binding{failing("bad", "kaboom")}, Options{})
	if !r.OK || !strings.Contains(r.Value, "caught") {
		t.Fatalf("绑定失败应可捕获: %+v", r)
	}
	// 未捕获=拒绝落字段
	r = Run(ctx, `await host.bad("x")`, []Binding{failing("bad", "kaboom")}, Options{})
	if r.OK || r.ErrorKind != "runtime" || !strings.Contains(r.Error, "kaboom") {
		t.Fatalf("未捕获绑定失败应落字段: %+v", r)
	}
}

// 三预算闸：调用次数/输出字节/墙钟 deadline 到点中断=结果字段（kind 精确）。
func TestRunBudgets(t *testing.T) {
	ctx := context.Background()
	r := Run(ctx, `for (let i = 0; i < 10; i++) await host.echo(String(i)); return "done"`,
		[]Binding{echo("echo")}, Options{MaxCalls: 3})
	if r.OK || r.ErrorKind != "budget_calls" {
		t.Fatalf("调用超限应 budget_calls: %+v", r)
	}

	r = Run(ctx, `await host.echo("0123456789"); return "done"`,
		[]Binding{echo("echo")}, Options{MaxBytes: 5})
	if r.OK || r.ErrorKind != "budget_bytes" {
		t.Fatalf("字节超限应 budget_bytes: %+v", r)
	}

	r = Run(ctx, `while (true) {}`, nil, Options{Timeout: 100 * time.Millisecond})
	if r.OK || r.ErrorKind != "deadline" {
		t.Fatalf("失控循环应 deadline 中断: %+v", r)
	}
}

// 永不落定的 await：VM 无定时器——如实判 pending 不挂死。
func TestRunPendingPromise(t *testing.T) {
	r := Run(context.Background(), `await new Promise(function(){}); return 1`, nil, Options{Timeout: 2 * time.Second})
	if r.OK || r.ErrorKind != "pending" {
		t.Fatalf("永不落定应 pending: %+v", r)
	}
}

// return 值不可 JSON 序列化=bad_result（契约「必须 JSON 可序列化」的显形）。
func TestRunBadResult(t *testing.T) {
	r := Run(context.Background(), `return function(){}`, nil, Options{})
	if r.OK || r.ErrorKind != "bad_result" {
		t.Fatalf("函数 return 应 bad_result: %+v", r)
	}
}

// 对象参数序列化+标识符净化：host.x({cmd:..}) 与 host["a-b"] 形态都能通。
func TestRunBindingArgsAndNames(t *testing.T) {
	var got string
	b := Binding{Name: "get-logs.host1", Call: func(_ context.Context, args string) (string, error) {
		got = args
		return "ok", nil
	}}
	r := Run(context.Background(), `await host.get_logs_host1({cmd: "uptime", n: 3}); return "x"`, []Binding{b}, Options{})
	if !r.OK {
		t.Fatalf("对象参数/净化名应可调: %+v", r)
	}
	if got != `{"cmd":"uptime","n":3}` && got != `{"n":3,"cmd":"uptime"}` {
		t.Fatalf("对象参数序列化不符: %q", got)
	}
}

func TestJsIdent(t *testing.T) {
	cases := map[string]string{
		"read_spill":     "read_spill",
		"get-logs.host1": "get_logs_host1",
		"9lives":         "_9lives",
		"-x-":            "x_",
		"":               "",
	}
	for in, want := range cases {
		if got := jsIdent(in); got != want {
			t.Fatalf("jsIdent(%q)=%q want %q", in, got, want)
		}
	}
}
