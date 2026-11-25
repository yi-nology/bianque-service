package leadercheck

import (
	"os"
	"path/filepath"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/repolayout"
)

// repoRoot 向上找仓根（含 go.mod 的目录）。后台循环文件位置由 repolayout 单源定位
// （仓根 background.go 或 cmd/bianque/background.go，批 680 布局迁移），此处不再写死。
//
// 背景：仓根是 package main，而**仓根的测试不进 `make check`**
// （cover-gate 只跑 `go test ./internal/...`；race 目标虽跑 `./...`，
// 但本机 CGO_ENABLED=0 下 race 跑不了）⇒ 门禁若放仓根，本机**永不执行**。
// 故本门禁放在 internal/tooling/ 下（cover-gate 覆盖）。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录失败: %v", err)
	}
	for i := 0; i < 8; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, berr := repolayout.BackgroundGo(dir); berr == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("找不到仓根（向上 8 层内既无 go.mod 与 background.go/cmd/bianque/background.go 可定位）——门禁无法定位被检文件")
	return ""
}

// TestBackgroundScopeDeclared 仓级门禁：background.go 的每个后台循环都必须显式声明作用域，
// 且**声明与代码一致**。
//
// 这道门禁存在的理由（台账 §4.6 P1-b）：
//   - leader 门（批次三百六十）落地后**没有任何回归保护**——新增后台循环忘记套门
//     ⇒ 多副本重复跑全局作业（重复清扫 / 重复外发 / **重复烧 LLM 钱**），静默复发；
//   - 反向失败同样有害：给每副本作业套门 ⇒ 非 leader 副本的 SSE 收不到他副本事件、
//     其编排的会话永不归档——**门本身制造空洞**（docs/CONTROL_PLANE_LEADER.md）。
//     两种失败都「看起来正常」，只有门禁能拦。
//
// 判据细则见 internal/tooling/leadercheck/leadercheck.go 的包注释。
func TestBackgroundScopeDeclared(t *testing.T) {
	root := repoRoot(t)
	v, err := CheckRepoRoot(root)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	for _, s := range v {
		t.Errorf("%s", s)
	}
}

// TestBackgroundScopeGateHasTeeth 门禁**自己**得有牙齿：
// 拿一份「漏声明 / 声明与代码不符」的样例跑一遍，确认能被抓住。
//
// 为什么要有这条：门禁自己恒绿（判据面失明）与没有门禁是同一种失败，
// 而这种失败在真出事之前**看不出来**。本条把门禁的判据面钉住。
func TestBackgroundScopeGateHasTeeth(t *testing.T) {
	// 反例一：漏声明。
	p1 := writeFixture(t, `package main

func start(app any) {
	app.GoBackground("x", func(ctx context.Context) {})
}
`)
	if v, _ := CheckFile(p1); len(v) == 0 {
		t.Fatal("反例一（漏声明）应被抓住——门禁无牙齿则等于没有门禁")
	}
	// 反例二：声明 leader 却没套门。
	p2 := writeFixture(t, `package main

func start(app any) {
	// scope:leader — 全局
	app.GoBackground("x", func(ctx context.Context) { sweep(ctx) })
}
`)
	if v, _ := CheckFile(p2); len(v) == 0 {
		t.Fatal("反例二（leader 无守卫）应被抓住")
	}
	// 反例三：声明 replica 却套了门。
	p3 := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:replica — 每副本
	app.GoBackground("x", func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
	})
}
`)
	if v, _ := CheckFile(p3); len(v) == 0 {
		t.Fatal("反例三（replica 多余守卫）应被抓住")
	}
}
