package runner

import (
	"strings"
	"testing"

	"github.com/oagentkit/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func marker(payload string) string {
	return "人类可读文本\n\n```bq-structured\n" + payload + "\n```"
}

func collectorWith(rules ...agents.PackRenderRule) *renderCollector {
	return &renderCollector{
		rulesFor: func(tool string) []agents.PackRenderRule {
			var out []agents.PackRenderRule
			for _, rule := range rules {
				if rule.Tool == tool {
					out = append(out, rule)
				}
			}
			return out
		},
	}
}

func TestRenderCollectorLineChart(t *testing.T) {
	rule := agents.PackRenderRule{
		ID:      "metrics",
		Tool:    "insights_query_metrics",
		Foreach: "$.results[*].charts[*]",
		Chart: agents.RenderChart{
			Type:        "line",
			Title:       "$.title",
			Unit:        "$.unit",
			Series:      "$.series",
			PointFormat: "unix_ms",
		},
	}
	collector := collectorWith(rule)
	payload := `{"results":[{"charts":[{"title":"服务端时延","unit":"ms","series":[{"name":"a → b","points":[[1700000000000,10],[1700000060000,20]]}]}]}]}`
	text, _ := collector.Observe("insights_query_metrics", marker(payload))
	if strings.Contains(text, "bq-structured") {
		t.Fatalf("标记未剥离: %q", text)
	}
	if len(collector.charts) != 1 {
		t.Fatalf("charts=%d", len(collector.charts))
	}
	chart := collector.charts[0]
	if chart.Type != "line" || chart.Title != "服务端时延" || chart.Unit != "ms" {
		t.Fatalf("chart=%+v", chart)
	}
	if len(chart.Series) != 1 || len(chart.Series[0].Points) != 2 || chart.Series[0].Points[1].V != 20 {
		t.Fatalf("series=%+v", chart.Series)
	}
	if chart.Series[0].Points[0].T == "" {
		t.Fatal("时间标签为空")
	}

	report := &protocol.Report{}
	collector.Merge(report)
	if len(report.Charts) != 1 {
		t.Fatalf("report charts=%d", len(report.Charts))
	}
	// 重复合并不产生第二张同图。
	collector.Merge(report)
	if len(report.Charts) != 1 {
		t.Fatalf("dedupe 失败: %d", len(report.Charts))
	}
}

// TestMergePrunesEmptyCharts 批676：模型自产空壳图剔除（type 有、数据全空=渲染层
// 空框比没有更糟——2026-11-24 实弹 6 图含 3 张空 bar）；非空保留；bar 的 series
// 形态合法（前端 normalizeBar 有 items 回落）；空/未知 type 同剔。
func TestMergePrunesEmptyCharts(t *testing.T) {
	collector := collectorWith() // 无规则：只验 report 侧过滤
	report := &protocol.Report{Charts: []protocol.ChartSpec{
		{Type: "bar", Title: "空壳柱"},
		{Type: "line", Title: "空折线"},
		{Type: "pie", Title: "空饼"},
		{Type: "", Title: "空type"},
		{Type: "mystery", Title: "未知type"},
		{Type: "bar", Title: "series形态柱", Series: []protocol.ChartSeries{{Label: "s", Points: []protocol.ChartPoint{{T: "1", V: 2}}}}},
		{Type: "pie", Title: "有数据", Items: []protocol.ChartItem{{Label: "a", Value: 1}}},
	}}
	collector.Merge(report)
	if len(report.Charts) != 2 {
		t.Fatalf("prune 应留 2 张（series 柱+有数据饼），got %d: %+v", len(report.Charts), report.Charts)
	}
	if report.Charts[0].Title != "series形态柱" || report.Charts[1].Title != "有数据" {
		t.Fatalf("保留项错序/错项: %+v", report.Charts)
	}
}

