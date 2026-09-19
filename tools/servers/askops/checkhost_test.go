package askops

import (
	"testing"
)

// checkHostFn 默认实现的三分支（Python check_host common.py:142-150 同源）：
// 校验失败 → 校验错误串；本机 → nil；远端 → probeReasonFn（跳板感知）错误串。
func TestCheckHostFnDefault(t *testing.T) {
	// 校验失败：错误串逐字节（0.0.0.0 保留地址，探测前即拒）
	err := checkHostFn("0.0.0.0")
	if err == nil || err.Error() != "host 0.0.0.0 为保留/广播/链路本地地址" {
		t.Fatalf("校验分支: got %v", err)
	}

	// 本机豁免：不探测（probeReasonFn 若被触达会返回 "never" 使断言失败）；
	// host 需可通过 ValidateHost（如 localhost 可解析）
	prevLocal, prevReason := isLocalFn, probeReasonFn
	isLocalFn = func(string) bool { return true }
	probeReasonFn = func(string) string { return "never" }
	t.Cleanup(func() { isLocalFn, probeReasonFn = prevLocal, prevReason })
	if err := checkHostFn("localhost"); err != nil {
		t.Fatalf("本机应 nil: %v", err)
	}

	// 远端：probeReasonFn 非空 → 原文成为错误（跳板感知探测的错误串单源）
	isLocalFn = func(string) bool { return false }
	probeReasonFn = func(string) string { return "host x 经跳板探测失败: rc=255 no" }
	err = checkHostFn("10.1.2.3")
	if err == nil || err.Error() != "host x 经跳板探测失败: rc=255 no" {
		t.Fatalf("远端分支: got %v", err)
	}
}
