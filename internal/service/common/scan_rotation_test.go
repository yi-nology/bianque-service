package common

// 共享判据自身的用例（批次五百三十五；批次五百七十改为对上游单源的契约钉）：
// ScanRotation 把「预算 + 轮转」收成一份，两处扫描（告警回推 / 自动化通知补推）
// 共用——这里钉住的就是那两条不变量本身（实现已收编 oekit/concurrency/scanrotation，
// 上游自带更细的单测；本文件钉的是**本仓依赖的**那几条语义，升级上游时若语义漂移
// 这里先红）。

import (
	"testing"
	"time"
)

func TestScanRotationUsesBudgetOrDefault(t *testing.T) {
	r := NewScanRotation(0)
	_, dl := r.Begin(5, 2*time.Hour)
	if left := time.Until(dl); left < time.Hour {
		t.Fatalf("未设预算时应走缺省值，剩余 %v", left)
	}
	r = NewScanRotation(30 * time.Millisecond)
	_, dl = r.Begin(5, 2*time.Hour)
	if left := time.Until(dl); left <= 0 || left > 5*time.Second {
		t.Fatalf("设了预算就该覆盖缺省值，剩余 %v", left)
	}
}

func TestScanRotationAdvancesAndCovers(t *testing.T) {
	r := NewScanRotation(0)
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
	r := NewScanRotation(0)
	start, _ := r.Begin(5, time.Second)
	r.Advance(start, 3, 5)
	// 上游不暴露 Cursor：游标只经下一轮起点可观测（=本仓真实消费面）。
	if next, _ := r.Begin(5, time.Second); next != 3 {
		t.Fatalf("处理 3 条后下轮起点应为 3，got %d", next)
	}
	r.Advance(start, 0, 5)
	if next, _ := r.Begin(5, time.Second); next != 3 {
		t.Fatalf("本轮 0 条时游标不得前移，下轮起点仍应为 3，got %d", next)
	}
}

// 空集合不得除零/panic（调用方本应提前返回，但判据不能依赖它）。
func TestScanRotationEmptySafe(t *testing.T) {
	r := NewScanRotation(0)
	if start, _ := r.Begin(0, time.Second); start != 0 {
		t.Fatalf("空集合起点应为 0，got %d", start)
	}
	r.Advance(0, 3, 0)
	if next, _ := r.Begin(5, time.Second); next != 0 {
		t.Fatalf("空集合不得推进游标，下轮起点应为 0，got %d", next)
	}
}
