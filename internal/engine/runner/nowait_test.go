// 路由角色阻塞等待闸的判据（方案 §5.4）。
//
// 判据面三向：①**形态**（哪些参数/文本算阻塞等待，边界值两侧都要钉）；
// ②**作用域**（只拦路由角色，专家与被派子任务零影响）；③**拒绝形态**
// （是文本观察而不是 error，且内层工具一次都没被调用——「拒绝」必须真的是拒绝，
// 不能「先执行再报告」）。
package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// jargs 构造工具参数 JSON（用编译期的 map 而不是手写转义字符串：
// 手写转义是本仓反复踩的坑，而这里要测的是判定而不是 JSON 语法）。
func jargs(t *testing.T, kv map[string]any) string {
	t.Helper()
	b, err := json.Marshal(kv)
	if err != nil {
		t.Fatalf("参数序列化失败: %v", err)
	}
	return string(b)
}

func TestDetectNoWaitSleep(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want bool
		val  string
	}{
		{"方案判据原文 sleep 60", map[string]any{"command": "sleep 60"}, true, "sleep 60"},
		{"命令链里的 sleep", map[string]any{"command": "systemctl restart x; sleep 60; systemctl status x"}, true, "sleep 60"},
		{"分钟单位", map[string]any{"command": "sleep 1m"}, true, "sleep 1m"},
		{"循环里的 sleep", map[string]any{"script": "for i in 1 2 3; do sleep 10; done"}, true, "sleep 10"},
		{"多个 sleep 取最长", map[string]any{"command": "sleep 2; svc up; sleep 30"}, true, "sleep 30"},
		{"亚秒节流放行", map[string]any{"command": "sleep 0.5"}, false, ""},
		{"亚秒带单位放行", map[string]any{"command": "sleep 0.5s"}, false, ""},
		{"阈值边界 1s 命中", map[string]any{"command": "sleep 1"}, true, "sleep 1"},
		{"同名前缀不是 sleep 命令", map[string]any{"command": "my_sleep 60"}, false, ""},
		{"sleeping 不是 sleep 命令", map[string]any{"command": "sleeping 60"}, false, ""},
		{"无关参数里的 sleep 文本不算", map[string]any{"description": "sleep 60"}, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hit, ok := detectNoWait(jargs(t, c.args), noWaitLimits{})
			if ok != c.want {
				t.Fatalf("命中=%v want %v（hit=%+v）", ok, c.want, hit)
			}
			if ok && hit.Value != c.val {
				t.Fatalf("人话值=%q want %q", hit.Value, c.val)
			}
			if ok && hit.Kind != "sleep" {
				t.Fatalf("kind=%q want sleep", hit.Kind)
			}
		})
	}
}

func TestDetectNoWaitTimeoutBoundary(t *testing.T) {
	// 边界两侧都钉：30 放行（默认值本身就是 30）、31 命中。
	// 只钉一侧时「阈值改成 0」这种变异会照样绿。
	if _, ok := detectNoWait(jargs(t, map[string]any{"timeout": 30}), noWaitLimits{}); ok {
		t.Fatal("timeout=30 不应命中（阈值为 >30）")
	}
	hit, ok := detectNoWait(jargs(t, map[string]any{"timeout": 31}), noWaitLimits{})
	if !ok || hit.Kind != "timeout" || hit.Value != "timeout=31s" {
		t.Fatalf("timeout=31 应命中 timeout 轴: %+v/%v", hit, ok)
	}
	// 字符串数字（模型常把数字写成字符串）
	if _, ok := detectNoWait(jargs(t, map[string]any{"timeout": "300"}), noWaitLimits{}); !ok {
		t.Fatal("字符串 timeout=300 应命中")
	}
	// 无关数字参数不得误命中
	if _, ok := detectNoWait(jargs(t, map[string]any{"limit": 1000}), noWaitLimits{}); ok {
		t.Fatal("limit=1000 不是等待参数，不应命中")
	}
}

func TestDetectNoWaitWaitAxis(t *testing.T) {
	// 方案要求的「>5s 的 job 等待」：按参数名判（本仓今日无此类工具，判定核先就位）。
	if _, ok := detectNoWait(jargs(t, map[string]any{"wait": 5}), noWaitLimits{}); ok {
		t.Fatal("wait=5 不应命中（阈值为 >5）")
	}
	if hit, ok := detectNoWait(jargs(t, map[string]any{"wait": 10}), noWaitLimits{}); !ok || hit.Kind != "wait" {
		t.Fatalf("wait=10 应命中 wait 轴: %+v/%v", hit, ok)
	}
	if _, ok := detectNoWait(jargs(t, map[string]any{"wait_ms": 5000}), noWaitLimits{}); ok {
		t.Fatal("wait_ms=5000 不应命中（阈值 >5000）")
	}
	if hit, ok := detectNoWait(jargs(t, map[string]any{"wait_ms": 6000}), noWaitLimits{}); !ok || hit.Value != "wait_ms=6000ms" {
		t.Fatalf("wait_ms=6000 应命中 wait 轴: %+v/%v", hit, ok)
	}
}

