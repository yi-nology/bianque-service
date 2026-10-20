package flow

// 中断占位报告与中断原因文案（批次九十五：执行中断 → 终报写明中断原因）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestInterruptedCauseTextAndReport(t *testing.T) {
	if got := interruptedCauseTextCause(contract.ErrUserCancelled); got != "用户取消" {
		t.Fatalf("用户取消文案错: %q", got)
	}
	if got := interruptedCauseTextCause(contract.ErrSteered); got != "用户接管" {
		t.Fatalf("接管文案错: %q", got)
	}
	rep := interruptedReport("specialists/memory-analysis", "用户取消")
	if !strings.Contains(rep.Conclusion, "被中断（用户取消）") {
		t.Fatalf("占位报告应写明中断原因: %q", rep.Conclusion)
	}
	if rep.Confidence != "low" {
		t.Fatalf("中断占位应为低置信: %q", rep.Confidence)
	}
}
