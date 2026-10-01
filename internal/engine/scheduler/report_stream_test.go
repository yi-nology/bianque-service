// 报告分片不变量测试（原语已单源 textutil.ChunkLines，此处以扁鹊常量钉回归）：
// join(片)=原文、行边界不跨（硬切除外）、片长 rune 口径上界、空输入零片。
package scheduler

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/agentkit/textutil"
)

func checkInvariants(t *testing.T, md string, chunks []string) {
	t.Helper()
	joined := strings.Join(chunks, "")
	if joined != md {
		t.Fatalf("join(片) != 原文：原文 %d 字符，拼回 %d 字符", len([]rune(md)), len([]rune(joined)))
	}
	for i, c := range chunks {
		if c == "" {
			t.Fatalf("片 %d 为空串", i)
		}
		if n := len([]rune(c)); n > reportChunkTarget+reportChunkHard {
			t.Fatalf("片 %d 超上界：%d rune（target=%d hard=%d）", i, n, reportChunkTarget, reportChunkHard)
		}
	}
}

func TestSplitReportChunksEmpty(t *testing.T) {
	for _, md := range []string{"", "   \n  ", "\n\n"} {
		if got := textutil.ChunkLines(md, reportChunkTarget, reportChunkHard); got != nil {
			t.Fatalf("空白输入应零片，得 %d 片", len(got))
		}
	}
}

func TestSplitReportChunksShortSingle(t *testing.T) {
	md := "## 结论\n\n负载异常未复现，系统健康。"
	got := textutil.ChunkLines(md, reportChunkTarget, reportChunkHard)
	if len(got) != 1 {
		t.Fatalf("短报告应单片，得 %d 片", len(got))
	}
	checkInvariants(t, md, got)
}

func TestSplitReportChunksLineBoundary(t *testing.T) {
	lines := []string{"# 处理报告", "", "## 现象", "", "web-01 负载 8.4，接口 P99 2.3s。", "", "| 指标 | 值 |", "| ---- | ---- |", "| load1 | 8.4 |", "", "## 结论", "", "已恢复。"}
	md := strings.Join(lines, "\n") + "\n"
	got := textutil.ChunkLines(md, reportChunkTarget, reportChunkHard)
	checkInvariants(t, md, got)
	// 除硬切外任一片都不应把一行切成两半：把每片按行拆开重拼应还原行集合
	var gotLines []string
	for _, c := range got {
		gotLines = append(gotLines, strings.SplitAfter(c, "\n")...)
	}
	want := strings.SplitAfter(md, "\n")
	if len(gotLines) != len(want) {
		t.Fatalf("行集合不一致：片内行 %d vs 原文行 %d（存在跨行切片）", len(gotLines), len(want))
	}
}

func TestSplitReportChunksHardSplitLongLine(t *testing.T) {
	long := strings.Repeat("甲", 950) // 单行 950 rune，远超 hard=400
	md := "前缀\n" + long + "\n尾巴"
	got := textutil.ChunkLines(md, reportChunkTarget, reportChunkHard)
	checkInvariants(t, md, got)
	hardPieces := 0
	for _, c := range got {
		if strings.Contains(c, strings.Repeat("甲", reportChunkHard)) && len([]rune(c)) == reportChunkHard {
			hardPieces++
		}
	}
	if hardPieces < 2 {
		t.Fatalf("超长行应被硬切成 ≥2 片，实cut %d", hardPieces)
	}
}

func TestSplitReportChunksCJKRunes(t *testing.T) {
	// 中文按 rune 计数：40 字/行 × 12 行 ≈ 480 rune → ~3-4 片，不应按字节碎成十几片
	line := strings.Repeat("运维诊断", 10) // 40 rune
	md := strings.Repeat(line+"\n", 12)
	got := textutil.ChunkLines(md, reportChunkTarget, reportChunkHard)
	checkInvariants(t, md, got)
	if len(got) < 2 || len(got) > 6 {
		t.Fatalf("中文分片粒度异常：%d 片", len(got))
	}
}
