package overview

import (
	"strings"
	"testing"
)

// TestEfficiencySVG 自包含 SVG：标题/总量/分桶/图例齐全，空态有引导，文本转义。
func TestEfficiencySVG(t *testing.T) {
	rep := &EfficiencyReport{
		Days: 2, BucketUnit: "day", GeneratedAt: "2026-12-07T03:00:00+08:00",
		Buckets: []EfficiencyBucket{
			{Bucket: "2026-12-06", Sessions: 4, Succeeded: 2, Failed: 1, Cancelled: 1, SuccessRate: 66.7, Tokens: 1200, CostUSD: 0.42},
			{Bucket: "2026-12-07", Sessions: 2, Succeeded: 2, SuccessRate: 100, Tokens: 300},
		},
		Totals: EfficiencyBucket{Sessions: 6, Succeeded: 4, Failed: 1, Cancelled: 1, SuccessRate: 80, Tokens: 1500, CostUSD: 0.42, ManualDecisions: 2},
	}
	svg := string(EfficiencySVG(rep))
	for _, want := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`, "扁鹊效能报表 · 近 2 天（按日）",
		"会话 6 · 成功率 80.0% · 人工决策 2", "2026-12-06", "2026-12-07",
		"#2ea121", "#f54a45", "生成 2026-12-07T03:00:00+08:00", "</svg>",
	} {
		if !strings.Contains(svg, want) {
			t.Fatalf("SVG 缺 %q", want)
		}
	}
	if strings.Contains(svg, "<script") {
		t.Fatal("SVG 不得含脚本（自包含静态图）")
	}
	if got := EfficiencySVGFilename(rep); got != "bianque-efficiency-2d-day.svg" {
		t.Fatalf("文件名=%q", got)
	}
}

// TestEfficiencySVGEmptyAndEscape 空窗口不画坐标轴；桶文本按 XML 转义。
func TestEfficiencySVGEmptyAndEscape(t *testing.T) {
	empty := string(EfficiencySVG(&EfficiencyReport{Days: 7, BucketUnit: "week"}))
	if !strings.Contains(empty, "窗口内暂无会话数据") || strings.Contains(empty, "<line") {
		t.Fatalf("空态应只给引导文案: %s", empty)
	}
	esc := string(EfficiencySVG(&EfficiencyReport{
		Days: 1, BucketUnit: "day",
		Buckets: []EfficiencyBucket{{Bucket: `<bad&x>`, Sessions: 1, Succeeded: 1}},
	}))
	if strings.Contains(esc, "<bad&x>") || !strings.Contains(esc, "&lt;bad&amp;x&gt;") {
		t.Fatalf("桶文本未转义: %s", esc)
	}
}
