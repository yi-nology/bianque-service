package common

// 共享判据自身的用例（批次五百三十五）：ScanRotation 把「预算 + 轮转」收成一份，
// 两处扫描（告警回推 / 自动化通知补推）共用——这里钉住的就是那两条不变量本身。

import (
	"testing"
	"time"
)

func TestScanRotationUsesBudgetOrDefault(t *testing.T) {
	var r ScanRotation
	_, dl := r.Begin(5, 2*time.Hour)
	if left := time.Until(dl); left < time.Hour {
		t.Fatalf("未设预算时应走缺省值，剩余 %v", left)
	}
	r.SetBudget(30 * time.Millisecond)
	_, dl = r.Begin(5, 2*time.Hour)
	if left := time.Until(dl); left <= 0 || left > 5*time.Second {
		t.Fatalf("设了预算就该覆盖缺省值，剩余 %v", left)
	}
}

func TestScanRotationAdvancesAndCovers(t *testing.T) {
	var r ScanRotation
	const n = 5
	starts := []int{}
	covered := map[int]bool{}
	for round := 0; round < 3; round++ {
		start, _ := r.Begin(n, time.Second)
		starts = append(starts, start)
		for k := 0; k < 2; k++ { // 每轮处理 2 条（模拟预算只够两条）
			covered[(start+k)%n] = true
		}
		r.Advance(start, 2, n)
	}
	if starts[0] != 0 || starts[1] != 2 || starts[2] != 4 {
		t.Fatalf("起点应逐轮前移 2：%v", starts)
	}
	if len(covered) != n {
		t.Fatalf("三轮（每轮 2 条）应覆盖全部 %d 条，实际 %v", n, covered)
	}
}

// 「一条都没试过」不得推进游标：否则本轮没轮到的行会被当成已处理跳过。
func TestScanRotationZeroAttemptKeepsCursor(t *testing.T) {
	var r ScanRotation
	start, _ := r.Begin(5, time.Second)
	r.Advance(start, 3, 5)
	if r.Cursor() != 3 {
		t.Fatalf("处理 3 条后游标应为 3，got %d", r.Cursor())
	}
	start, _ = r.Begin(5, time.Second)
	r.Advance(start, 0, 5)
	if r.Cursor() != 3 {
		t.Fatalf("本轮 0 条时游标不得前移，got %d", r.Cursor())
	}
}

// 空集合不得除零/panic（调用方本应提前返回，但判据不能依赖它）。
func TestScanRotationEmptySafe(t *testing.T) {
	var r ScanRotation
	if start, _ := r.Begin(0, time.Second); start != 0 {
		t.Fatalf("空集合起点应为 0，got %d", start)
	}
	r.Advance(0, 3, 0)
	if r.Cursor() != 0 {
		t.Fatalf("空集合不得推进游标，got %d", r.Cursor())
	}
}
