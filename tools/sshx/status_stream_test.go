// 带状态本地批量执行（BatchLocalStatus）与输出缓冲滚动上界（syncBuf/capBuffer）
// 的单元测试——2026-10-02 ask-ops 深度优化轮。
package sshx

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestBatchLocalStatusTimeoutKeepsPartial 超时条目保留已收部分输出并逐条标注；
// BatchLocal 薄包装维持既有契约（超时条目回退空串）。
func TestBatchLocalStatusTimeoutKeepsPartial(t *testing.T) {
	withWarnf(t)
	withFakes(t, []execStep{
		{out: "used:1G", advance: 2},                                       // 完成
		{out: "partial output", err: context.DeadlineExceeded, advance: 0}, // 超时，部分输出
	})
	outs, timedOut := BatchLocalStatus("h", []string{"c1", "c2"}, 10)
	if len(outs) != 2 || len(timedOut) != 2 {
		t.Fatalf("应逐条对应: %v %v", outs, timedOut)
	}
	if timedOut[0] || outs[0] != "used:1G" {
		t.Fatalf("完成条目应原样: %v %v", timedOut, outs)
	}
	if !timedOut[1] || outs[1] != "partial output" {
		t.Fatalf("超时条目应标 true 且保部分输出: %v %v", timedOut, outs)
	}

	// BatchLocal 契约面（独立脚本：薄包装应把超时条目回退空串）
	withFakes(t, []execStep{
		{out: "used:1G", advance: 2},
		{out: "partial output", err: context.DeadlineExceeded, advance: 0},
	})
	got := BatchLocal("h", []string{"c1", "c2"}, 10)
	if got[0] != "used:1G" || got[1] != "" {
		t.Fatalf("BatchLocal 契约应超时空串: %v", got)
	}
}

// TestBatchLocalStatusBudgetExhaustionMarked 预算耗尽未执行的尾部条目标超时。
func TestBatchLocalStatusBudgetExhaustionMarked(t *testing.T) {
	withWarnf(t)
	withFakes(t, []execStep{
		{out: "ok", advance: 20 * time.Second}, // 吃满总预算（min(10*2,60)=20s）
	})
	outs, timedOut := BatchLocalStatus("h", []string{"slow", "never"}, 10)
	if len(outs) != 2 || len(timedOut) != 2 {
		t.Fatalf("应逐条对应: %v %v", outs, timedOut)
	}
	if timedOut[0] {
		t.Fatalf("首条未超时: %v", timedOut)
	}
	if !timedOut[1] || outs[1] != "" {
		t.Fatalf("预算耗尽条目应标 true 空串: %v %v", timedOut, outs)
	}
}

// TestBatchLocalStatusBudgetCap 参数化总预算口径回归（issue #1）：整批预算
// 必须与远端 BatchBudgetCap 同源——min(timeout×N, maxTotalSec)。修复前
// budget > totalSec 时被钳回缺省 60：maxTotalSec<60 越过硬顶、maxTotalSec>60
// （生产 900s 变更预算）被提前压扁，两个方向都错。
func TestBatchLocalStatusBudgetCap(t *testing.T) {
	tests := []struct {
		name         string
		timeout      int
		totalSec     int
		cmds         int
		steps        []execStep // 恰好覆盖预期会被执行的条目（多执行一次即报错）
		wantCalls    int
		wantTimedOut []bool
	}{
		{
			name:     "硬顶 10s 越过回归（issue 复现口径）",
			timeout:  3,
			totalSec: 10, // min(3×8,10)=10s：每条 2s → 第 6 条起预算耗尽补超时
			cmds:     8,
			steps: []execStep{
				{out: "done-1", advance: 2 * time.Second},
				{out: "done-2", advance: 2 * time.Second},
				{out: "done-3", advance: 2 * time.Second},
				{out: "done-4", advance: 2 * time.Second},
				{out: "done-5", advance: 2 * time.Second},
			},
			wantCalls:    5,
			wantTimedOut: []bool{false, false, false, false, false, true, true, true},
		},
		{
			name:     "生产口径 900s：timeout×N>900 时不得压回 60",
			timeout:  120,
			totalSec: 900, // min(120×8,900)=900s：首条吃 70s 后余量仍足，8 条全执行
			cmds:     8,
			steps: []execStep{
				{out: "a", advance: 70 * time.Second},
				{out: "b", advance: 10 * time.Second},
				{out: "c", advance: 10 * time.Second},
				{out: "d", advance: 10 * time.Second},
				{out: "e", advance: 10 * time.Second},
				{out: "f", advance: 10 * time.Second},
				{out: "g", advance: 10 * time.Second},
				{out: "h", advance: 10 * time.Second},
			},
			wantCalls:    8, // 修复前预算被写死 60s：首条 70s 后 2~8 全被误标超时
			wantTimedOut: []bool{false, false, false, false, false, false, false, false},
		},
		{
			name:     "min 取 timeout×N：超大硬顶不放大预算",
			timeout:  2,
			totalSec: 900, // min(2×4,900)=8s：每条 3s → 第 4 条预算耗尽
			cmds:     4,
			steps: []execStep{
				{out: "1", advance: 3 * time.Second},
				{out: "2", advance: 3 * time.Second},
				{out: "3", advance: 3 * time.Second},
			},
			wantCalls:    3,
			wantTimedOut: []bool{false, false, false, true},
		},
		{
			name:     "maxTotalSec≤0 走缺省 60（行为不变）",
			timeout:  40,
			totalSec: 0, // min(40×2,60)=60s：首条 55s 后第二条仍执行
			cmds:     2,
			steps: []execStep{
				{out: "x", advance: 55 * time.Second},
				{out: "y", advance: 5 * time.Second},
			},
			wantCalls:    2,
			wantTimedOut: []bool{false, false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withWarnf(t)
			cmds := make([]string, tt.cmds)
			for i := range cmds {
				cmds[i] = fmt.Sprintf("cmd-%d", i+1)
			}
			_, calls := withFakes(t, tt.steps)
			outs, timedOut := BatchLocalStatusBudget("h", cmds, tt.timeout, tt.totalSec)
			if len(outs) != tt.cmds || len(timedOut) != tt.cmds {
				t.Fatalf("结果应与命令逐条对应: outs=%v timedOut=%v", outs, timedOut)
			}
			if got := len(*calls); got != tt.wantCalls {
				t.Fatalf("实际执行 %d 条, 期望 %d 条（预算钳制不符: outs=%v timedOut=%v）", got, tt.wantCalls, outs, timedOut)
			}
			for i, to := range tt.wantTimedOut {
				if timedOut[i] != to {
					t.Fatalf("timedOut[%d]=%v, 期望 %v（完整: %v）", i, timedOut[i], to, timedOut)
				}
				if to && outs[i] != "" {
					t.Fatalf("预算耗尽条目 outs[%d] 应为空串, 实得 %q", i, outs[i])
				}
			}
		})
	}
}

