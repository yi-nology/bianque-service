// 带状态本地批量执行（BatchLocalStatus）与输出缓冲滚动上界（syncBuf/capBuffer）
// 的单元测试——2026-10-02 ask-ops 深度优化轮。
package sshx

import (
	"context"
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
