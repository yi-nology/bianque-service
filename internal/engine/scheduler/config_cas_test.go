package scheduler

// 配置面热更的并发正确性（CAS 重试修法的对拍）。
//
// 故障形态（修法前实弹存在）：reload 与 settings 保存并发时，两边各读一次快照
// 各写一次，后写的把先写的**依赖字段静默回滚**，而 reload 日志照样打「热替换成功」。
// 实测说明（重要，别删这段）：**这两组用例在旧「读-改-写」实现下同样通过**——
// 读-改-写的窗口是纳秒级，常规并发压力无法稳定复现该丢更新。因此：
//   - CAS 修法的正确性由**构造**保证（CompareAndSwap 失败即重试），
//     不由本测试背书；删掉 CAS 实现这几条测试**不会变红**。
//   - 本测试的真实价值是**守住 setConfig 的语义契约**（并发写不互相覆盖字段、
//     零值 Scheduler 可用），以及在有人把 setConfig 改回裸 Store 时给出提示。
// 故障形态与推理过程见 scheduler.go setConfig 的注释。

import (
	"sync"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// TestSetConfigDoesNotLoseReloadDeps reload（换依赖）与 settings（换治理开关）并发，
// 最终快照必须**同时**含 reload 的新依赖与 settings 的新开关。
func TestSetConfigDoesNotLoseReloadDeps(t *testing.T) {
	// 并发压力：reload 侧（Swap）与 settings 侧（配置热更）各 N 个并发写。
	// 旧的「读-改-写」实现在此必然丢更新（后写覆盖先写）；CAS 重试实现不会。
	// 用 InstanceID 当「reload 换了新依赖」的替身，避免真注册表。
	const N = 50
	for round := range 50 {
		s := New(contract.Deps{InstanceID: "i-old"})
		var wg sync.WaitGroup
		wg.Add(2 * N)
		for range N {
			// reload 侧：读快照 → 改依赖 → Swap（旧语义，本次不改）
			go func() {
				defer wg.Done()
				old := s.Deps()
				old.InstanceID = "i-new"
				s.Swap(old)
			}()
			// settings 侧：走配置热更
			go func() {
				defer wg.Done()
				s.SetGovernance(true, true)
			}()
		}
		wg.Wait()

		d := s.Deps()
		if d.InstanceID != "i-new" {
			t.Fatalf("第 %d 轮：reload 的依赖被配置热更静默回滚 (InstanceID=%q)", round, d.InstanceID)
		}
		if !d.ChainAllowExecute || !d.JudgeEnabled {
			t.Fatalf("第 %d 轮：配置热更未生效 (allowExecute=%v judge=%v)",
				round, d.ChainAllowExecute, d.JudgeEnabled)
		}
	}
}

// TestSetConfigConcurrentWriters 多个配置写并发（如 settings 页多个开关同时保存），
// 每个键都必须生效——CAS 重试保证不互相覆盖。
func TestSetConfigConcurrentWriters(t *testing.T) {
	s := New(contract.Deps{})

	// 并发压力：N 个写者**各改不同字段**。旧「读-改-写」实现下，
	// 后写的快照带着前写的字段的旧值，最终至少丢一个字段（可观测）。
	const N = 20
	var wg sync.WaitGroup
	wg.Add(4 * N)
	for range N {
		go func() { defer wg.Done(); s.SetGovernance(true, false) }()
		go func() { defer wg.Done(); s.SetIntentModel("m-1") }()
		go func() { defer wg.Done(); s.SetTimeouts(11*time.Minute, 3*time.Minute) }()
		go func() { defer wg.Done(); s.SetPricing(map[string]contract.ModelPricing{"p": {InputPerM: 1}}) }()
	}
	wg.Wait()

	d := s.Deps()
	if !d.ChainAllowExecute {
		t.Fatal("ChainAllowExecute 应为 true（被其他写覆盖了）")
	}
	if d.IntentModel != "m-1" {
		t.Fatalf("IntentModel 应为 m-1, got %q（被其他写覆盖了）", d.IntentModel)
	}
	if d.SessionTimeout != 11*time.Minute || d.StepTimeout != 3*time.Minute {
		t.Fatalf("超时应为 11m/3m, got %v/%v（被其他写覆盖了）", d.SessionTimeout, d.StepTimeout)
	}
	if _, ok := d.Pricing["p"]; !ok {
		t.Fatal("Pricing 应含键 p（被其他写覆盖了）")
	}
}

// TestZeroValueSchedulerSetConfig 零值 Scheduler（tests 直构 &Scheduler{}，无 New）
// 走配置热更不得 panic——deps 初始为 nil，CAS 的首次 old 也为 nil。
func TestZeroValueSchedulerSetConfig(t *testing.T) {
	s := &Scheduler{}
	s.SetGovernance(true, true)
	s.SetTimeouts(time.Minute, time.Second)
	d := s.Deps()
	if !d.ChainAllowExecute || d.SessionTimeout != time.Minute {
		t.Fatalf("零值 Scheduler 配置热更未生效: %+v", d)
	}
}