// TestSyncBufRollingCap 超过 1MB 上界滚动丢头部：Dropped 显式计数，尾部窗口
// 保留（Batch 定界切分面 dropped>0 即报错的依据）。
func TestSyncBufRollingCap(t *testing.T) {
	b := newSyncBuf(0)
	chunk := strings.Repeat("x", 64*1024)
	total := 0
	for i := 0; i < 24; i++ { // 1.5MB
		if _, err := b.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
		total += len(chunk)
	}
	if b.buf.Len() > int(DefaultStreamCap) {
		t.Fatalf("缓冲应不超过上界: %d", b.buf.Len())
	}
	if b.Dropped() != int64(total-b.buf.Len()) {
		t.Fatalf("Dropped 应等于丢弃量: dropped=%d buf=%d total=%d", b.Dropped(), b.buf.Len(), total)
	}
	// 并发快照口径：Bytes 与 String 一致
	if b.String() != string(b.Bytes()) {
		t.Fatal("Bytes/String 不一致")
	}
}

// TestSyncBufZeroValueUncapped cap=0 直构造不做滚动（测试桩自由写入口径）。
func TestSyncBufZeroValueUncapped(t *testing.T) {
	var b syncBuf
	for i := 0; i < 3; i++ {
		if _, err := b.Write([]byte(strings.Repeat("x", 512*1024))); err != nil {
			t.Fatal(err)
		}
	}
	if b.dropped != 0 || b.buf.Len() <= int(DefaultStreamCap) {
		t.Fatalf("cap=0 应不滚动: dropped=%d len=%d", b.dropped, b.buf.Len())
	}
}

// TestCapBufferTruncationNotice 有界缓冲超界后 capString 流尾补截断提示行
// （capBuffer 并入 syncBuf 后，提示契约由 capString 承载——execOne 输出口径钉点）。
func TestCapBufferTruncationNotice(t *testing.T) {
	b := newSyncBuf(0)
	chunk := strings.Repeat("y", 512*1024)
	for i := 0; i < 3; i++ { // 1.5MB
		if _, err := b.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	s := capString(b)
	if b.Dropped() == 0 {
		t.Fatal("应已滚动丢弃")
	}
	if !strings.Contains(s, "[bianque] output truncated") {
		t.Fatal("流尾应含截断提示行")
	}
	if b.buf.Len() > int(DefaultStreamCap) {
		t.Fatalf("缓冲应不超过上界: %d", b.buf.Len())
	}
}

// TestStreamTruncationNotice 提示行形态钉点。
func TestStreamTruncationNotice(t *testing.T) {
	got := string(streamTruncationNotice(1024))
	if !strings.Contains(got, "1024") || !strings.Contains(got, "1MB") {
		t.Fatalf("提示行形态不符: %q", got)
	}
}
