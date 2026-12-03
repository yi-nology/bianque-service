package llm

import (
	"testing"
	"time"
)

func TestAuxBudgetUnlimited(t *testing.T) {
	if b := NewAuxBudget(0); b != nil {
		t.Fatal("0 应为不限（nil 预算闸）")
	}
	if b := NewAuxBudget(-1); b != nil {
		t.Fatal("负值应为不限")
	}
	var nilB *AuxBudget
	if !nilB.Allow("platform/memory-distill") {
		t.Fatal("nil 预算应恒放行")
	}
	if nilB.Limit() != 0 {
		t.Fatal("nil 预算 Limit 应=0")
	}
}

func TestAuxBudgetCapPerSlug(t *testing.T) {
	b := newAuxBudgetWindow(time.Hour, 2)
	for i := 0; i < 2; i++ {
		if !b.Allow("platform/memory-distill") {
			t.Fatalf("第 %d 次应放行", i+1)
		}
	}
	if b.Allow("platform/memory-distill") {
		t.Fatal("窗口打满应拒")
	}
	if !b.Allow("platform/memory-page") {
		t.Fatal("slug 间应隔离窗口")
	}
	if b.Limit() != 2 {
		t.Fatalf("Limit: %d", b.Limit())
	}
}

func TestAuxBudgetWindowSlide(t *testing.T) {
	b := newAuxBudgetWindow(80*time.Millisecond, 1)
	if !b.Allow("platform/runbook-distill") {
		t.Fatal("首次应放行")
	}
	if b.Allow("platform/runbook-distill") {
		t.Fatal("打满应拒")
	}
	time.Sleep(200 * time.Millisecond)
	if !b.Allow("platform/runbook-distill") {
		t.Fatal("窗口滑出后应恢复")
	}
}
