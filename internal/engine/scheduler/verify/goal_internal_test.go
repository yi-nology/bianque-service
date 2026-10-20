package verify

// 目标续跑面纯函数回归（目标核验指令嗅探标记 + 下一步建议抽取）。

import (
	"strings"
	"testing"
)

func TestExtractNextAction(t *testing.T) {
	if got := extractNextAction("目标未达成。\n下一步建议：补充内存证据后复核"); got != "补充内存证据后复核" {
		t.Fatalf("应取标记后整行, got %q", got)
	}
	if got := extractNextAction("目标已达成"); got != "" {
		t.Fatalf("无标记应返回空, got %q", got)
	}
	if got := extractNextAction("下一步建议：" + strings.Repeat("长", 600)); len([]rune(got)) > 513 { // TruncEllipsis 按字符截 512+省略号
		t.Fatalf("应按 512 字符截断, got %d", len([]rune(got)))
	}
}

func TestGoalVerifyInstructionSniffMarker(t *testing.T) {
	// 【目标核验】是 mock 分派嗅探标记（llm/mock.go），字面不得漂移。
	if !strings.Contains(goalVerifyInstruction("目标", "报告"), "【目标核验】") {
		t.Fatal("核验指令缺嗅探标记")
	}
	if !strings.Contains(goalVerifyInstruction("目标", "报告"), goalNextActionMarker) {
		t.Fatal("核验指令缺下一步标记说明")
	}
}
