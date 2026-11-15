// run_program 工具单测（批三百零五）：绑定面=ctx 缝快照（run_program 自身排除防递归）/
// 失败 JSON 回包不中断（error/error_kind 字段化）/未装配如实回包/账目面 call_log 留痕。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/ptc"
	"github.com/yi-nology/goagent-kernel/toolname"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
)

// runProg 按**生产形态**直调 run_program：打上审计标记（PTC 的未受管逃逸口
// 只在审计门在场时开，见 ptc_escape.go）。
func runProg(t *testing.T, ctx context.Context, program string) map[string]any {
	t.Helper()
	return runProgRaw(t, runner.WithPTCAudited(ctx, true), program)
}

// runProgRaw 不打审计标记的直调：审计门缺席 ⇒ 逃逸口不开 ⇒ 内核 fail-closed 拒绝。
func runProgRaw(t *testing.T, ctx context.Context, program string) map[string]any {
	t.Helper()
	tt, err := NewRunProgram(ptc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tt.InvokableRun(ctx, `{"program":`+runProgJSON(program)+`}`)
	if err != nil {
		t.Fatalf("run_program 应走 JSON 回包不报 error: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("回包须 JSON: %q", out)
	}
	return m
}

func runProgJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestRunProgramEnvelope(t *testing.T) {
	env := ptc.RunEnv{Table: []ptc.ToolTableEntry{
		{Name: "echo", Run: func(_ context.Context, args string) (string, error) { return "E:" + args, nil }},
		{Name: "run_program", Run: func(_ context.Context, _ string) (string, error) { return "递归不该发生", nil }},
	}}
	ctx := ptc.WithEnv(context.Background(), env)

	// 成功：value=归并结果（JSON 反序列化进 value 字段）
	m := runProg(t, ctx, `const a = await host.echo("1"); return { got: a }`)
	if m["ok"] != true || m["value"] == nil {
		t.Fatalf("成功回包不符: %v", m)
	}
	if m["calls"].(float64) != 1 {
		t.Fatalf("调用账目不符: %v", m)
	}

	// 失败是字段：JS 抛错 → ok=false+error_kind，call_log 留痕
	m = runProg(t, ctx, `await host.echo("x"); throw new Error("kaboom")`)
	if m["ok"] != false || m["error_kind"] != "runtime" || !strings.Contains(m["error"].(string), "kaboom") {
		t.Fatalf("失败应字段化: %v", m)
	}
	if m["call_log"] == nil {
		t.Fatalf("失败也应带调用账目: %v", m)
	}

	// 递归防护：绑定表里的 run_program 被排除——host.run_program 未定义
	m = runProg(t, ctx, `return typeof host.run_program`)
	if m["ok"] != true || m["value"] != "undefined" {
		t.Fatalf("run_program 不应自绑: %v", m)
	}
}

func TestRunProgramGuards(t *testing.T) {
	// 未快照（直调/测试）：空绑定面如实回包
	m := runProg(t, context.Background(), `return 1`)
	if m["ok"] != false || !strings.Contains(m["error"].(string), "无可用绑定") {
		t.Fatalf("未装配应如实回包: %v", m)
	}
	// 空 program
	env := ptc.WithEnv(context.Background(), ptc.RunEnv{Table: []ptc.ToolTableEntry{
		{Name: "echo", Run: func(_ context.Context, _ string) (string, error) { return "x", nil }},
	}})
	m = runProg(t, env, `  `)
	if m["ok"] != false || !strings.Contains(m["error"].(string), "缺少 program") {
		t.Fatalf("空 program 应拒: %v", m)
	}
}

// TestRunProgramBindingNameDisclosure 绑定名披露契约（批次五百八十一）。
//
// 背景：ptc 把绑定挂在 host.<toolname.Normalize(工具名)> 上，而 MCP 工具名常含
// `.`/`-` ⇒ 模型若按原名调用会得到「函数不存在」。描述是模型唯一的信息通道，
// 故这里钉三件事：
//  1. 描述确实写出映射规则与实例（漏写 = 模型只能猜）；
//  2. 实例与 kernel toolname.Normalize 的真值一致（规则单源，上游改了这里先红）；
//  3. 端到端：按披露规则命名的绑定**真的能调到**（不是文案自说自话）。
func TestRunProgramBindingNameDisclosure(t *testing.T) {
	tt, err := NewRunProgram(ptc.Options{})
	if err != nil {
		t.Fatal(err)
	}
	info, err := tt.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.Desc, "host.ask_ops_foo") {
		t.Fatalf("描述必须给出映射实例（host.ask_ops_foo），实际: %s", info.Desc)
	}

	// 规则单源：描述里的实例必须等于上游净化真值。
	if got := toolname.Normalize("ask-ops.foo"); got != "ask_ops_foo" {
		t.Fatalf("toolname.Normalize 真值变了（%q）⇒ 描述里的实例已过时，须同步改 runprogram.go", got)
	}

	// 端到端：按披露规则调用（`-`/`.` → `_`）。
	env := ptc.RunEnv{Table: []ptc.ToolTableEntry{
		{Name: "ask-ops.run_readonly_commands", Run: func(_ context.Context, args string) (string, error) {
			return "R:" + args, nil
		}},
	}}
	m := runProg(t, ptc.WithEnv(context.Background(), env),
		`const a = await host.ask_ops_run_readonly_commands("h1"); return { got: a }`)
	if m["ok"] != true {
		t.Fatalf("按披露规则命名的绑定应可调用，实际: %v", m)
	}
}