func TestDetectNoWaitIgnoresUnparsable(t *testing.T) {
	// 参数不可解析/为空 ⇒ 放行：那个调用本来就会被工具自己报参数错误，
	// 闸再拒一次会把「参数写错了」伪装成「被平台拦了」。
	for _, s := range []string{"", "   ", "not json", "[1,2,3]"} {
		if _, ok := detectNoWait(s, noWaitLimits{}); ok {
			t.Fatalf("不可解析参数 %q 不应命中", s)
		}
	}
}

// fakeRecordTool 记录调用次数的工具假体（判据要证明「拒绝」没穿透到内层）。
type fakeRecordTool struct {
	name  string
	calls int
}

func (f *fakeRecordTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name}, nil
}

func (f *fakeRecordTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	f.calls++
	return "执行了", nil
}

func TestNoWaitGuardBlocksRoutingRole(t *testing.T) {
	inner := &fakeRecordTool{name: "shell_execute"}
	var gotTool, gotKind, gotParam, gotValue string
	emits := 0
	r := NewRunner(nil, nil, nil).WithNoWaitGuard(func(_ RunRequest, toolName, kind, param, value string) {
		emits++
		gotTool, gotKind, gotParam, gotValue = toolName, kind, param, value
	})
	tools := r.finishTools(RunRequest{AgentSlug: agents.RoutingGeneralistSlug},
		[]tool.BaseTool{inner})
	if len(tools) != 1 {
		t.Fatalf("工具数=%d want 1", len(tools))
	}
	it, ok := tools[0].(tool.InvokableTool)
	if !ok {
		t.Fatal("装饰后不再是 InvokableTool")
	}
	out, err := it.InvokableRun(context.Background(), jargs(t, map[string]any{"command": "sleep 60", "timeout": 30}))
	if err != nil {
		t.Fatalf("拒绝应走文本观察而不是 error: %v", err)
	}
	if inner.calls != 0 {
		t.Fatalf("内层工具被调用 %d 次——拒绝必须真的不执行", inner.calls)
	}
	if !strings.Contains(out, "被拒") || !strings.Contains(out, "sleep 60") {
		t.Fatalf("拒绝文案缺关键信息: %q", out)
	}
	if emits != 1 || gotTool != "shell_execute" || gotKind != "sleep" || gotParam != "command" || gotValue != "sleep 60" {
		t.Fatalf("留痕不符: emits=%d tool=%s kind=%s param=%s value=%s",
			emits, gotTool, gotKind, gotParam, gotValue)
	}
}

func TestNoWaitGuardPassesNonRoutingRole(t *testing.T) {
	// 专家角色在同一命令上必须放行并真执行：本闸唯一作用域判据是 slug。
	for _, slug := range []string{"specialists/io-analysis", ""} {
		inner := &fakeRecordTool{name: "shell_execute"}
		r := NewRunner(nil, nil, nil).WithNoWaitGuard(func(RunRequest, string, string, string, string) {
			t.Fatalf("非路由角色(%q)不应留痕", slug)
		})
		tools := r.finishTools(RunRequest{AgentSlug: slug}, []tool.BaseTool{inner})
		it := tools[0].(tool.InvokableTool)
		out, err := it.InvokableRun(context.Background(), jargs(t, map[string]any{"command": "sleep 60"}))
		if err != nil || out != "执行了" {
			t.Fatalf("slug=%q 应放行: out=%q err=%v", slug, out, err)
		}
		if inner.calls != 1 {
			t.Fatalf("slug=%q 内层调用=%d want 1", slug, inner.calls)
		}
	}
}

func TestNoWaitGuardPassesAllowedArgs(t *testing.T) {
	// 等价向：路由角色调同一工具但参数不构成阻塞等待 ⇒ 放行且不留痕。
	inner := &fakeRecordTool{name: "shell_execute"}
	r := NewRunner(nil, nil, nil).WithNoWaitGuard(func(RunRequest, string, string, string, string) {
		t.Fatal("未命中阻塞等待时不应留痕")
	})
	tools := r.finishTools(RunRequest{AgentSlug: agents.RoutingSchedulerSlug}, []tool.BaseTool{inner})
	it := tools[0].(tool.InvokableTool)
	if out, err := it.InvokableRun(context.Background(), jargs(t, map[string]any{"command": "uptime", "timeout": 20})); err != nil || out != "执行了" {
		t.Fatalf("短命令应放行: out=%q err=%v", out, err)
	}
	if inner.calls != 1 {
		t.Fatalf("内层调用=%d want 1", inner.calls)
	}
}

func TestNoWaitGuardWithoutEmitterStillBlocks(t *testing.T) {
	// 未注入留痕回调时闸照样生效：留痕是观测面，不是闸的开关。
	inner := &fakeRecordTool{name: "shell_execute"}
	r := NewRunner(nil, nil, nil)
	tools := r.finishTools(RunRequest{AgentSlug: agents.RoutingGeneralistSlug}, []tool.BaseTool{inner})
	it := tools[0].(tool.InvokableTool)
	out, err := it.InvokableRun(context.Background(), jargs(t, map[string]any{"timeout": 120}))
	if err != nil || !strings.Contains(out, "被拒") {
		t.Fatalf("应拒绝: out=%q err=%v", out, err)
	}
	if inner.calls != 0 {
		t.Fatalf("内层调用=%d want 0", inner.calls)
	}
}
