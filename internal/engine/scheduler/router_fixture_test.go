package scheduler_test

// 根包侧测试夹具：意图路由器构造（夹具复制，理由同 router_stub_test.go）。
//
// 意图包迁出后，intent_test.go 里的 testRouter 随之迁走；根包侧引用方
// （generalist_test.go）无法 import 对方的 _test.go，故复制一份。
// 复制的是**夹具**（怎么造路由器），不是被测行为。
import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// testRouter 用仓内真实路由表构造意图路由器（nil 模型 = 确定性路径，可重放）。
func testRouter(t *testing.T) *intent.IntentRouter {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	r, err := intent.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}