func TestRenderCollectorBarItems(t *testing.T) {
	rule := agents.PackRenderRule{
		ID:      "anomalies",
		Tool:    "insights_find_anomalies",
		Foreach: "$.anomalies[*]",
		Chart: agents.RenderChart{
			Type:  "bar",
			Title: "异常对象偏离度",
			Unit:  "$.unit",
			Items: []agents.RenderItem{{Label: "$.subject", Value: "$.deviation"}},
		},
	}
	collector := collectorWith(rule)
	payload := `{"anomalies":[{"subject":"a","unit":"%","deviation":3.2},{"subject":"b","unit":"%","deviation":2.1}]}`
	_, batch := collector.Observe("insights_find_anomalies", marker(payload))
	if len(collector.charts) != 2 {
		t.Fatalf("charts=%d", len(collector.charts))
	}
	if collector.charts[0].Items[0].Label != "a" || collector.charts[0].Items[0].Value != 3.2 {
		t.Fatalf("item=%+v", collector.charts[0].Items[0])
	}
	// 刀2：本次调用合成图表经第二出口返回（tool_result 事件携带的数据源）。
	if len(batch) != 2 {
		t.Fatalf("batch=%d", len(batch))
	}
}

func TestRenderCollectorGatewaySeriesLabel(t *testing.T) {
	rule := agents.PackRenderRule{
		ID:   "gw",
		Tool: "query_metrics",
		Chart: agents.RenderChart{
			Type:        "line",
			Title:       "$.metric_key",
			Unit:        "$.unit",
			Series:      "$.series",
			SeriesLabel: "$.labels",
			PointFormat: "raw",
		},
	}
	collector := collectorWith(rule)
	payload := `{"metric_key":"rrt","unit":"ms","series":[{"labels":{"pod":"p1","node":"n1"},"points":[{"t":"14:00","v":1.5}]}]}`
	_, _ = collector.Observe("query_metrics", marker(payload))
	if len(collector.charts) != 1 || len(collector.charts[0].Series) != 1 {
		t.Fatalf("charts=%+v", collector.charts)
	}
	if got := collector.charts[0].Series[0].Label; got != "node=n1,pod=p1" {
		t.Fatalf("label=%q", got)
	}
	if got := collector.charts[0].Series[0].Points[0]; got.T != "14:00" || got.V != 1.5 {
		t.Fatalf("point=%+v", got)
	}
}

func TestRenderCollectorCapsCharts(t *testing.T) {
	rule := agents.PackRenderRule{
		ID:      "many",
		Tool:    "t",
		Foreach: "$.items[*]",
		Chart: agents.RenderChart{
			Type:  "bar",
			Title: "X",
			Items: []agents.RenderItem{{Label: "$.label", Value: "$.value"}},
		},
	}
	collector := collectorWith(rule)
	var items []string
	for i := 0; i < 10; i++ {
		items = append(items, `{"label":"L","value":1}`)
	}
	_, _ = collector.Observe("t", marker(`{"items":[`+strings.Join(items, ",")+`]}`))
	if len(collector.charts) != maxRenderCharts {
		t.Fatalf("charts=%d", len(collector.charts))
	}
}

func TestRenderCollectorNoMarker(t *testing.T) {
	collector := collectorWith(agents.PackRenderRule{ID: "x", Tool: "t", Chart: agents.RenderChart{Type: "bar", Title: "X"}})
	text, _ := collector.Observe("t", "plain text")
	if text != "plain text" || len(collector.charts) != 0 {
		t.Fatalf("text=%q charts=%d", text, len(collector.charts))
	}
}

func TestEvalPath(t *testing.T) {
	root := map[string]any{
		"results": []any{
			map[string]any{"charts": []any{map[string]any{"title": "a"}, map[string]any{"title": "b"}}},
			map[string]any{"charts": []any{map[string]any{"title": "c"}}},
		},
	}
	got := evalPath(root, "$.results[*].charts[*].title")
	if len(got) != 3 || stringOf(got[2]) != "c" {
		t.Fatalf("got=%v", got)
	}
	if evalPath(root, "$.results[0].charts[1].title")[0] != "b" {
		t.Fatal("索引路径失败")
	}
}
