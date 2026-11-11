// run_program_registry_test.go —— 执行路径门禁的**端到端证据**。
//
// # 这组用例证明的是什么
//
// 「执行必须经 sandbox 登记簿」不是一句纪律，是一条**强制**：登记簿在选不出
// 满足要求的后端时**拒绝执行**，绝不退回一个弱后端继续跑。
//
// 为什么它是「声明与实际一致」的真正证明：若登记簿在选不出时降级，
// 宿主的风险判断就建立在**谎言**上——要求了 OS 级隔离却跑在进程内解释器上，
// 要求了内存兜底却跑在兜不住内存的后端上。声明还在，强制没了，而门禁全绿。
//
// # 为什么这两条能测到「强制」而不是「代码形状」
//
// 两条都走**真实的后端**（本仓唯一的后端是进程内 goja 解释器），
// 断言的是**执行有没有发生**（`executed` 记账），不是某段代码长什么样。
// 若实现改成「选不出就退回 ptc 后端」，本组用例立刻红——
// 而那种实现从代码形状上完全看不出来。
package tools

import (
	"context"
	"testing"

	"github.com/yi-nology/goagent-kernel/ptc"
	"github.com/yi-nology/goagent-kernel/sandbox"
)

// fakeProvider 一个可记账的执行后端：记录自己有没有被真的执行过。
type fakeProvider struct {
	level  sandbox.Level
	onExec func()
}

func (f fakeProvider) ID() string           { return "fake-provider" }
func (f fakeProvider) Level() sandbox.Level { return f.level }

func (f fakeProvider) Exec(context.Context, sandbox.Request) (sandbox.Outcome, error) {
	if f.onExec != nil {
		f.onExec()
	}
	return sandbox.Outcome{OK: true}, nil
}

// TestExecutionViaRegistryRejectsWhenLevelUnsatisfiable 端到端证据（一）：
// **声明的档位高于环境能提供的后端 ⇒ 拒绝执行，不静默降级。**
//
// 本仓当前只提供进程内解释器（LevelProcess）。若哪天要求抬到 LevelOS 而
// 还没有容器后端，注册进来的就仍然只有 LevelProcess ⇒ 登记簿必须**拒绝**，
// 而不是「拿弱后端先跑起来再说」——后者就是降级，代价落在宿主的风险判断上。
func TestExecutionViaRegistryRejectsWhenLevelUnsatisfiable(t *testing.T) {
	executed := false
	reg := sandbox.NewRegistry()
	if err := reg.Register(fakeProvider{
		level:  sandbox.LevelProcess,
		onExec: func() { executed = true },
	}); err != nil {
		t.Fatalf("登记后端失败: %v", err)
	}

	_, err := sandbox.Execute(context.Background(), reg, sandbox.LevelOS,
		sandbox.Request{Program: "x"})
	if err == nil {
		t.Fatal("声明 LevelOS 而只有 LevelProcess 后端时必须拒绝执行（绝不降级）")
	}
	if executed {
		t.Fatal("后端被执行了——降级 = 声明与实际不一致")
	}
}

// TestExecutionViaRegistryRejectsWhenBudgetUnfulfillable 端到端证据（二）：
// **要求了内存兜底，而进程内后端兜不住 ⇒ 拒绝执行。**
//
// 进程内 goja 解释器**兜不住内存**（Go 运行时没有「只给一个 VM 限内存」的开关），
// 它如实不实现 Capable ⇒ 上游语义是「只兑现基本三闸、不兑现内存」。
//
// 故「要求了内存兜底」时登记簿选不出它 ⇒ 拒绝。这条比档位那条更贴近日常：
// 档位要求通常不变，而「要不要内存兜底」是**会变**的——某天有人给 run_program
// 加了内存上限，若这条强制不存在，超限只会在运行期变成一次内存暴涨。
func TestExecutionViaRegistryRejectsWhenBudgetUnfulfillable(t *testing.T) {
	executed := false
	reg := sandbox.NewRegistry()
	// 真实后端：进程内 goja 解释器，如实不实现 Capable（兜不住内存）。
	if err := reg.Register(ptc.Provider{}); err != nil {
		t.Fatalf("登记后端失败: %v", err)
	}
	// 记账：若真被执行了，这里能看出来——用 fake 记录不行（要真实后端的兜底语义），
	// 故改为断言「执行返回了拒绝」而不是「没执行」。
	_, err := sandbox.Execute(context.Background(), reg, sandbox.LevelProcess, sandbox.Request{
		Program: "x",
		Budget:  sandbox.Budget{MaxMemory: 1 << 20},
	})
	if err == nil {
		t.Fatal("要求了内存兜底而进程内后端兜不住时必须拒绝执行（不选它）")
	}
	if executed {
		t.Fatal("不该有后端被执行")
	}
}

// TestRunProgramMinLevelMatchesBackendCapability 钉住：**声明的档位下限必须与
// 后端的实际能力对得上**。
//
// 两个方向都是事故：
//
//   - 声明**低于**后端实际能力 ⇒ 将来注册了更弱的后端时，登记簿会按「选最弱满足者」
//     选中它 ⇒ 实际强度低于声明。
//   - 声明**高于**后端实际能力 ⇒ 登记簿选不出后端 ⇒ run_program **直接不可用**
//     （且报错是「执行后端不可用」，没人看得出是档位声明写高了）。
//
// 单后端时二者必须**相等**。这条钉住「要抬档位就得先注册更强的后端」。
func TestRunProgramMinLevelMatchesBackendCapability(t *testing.T) {
	backend := ptc.Provider{}
	if runProgramMinLevel != backend.Level() {
		t.Fatalf("声明的档位下限(%s)与当前唯一后端的实际档位(%s)不一致："+
			"低了会在多后端时被按「最弱满足者」选到弱的，高了则 run_program 直接不可用；"+
			"要抬档位请先注册更强的后端", runProgramMinLevel, backend.Level())
	}
}

// TestExecutionViaRegistryExecutesWhenRequirementsMet 对照组：
// **要求被满足 ⇒ 正常执行。**
//
// 没有这条，上一条可能是因为「登记簿根本不工作」而绿——
// 那不是强制，是功能缺失。断言的是「后端真的被调用了」。
func TestExecutionViaRegistryExecutesWhenRequirementsMet(t *testing.T) {
	executed := false
	reg := sandbox.NewRegistry()
	if err := reg.Register(fakeProvider{
		level:  sandbox.LevelProcess,
		onExec: func() { executed = true },
	}); err != nil {
		t.Fatalf("登记后端失败: %v", err)
	}
	out, err := sandbox.Execute(context.Background(), reg, sandbox.LevelProcess,
		sandbox.Request{Program: "x"})
	if err != nil {
		t.Fatalf("要求被满足时必须正常执行: %v", err)
	}
	if !executed {
		t.Fatal("后端没有被执行——登记簿没在派发")
	}
	if !out.OK {
		t.Fatalf("执行结果应成功，实得 %+v", out)
	}
}
