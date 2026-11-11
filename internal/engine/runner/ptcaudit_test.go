// ptcaudit_test.go —— 「PTC 绑定调用逐笔过操作审计门」这条承重事实的证据。
//
// # 为什么要有这条
//
// 本仓不给 PTC 装第二套判定环（invoke.Stage），改走内核的「未受管逃逸口」——
// 前提是「程序内的绑定调用本来就逐笔过审计门」。这条前提一旦不成立，
// 逃逸口就变成「没人管的批量调用面」：程序里的 host.<tool>() 直达宿主工具，
// 披露、审计、权限一个都不经过。
//
// 故用真门禁 + 真装饰链证明它：
//
//  1. 用 runner 自己的 WithAuditGate 装饰一个工具（与 tools_plane.go 的
//     wrapMCPTool 同一入口）；
//  2. 用 runner 自己的 ptcTableFrom 把它放进 PTC 绑定表（与 runner.go 里
//     ptc.WithEnv 同一入口）；
//  3. 经绑定表调用一次 ⇒ 审计门必须**判过**、**留痕**，且被拒时**内层一次没跑**。
//
// 断言的是「执行有没有经过门」（裁决 + 留痕 + 内层未执行），不是某段代码长什么样。
package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"github.com/yi-nology/goagent-kernel/policy"
)

// TestPTCAuditedMarkerRoundTrip ctx 标记的读写契约。
//
// **缺席 = 否**（fail-closed）：读不到标记 ⇒ PTC 不开未受管逃逸口 ⇒ 内核按
// 「有绑定无判定环」拒绝执行。这条是那道守卫的语义底座——标记读不出来时必须当否，
// 不能当默认真（默认真 = 逃逸口退化成默认路径）。
func TestPTCAuditedMarkerRoundTrip(t *testing.T) {
	if PTCAudited(context.Background()) {
		t.Fatal("未打标记时必须读作否（缺席 = fail-closed）")
	}
	if !PTCAudited(WithPTCAudited(context.Background(), true)) {
		t.Fatal("打上标记后必须读作是")
	}
	if PTCAudited(WithPTCAudited(context.Background(), false)) {
		t.Fatal("显式为假必须与缺席同义")
	}
}

// TestPTCBoundCallGoesThroughAuditGate PTC 绑定调用逐笔过审计门。
//
// 变更类工具调用命中审计门的**红线**（mutating_tool_guard）：任何模式下一律拒绝。
// 故断言三件事：门判过（留痕一次）、裁决是 deny、内层工具一次没跑。
func TestPTCBoundCallGoesThroughAuditGate(t *testing.T) {
	inner := &fakeRecordTool{name: "danger_tool"}
	gate := policy.NewGate(nil, nil)
	audited := 0
	var dec policy.Decision
	op := policy.Op{Type: policy.OpToolCall, Mode: policy.ModeAuto,
		Tool: "danger_tool", Mutating: policy.Mutating(true)}
	decorated := WithAuditGate(gate, op, func(_ policy.Op, d policy.Decision) {
		audited++
		dec = d
	}, inner)

	table := ptcTableFrom([]tool.BaseTool{decorated})
	if len(table) != 1 {
		t.Fatalf("绑定表应有一条，got %d", len(table))
	}
	out, err := table[0].Run(context.Background(), "{}")
	if err != nil {
		t.Fatalf("绑定调用不应报错（审计门的拒绝是文本观察）: %v", err)
	}
	if audited != 1 {
		t.Fatalf("审计门必须逐笔留痕，got %d 次", audited)
	}
	if dec.Verdict != policy.VerdictDeny {
		t.Fatalf("变更类工具调用应被审计门红线拒绝，got %s", dec.Verdict)
	}
	if inner.calls != 0 {
		t.Fatalf("被拒的调用不得穿透到内层（内层跑了 %d 次）", inner.calls)
	}
	if !strings.Contains(out, "审计门") {
		t.Fatalf("回包应带审计门的拒绝文案，got %q", out)
	}
}
