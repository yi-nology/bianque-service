package leadercheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFixture 把一段 Go 源码写到临时文件，返回路径。
func writeFixture(t *testing.T, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bg.go")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatalf("写夹具失败: %v", err)
	}
	return p
}

// TestCheckFileMissingScope 漏声明即红——这是本门禁的主牙齿。
func TestCheckFileMissingScope(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	app.GoBackground("x", func(ctx context.Context) {})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("漏声明应报 1 条，实得 %d 条: %v", len(v), v)
	}
	if !strings.Contains(v[0], "未声明作用域") || !strings.Contains(v[0], `"x"`) {
		t.Fatalf("违例文案应指明循环名与「未声明作用域」，得: %v", v[0])
	}
}

// TestCheckFileLeaderWithoutGuard 声明全局却没套门 = 多副本重复跑。
func TestCheckFileLeaderWithoutGuard(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	// scope:leader — 全局作业
	app.GoBackground("x", func(ctx context.Context) {
		sweep(ctx)
	})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("应有 1 条违例，实得 %d: %v", len(v), v)
	}
	if !strings.Contains(v[0], "没有 IsLeader") {
		t.Fatalf("违例应点明缺守卫，得: %v", v[0])
	}
}

// TestCheckFileReplicaWithGuard 给每副本作业套门 = 制造空洞，同样要红。
func TestCheckFileReplicaWithGuard(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:replica — 每副本作业
	app.GoBackground("x", func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
		sweep(ctx)
	})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("应有 1 条违例，实得 %d: %v", len(v), v)
	}
	if !strings.Contains(v[0], "制造空洞") {
		t.Fatalf("违例应点明「多余的门会制造空洞」，得: %v", v[0])
	}
}

// TestCheckFileCompliant 合规的三种形态都不报。
func TestCheckFileCompliant(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:leader — 全局作业
	app.GoBackground("a", func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
		sweep(ctx)
	})
	// scope:replica — 每副本作业
	app.GoBackground("b", func(ctx context.Context) {
		beat(ctx)
	})
	// scope:mixed — 混合作业
	app.GoBackground("c", func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
		sweep(ctx)
	})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 0 {
		t.Fatalf("合规形态不应报，实得: %v", v)
	}
}

// TestCheckFileReplicaNonInline 每副本作业允许用方法值（函数体不在注册处）。
func TestCheckFileReplicaNonInline(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	// scope:replica — 每副本作业
	app.GoBackground("x", d.watch)
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 0 {
		t.Fatalf("replica 方法值不应报，实得: %v", v)
	}
}

// TestCheckFileLeaderNonInline leader 声明但函数体不在注册处 ⇒ 无法校验 ⇒ 红。
//
// 这条防的是「把判据降级成没人看它红」：函数体不在眼前，门禁根本看不到守卫。
func TestCheckFileLeaderNonInline(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	// scope:leader — 全局作业
	app.GoBackground("x", d.sweep)
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("应有 1 条违例，实得 %d: %v", len(v), v)
	}
	if !strings.Contains(v[0], "无法校验守卫") {
		t.Fatalf("违例应点明「无法校验守卫」，得: %v", v[0])
	}
}

// TestCheckFileIllegalScope 非法声明值（自造/拼错）要单独报，不能混同「未声明」。
func TestCheckFileIllegalScope(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	// scope:global — 自造值
	app.GoBackground("x", func(ctx context.Context) {})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("应有 1 条违例，实得 %d: %v", len(v), v)
	}
	if !strings.Contains(v[0], "非法") {
		t.Fatalf("违例应点明「非法」，得: %v", v[0])
	}
}

