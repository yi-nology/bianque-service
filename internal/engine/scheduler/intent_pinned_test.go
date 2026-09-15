package scheduler_test

// 专家粘性会话路由测试（spec 2026-09-13-expert-pinned-session §2）：
// 粘性直派 / 出域改派 / 硬规则与 P0 不被粘性吞掉 / 停用降级。
// 真实 seed 路由表（testRouter，确定性模式）；层序断言用决策树 trace。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

func hasLayerTrace(d scheduler.Decision, layer string) bool {
	for _, n := range d.Trace {
		if n.Layer == layer {
			return true
		}
	}
	return false
}

// 粘性直派：无任何路由词的追问直接派绑定专家，零选路层（无 llm/keyword/fallback）。
func TestClassifyPinnedDirectDispatch(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "继续深入看看", "specialists/security-assistant")
	if d.Target != "specialists/security-assistant" || d.Source != "pinned" {
		t.Fatalf("want pinned 直派 security-assistant, got target=%s source=%s", d.Target, d.Source)
	}
	last := d.Trace[len(d.Trace)-1]
	if !last.Winner || last.Layer != "pinned" {
		t.Fatalf("pinned 节点应为唯一 winner, got %+v", last)
	}
	for _, l := range []string{"llm", "keyword", "fallback"} {
		for _, n := range d.Trace {
			if n.Layer == l {
				t.Fatalf("直派不应出现选路层 %s, trace=%+v", l, d.Trace)
			}
		}
	}
}

// 出域改派：绑定 security-assistant 后输入命中巡检词 → 粘性失效，全量链派 system-patrol。
func TestClassifyPinnedExitDomain(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "帮我做一次全面巡检", "specialists/security-assistant")
	if d.Target != "workflow/system-patrol" {
		t.Fatalf("出域后应改派 system-patrol, got %s", d.Target)
	}
	pinned := false
	for _, n := range d.Trace {
		if n.Layer == "pinned" {
			pinned = true // 出域节点（hit、非 winner）
		}
	}
	if !pinned {
		t.Fatalf("出域应留 pinned 层痕迹, trace=%+v", d.Trace)
	}
}

// 硬规则先于粘性：绑定巡检后下达处置指令 → keyword-hard 照常命中（粘性不吞硬规则）。
func TestClassifyPinnedHardRuleBeatsPin(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "把占内存最高的进程 kill 掉", "workflow/system-patrol")
	if d.Source != "keyword-hard" {
		t.Fatalf("kill 处置意图应走硬规则, got source=%s target=%s", d.Source, d.Target)
	}
}

// P0 红线先于粘性：绑定巡检后出现安全词 → P0 守门派 security-assistant。
func TestClassifyPinnedP0BeatsPin(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "服务器疑似被入侵了", "workflow/system-patrol")
	if d.Target != "specialists/security-assistant" {
		t.Fatalf("安全词应走 P0 守门派 security, got target=%s", d.Target)
	}
	p0 := false
	for _, n := range d.Trace {
		if n.Layer == "p0" && n.Winner {
			p0 = true
		}
	}
	if !p0 {
		t.Fatalf("P0 节点应为 winner, trace=%+v", d.Trace)
	}
}

// 绑定专家被停用 → 降级全量链（无词命中的输入落自答，不报错）。
func TestClassifyPinnedDisabledFallback(t *testing.T) {
	r := testRouter(t)
	// 仅禁用绑定专家：出域词表对该专家的检查也被禁用视图放行跳过。
	if err := r.SetPlug(agents.NewPlugboard([]string{
		"specialists/security-assistant", "workflow/system-patrol", "workflow/fault-diagnosis",
		"platform/ask-ops", "platform/knowledge-base", "platform/script-assistant",
		"platform/terminal-assistant", "platform/websearch",
		"specialists/memory-analysis", "specialists/io-analysis", "specialists/network-analysis",
	}, map[string]bool{"specialists/security-assistant": true})); err != nil {
		t.Fatalf("SetPlug: %v", err)
	}
	d := r.ClassifyPinned(context.Background(), "继续深入看看", "specialists/security-assistant")
	if d.Target != scheduler.TargetSelf && d.Target != scheduler.TargetWebSearch {
		t.Fatalf("绑定专家停用应降级全量链落自答, got %s", d.Target)
	}
	disabled := false
	for _, n := range d.Trace {
		if n.Layer == "pinned" && !n.Winner {
			disabled = true
		}
	}
	if !disabled {
		t.Fatalf("停用降级应留 pinned 非胜出痕迹, trace=%+v", d.Trace)
	}
}
