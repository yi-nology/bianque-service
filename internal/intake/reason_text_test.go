// 拒绝人话映射（批次五百二十五）：显示层不得漏项，也不得参与判定。
package intake

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
)

// TestRefuseTextCoversEveryReason 映射表必须与枚举同宽——漏一个就是用户看到英文码。
func TestRefuseTextCoversEveryReason(t *testing.T) {
	for _, r := range AllReasons() {
		txt, ok := refuseTexts[r]
		if !ok || strings.TrimSpace(txt) == "" {
			t.Fatalf("原因码 %q 缺少人话映射", r)
		}
		got := RefuseText(admission.Decision{Reason: r})
		if !strings.Contains(got, string(r)) {
			t.Fatalf("回投必须带原码 %q（支持侧 grep 用），got %q", r, got)
		}
		if got == string(r) {
			t.Fatalf("有映射时不得只回码，got %q", got)
		}
	}
	// 反向：枚举新增但映射没跟上时，AllReasons 也得跟上——两者不一致会被
	// 「Decide 真的产出过的码」挡住（下面这条用例）。
}

// TestRefuseTextCoversCodesDecideProduces 用 Decide 的实际产出遍历一遍：
// AllReasons 手写清单可能与 Decide 漂移，而 Decide 的产出才是用户真会看到的。
func TestRefuseTextCoversCodesDecideProduces(t *testing.T) {
	cfg := admission.Config{
		ListedUnaddressed:   admission.Disposition(("maybe")),
		UnlistedAddressed:   admission.Disposition(""),
		UnlistedUnaddressed: admission.Disposition(""),
	}
	inputs := []admission.Input{
		{Scope: admission.ScopeIMGroup, Actor: "u", Allowlisted: true, ScopeTakesAllMessages: true}, // listed_unaddressed（非法配置）
		{Scope: admission.ScopeIMGroup, Actor: "", Addressed: false},                                // 无发送者
		{Scope: admission.ScopeIMGroup, Actor: "bot", IsBot: true, Addressed: true, Allowlisted: true},
		{Scope: admission.ScopeIMGroup, Actor: "u", Addressed: true},       // unlisted_addressed
		{Scope: admission.ScopeIMGroup, Actor: "u"},                        // unlisted_unaddressed
		{Scope: admission.ScopeJiraProject, Actor: "u", Allowlisted: true}, // scope_direct_only
	}
	seen := map[admission.Reason]bool{}
	for _, in := range inputs {
		dec := admission.Decide(in, cfg)
		seen[dec.Reason] = true
		if _, ok := refuseTexts[dec.Reason]; !ok {
			t.Fatalf("Decide 产出了没有映射的原因码 %q", dec.Reason)
		}
	}
	if len(seen) < 6 {
		t.Fatalf("用例覆盖不足：只产出 %d 种原因码，映射表的漏项测不出来", len(seen))
	}
}