// TestCheckFileTakesLastScopeMarker 同一注释块里有多个 scope 标记时取**最后一个**
// （声明行紧邻注册处；相邻注释会被解析器合并成一组）。
func TestCheckFileTakesLastScopeMarker(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:leader — 上一个注册的声明残留
	// scope:replica — 本注册自己的声明
	app.GoBackground("x", func(ctx context.Context) {
		beat(ctx)
	})
}
`)
	regs, err := ParseFile(p)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(regs) != 1 {
		t.Fatalf("应解析出 1 个注册，实得 %d", len(regs))
	}
	if regs[0].Scope != ScopeReplica {
		t.Fatalf("应取最后一个标记 %q，实得 %q", ScopeReplica, regs[0].Scope)
	}
}

// TestCheckFileGuardInClosure 守卫落在**被调用的局部闭包**里也要认。
//
// 这是真实结构（knowledge-flywheel）：门控落在**操作级**——全局那半套门在被调用的
// `sweep` 闭包里，注册处的内联体只把闭包传给出资方。
// 只看注册处内联体会**看不穿** ⇒ 真守卫被误判成「缺守卫」（**假红**），
// 而门禁一旦假红，团队就会开始绕它——比没有门禁更坏。
func TestCheckFileGuardInClosure(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:mixed — 事件半边每副本；兜底扫描半边全局
	sweep := func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
		sweepAll(ctx)
	}
	app.GoBackground("x", func(ctx context.Context) {
		consume(sweep)
	})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 0 {
		t.Fatalf("闭包里的守卫应被识别（不该报「缺守卫」），实得: %v", v)
	}
}

// TestCheckFileGuardInClosureMissing 闭包在、守卫不在 ⇒ 仍要红（闭包路径不得放行）。
func TestCheckFileGuardInClosureMissing(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, cpGate any) {
	// scope:mixed — 声明全局但闭包里没有守卫
	sweep := func(ctx context.Context) {
		sweepAll(ctx)
	}
	app.GoBackground("x", func(ctx context.Context) {
		consume(sweep)
	})
}
`)
	v, err := CheckFile(p)
	if err != nil {
		t.Fatalf("判定失败: %v", err)
	}
	if len(v) != 1 {
		t.Fatalf("闭包路径的缺守卫应报 1 条，实得 %d: %v", len(v), v)
	}
	if !strings.Contains(v[0], "没有 IsLeader") {
		t.Fatalf("违例应点明缺守卫，得: %v", v[0])
	}
}

// TestParseFileCollectsAllRegistrations 注册面要能收全（漏收 = 门禁失明）。
func TestParseFileCollectsAllRegistrations(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any) {
	// scope:replica — a
	app.GoBackground("a", func(ctx context.Context) {})
	// scope:leader — b
	app.GoBackground("b", func(ctx context.Context) {
		if !cpGate.IsLeader(ctx) {
			return
		}
	})
	// scope:replica — c
	app.GoBackground("c", d.watch)
}
`)
	regs, err := ParseFile(p)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(regs) != 3 {
		t.Fatalf("应解析出 3 个注册，实得 %d: %+v", len(regs), regs)
	}
	want := map[string]string{"a": ScopeReplica, "b": ScopeLeader, "c": ScopeReplica}
	for _, r := range regs {
		if want[r.Name] != r.Scope {
			t.Fatalf("循环 %q 的作用域应 %q，实得 %q", r.Name, want[r.Name], r.Scope)
		}
	}
	if !regs[1].HasLeaderGuard {
		t.Fatalf("循环 b 应识别到 IsLeader 守卫")
	}
	if regs[2].Inline {
		t.Fatalf("循环 c 是方法值，Inline 应为 false")
	}
}

// TestParseFileIgnoresOtherCalls 非 GoBackground 的调用不该被当成后台循环。
func TestParseFileIgnoresOtherCalls(t *testing.T) {
	p := writeFixture(t, `package main

func start(app any, other any) {
	other.GoBackground("not-ours", func(ctx context.Context) {})
	other.Something("x")
}
`)
	regs, err := ParseFile(p)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(regs) != 1 || regs[0].Name != "not-ours" {
		t.Fatalf("只应收 GoBackground 注册，实得 %+v", regs)
	}
}
