package intent_test

// 专家粘性会话路由测试（spec 2026-09-13-expert-pinned-session §2）：
// 粘性直派 / 出域改派 / 硬规则与 P0 不被粘性吞掉 / 停用降级。
// 真实 seed 路由表（testRouter，确定性模式）；层序断言用决策树 trace。

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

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

// 出域改派：绑定 security-assistant 后输入命中巡检复合词（rune≥4 显式点名）→ 粘性
// 失效，全量链派 system-patrol。批次三百三十八后出域判据须为 rune≥4 复合词——
// 2 字「巡检」不再具出域权（短泛词守卫），故输入用「健康巡检」。
func TestClassifyPinnedExitDomain(t *testing.T) {
	r := testRouter(t)
	d := r.ClassifyPinned(context.Background(), "帮我做一次健康巡检", "specialists/security-assistant")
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

// 短泛词守卫（批次三百三十八，sess-1013-8bz5hmr7 实弹回归钉）：钉专家后诊断追问里的
// 2 字泛词（根因/为什么——workflow/rootcause-analysis 路由词）不得打掉粘性；同款输入的
// rune≥4 复合词（根因分析）保留出域权。泛词劫持第四形态：粘性层。
func TestClassifyPinnedShortGenericKeepsPin(t *testing.T) {
	r := testRouter(t)
	// 夹具钉专家：实弹 slug 是 imports/obs-insight-analyst（批六百六十一 obs-insight 包退役
	// 删除后不在册），换同构在册的 imports/om-gitlab-ci-analyst（见 followup_test.go 同款说明）。
	pinned := "imports/om-gitlab-ci-analyst"
	// 短泛词「根因」「为什么」在场：钉专家保留，粘性直派。
	d := r.ClassifyPinned(context.Background(),
		"这个服务最近响应有点慢，帮我看看为什么，尽量定位根因", pinned)
	if d.Target != pinned || d.Source != "pinned" {
		t.Fatalf("短泛词不得打出域, want pinned 直派 %s, got target=%s source=%s", pinned, d.Target, d.Source)
	}
	guarded := false
	for _, n := range d.Trace {
		if n.Layer == "pinned" && strings.Contains(n.Label, "短泛词守卫") {
			guarded = true
		}
	}
	if !guarded {
		t.Fatalf("守卫触发应落决策树留痕, trace=%+v", d.Trace)
	}
	// rune≥4 复合词「根因分析」：显式点名，出域权保留（粘性失效接全量链）。
	d2 := r.ClassifyPinned(context.Background(), "对这个服务做一次根因分析", pinned)
	if d2.Source == "pinned" && d2.Target == pinned {
		t.Fatalf("复合词「根因分析」应保留出域权, got %+v", d2)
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
	if d.Target != intent.TargetSelf && d.Target != intent.TargetWebSearch {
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

// 包链锚点同语义判定（2026-10-01 修复件）：非 custom 前缀的包声明链 slug 在探针
// 接线后与 custom 链同待遇——概念题逃逸链粘性直派（否则概念追问会重跑整链）；
// 未接线时退回 custom 前缀正则（包链不误判）。
func TestClassifyPinnedPackChainProbe(t *testing.T) {
	r := testRouter(t)
	packSlug := "workflow/k8s-cluster-audit"

	// 接线前（bug 形态存档）：泛粘性层对无路由词输入直派锚点本身——链 slug 被
	// 当普通锚点直派（生产路径中 classifyFor 已先接管，此处仅记录层内语义）。
	pre := r.ClassifyPinned(context.Background(), "继续深入看看", packSlug)
	if pre.Target != packSlug {
		t.Fatalf("泛粘性层应直派锚点本身, got %s", pre.Target)
	}

	// 接线链视图成员：概念题逃逸链直派（落全量路由自答），不再重跑整链。
	r.SetChainProbe(func(slug string) bool { return slug == packSlug })
	d := r.ClassifyPinned(context.Background(), "kubernetes 是什么", packSlug)
	for _, n := range d.Trace {
		if n.Layer == "pinned" && n.Label == "链出域（概念题）" {
			goto escaped
		}
	}
	t.Fatalf("接线后包链概念题应逃逸链直派, trace=%+v", d.Trace)
escaped:
	// 普通追问（无路由词）仍直派链锚点——两层同语义的另一半。
	d2 := r.ClassifyPinned(context.Background(), "继续深入看看", packSlug)
	if d2.Target != packSlug || d2.Source != "pinned" {
		t.Fatalf("普通追问应直派链锚点, got target=%s source=%s", d2.Target, d2.Source)
	}
}
