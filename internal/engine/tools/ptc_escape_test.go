// ptc_escape_test.go —— PTC 判定归属的两条**成对**判据：放行 / 拒绝。
//
// # 这组用例证明的是什么
//
// 「逃逸口只在审计门在场时开」不是一句纪律，是一条**强制**：审计门缺席时，
// 程序里的 host.<tool>() 直达宿主工具——披露、审计、权限一个都不经过，
// 而调用方拿到的还是一个正常的执行结果（没有任何信号说这次没被审）。
//
// 故判据必须成对：
//
//   - 标记在场 ⇒ 放行（程序跑通、绑定真的被调到了）；
//   - 标记缺席 ⇒ 内核 fail-closed 拒绝（ErrorKind=unmanaged），且**一次绑定都没调**。
//
// 只有「放行」那条的话，一个「永远开逃逸口」的实现照样全过——而那正是
// 「逃逸口退化成默认路径」的形态（原内核规则 harness-ptc-unmanaged-escape 盯的
// 也是这个：逃逸口若能随手开，它就从「显式声明」退化成「默认路径」；该规则
// 随 ptc 上抛 oagentkit/tools 拆除后，宿主 policy 本地规则 host-ptc-unmanaged-
// escape 接管同一治理意图）。
package tools

import (
	"context"
	"testing"

	"github.com/oagentkit/tools/ptc"
)

// TestPTCEscapeHatchOpensOnlyWhenAudited 逃逸口**只在审计门在场时**开。
func TestPTCEscapeHatchOpensOnlyWhenAudited(t *testing.T) {
	env := ptc.RunEnv{Table: []ptc.ToolTableEntry{
		{Name: "echo", Run: func(_ context.Context, args string) (string, error) { return "E:" + args, nil }},
	}}
	program := `const a = await host.echo("1"); return a`

	// 缺席标记 ⇒ 内核按「有绑定无判定环」拒绝执行（fail-closed）。
	m := runProgRaw(t, ptc.WithEnv(context.Background(), env), program)
	if m["ok"] != false {
		t.Fatalf("审计门缺席时不得放行未受管执行: %v", m)
	}
	if m["error_kind"] != ptc.ErrorKindUnmanaged {
		t.Fatalf("拒绝分类必须是 unmanaged（内核的 fail-closed 分类）: %v", m)
	}
	if m["calls"] != float64(0) {
		t.Fatalf("被拒的程序一次绑定都不该调过: %v", m)
	}

	// 标记在场 ⇒ 放行，且绑定真的被调到了。
	m = runProg(t, ptc.WithEnv(context.Background(), env), program)
	if m["ok"] != true {
		t.Fatalf("审计门在场时必须放行: %v", m)
	}
	if m["calls"] != float64(1) {
		t.Fatalf("绑定调用计数不符: %v", m)
	}
}
