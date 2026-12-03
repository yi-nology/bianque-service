// 路由角色 slug 的奇偶判据（方案 §5.4）。
//
// 为什么需要这组用例：`contract.TargetGeneralist` 是与 `agents.RoutingGeneralistSlug`
// **同值的第二个字面量**——AGENTS.md 的纪律是「slug 单源在 internal/agents，消费方
// 禁自持字面量副本」，而这里的历史形态正是副本。一次性改掉它要动 intent 路由表与
// 多处 switch，属独立批次；本用例先让「两份值漂移」变成**编译后立刻红**的事实，
// 而不是等某个路由静默失配。
package contract

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestRoutingSlugParity(t *testing.T) {
	if TargetGeneralist != agents.RoutingGeneralistSlug {
		t.Fatalf("TargetGeneralist=%q 与 agents.RoutingGeneralistSlug=%q 漂移（slug 单源在 internal/agents）",
			TargetGeneralist, agents.RoutingGeneralistSlug)
	}
}

func TestIsRoutingSlugShape(t *testing.T) {
	if !agents.IsRoutingSlug(agents.RoutingGeneralistSlug) {
		t.Fatal("主会话应是路由角色")
	}
	if !agents.IsRoutingSlug(agents.RoutingSchedulerSlug) {
		t.Fatal("编排器应是路由角色")
	}
	// 空 slug 是「没声明身份」，不是「路由角色」——把不知道当成是，闸会全仓随机生效。
	if agents.IsRoutingSlug("") {
		t.Fatal("空 slug 不应被判为路由角色")
	}
	// 专家/子任务不是路由角色：本闸唯一作用域判据就是这个，误判即误拦正常采集。
	for _, slug := range []string{"specialists/io-analysis", "platform/explore", "workflow/fault-diagnosis"} {
		if agents.IsRoutingSlug(slug) {
			t.Fatalf("%q 不应被判为路由角色", slug)
		}
	}
	if got := len(agents.RoutingSlugList()); got != 2 {
		t.Fatalf("路由角色清单长度=%d want 2（新增须同时评估闸的作用域）", got)
	}
}
