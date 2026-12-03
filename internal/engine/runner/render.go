// 包内图表规则执行器：把 MCP 工具文本尾部的 bq-structured JSON 块按
// render/charts.yaml 确定性映射为 protocol.ChartSpec。
//
// 设计纪律：
//   - 规则只做受限路径取值，不执行代码/模板；
//   - 标记块在返回给 LLM 前剥离（LLM 只看人类可读文本）；
//   - 任何解析/映射失败都只跳过该规则/该图，绝不让报告失败；
//   - 图表上限 6 张、单图 6 系列、单系列 300 点（与设计文档一致）。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/yi-nology/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

const (
	renderMarker    = "\n\n```bq-structured\n"
	maxRenderCharts = 6
	maxRenderSeries = 6
	maxRenderPoints = 300
)

type renderCollector struct {
	rulesFor func(tool string) []agents.PackRenderRule
	charts   []protocol.ChartSpec
	hook     func(tool string, charts []protocol.ChartSpec) // 每次调用合成图表回调（刀2：tool_result 事件带 charts）
}

func newRenderCollector(reg *agents.Registry, hook func(tool string, charts []protocol.ChartSpec)) *renderCollector {
	if !reg.HasRenderRules() {
		return nil
	}
	return &renderCollector{rulesFor: reg.RenderRulesFor, hook: hook}
}

// withrenderCollector 工具装饰：解析标记块、产出图表、剥离标记。
func withRenderCollector(name string, collector *renderCollector, inner tool.InvokableTool) tool.InvokableTool {
	if collector == nil {
		return inner
	}
	return &renderTool{InvokableTool: inner, name: name, collector: collector}
}

type renderTool struct {
	tool.InvokableTool
	name      string
	collector *renderCollector
}

func (t *renderTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, args, opts...)
	if err != nil {
		return out, err
	}
	clean, batch := t.collector.Observe(t.name, out)
	if t.collector.hook != nil && len(batch) > 0 {
		t.collector.hook(t.name, batch)
	}
	return clean, nil
}

// Observe 解析并消费一次工具返回；无标记/无规则时原样返回（本次合成图表=回调之外
// 的第二出口，供 tool_result 事件携带）。返回值：剥离标记后的文本 + 本次新合成图表。
func (c *renderCollector) Observe(toolName, output string) (string, []protocol.ChartSpec) {
	if c == nil || c.rulesFor == nil {
		return output, nil
	}
	rules := c.rulesFor(toolName)
	if len(rules) == 0 {
		return output, nil
	}
	clean, data, ok := extractStructured(output)
	if !ok {
		return output, nil
	}
	before := len(c.charts)
	for _, rule := range rules {
		if len(c.charts) >= maxRenderCharts {
			break
		}
		c.apply(rule, data)
	}
	return clean, append([]protocol.ChartSpec(nil), c.charts[before:]...)
}

// Merge 把规则图表并入报告：报告已有同图优先；总数上限 6。
func (c *renderCollector) Merge(report *protocol.Report) {
	if report == nil {
		return
	}
	// 空壳图剔除（批676）：模型自产 report.Charts 可能给 type 有、数据全空的占位
	// （2026-11-24 43 实弹 6 图中 3 张空 bar）——渲染层只有空框，比没有更糟。
	// 判据与规则产出 buildChart 的成功条件对称；剔除后腾位给规则真数据。
	if len(report.Charts) > 0 {
		kept := report.Charts[:0] // 原位过滤（只留非空，不扩底层数组）
		for _, chart := range report.Charts {
			if !isEmptyChart(chart) {
				kept = append(kept, chart)
			}
		}
		report.Charts = kept
	}
	if c == nil || len(c.charts) == 0 {
		return
	}
	existing := make(map[string]bool, len(report.Charts))
	for _, chart := range report.Charts {
		existing[chartKey(chart)] = true
	}
	for _, chart := range c.charts {
		if len(report.Charts) >= maxRenderCharts {
			return
		}
		key := chartKey(chart)
		if existing[key] {
			continue
		}
		existing[key] = true
		report.Charts = append(report.Charts, chart)
	}
}

// isEmptyChart 图表是否空壳（type 有但载荷全空）。bar 允许 series 形态
// （前端 normalizeBar 有 items 回落，批674），故 bar/pie 两者皆空才判空。
func isEmptyChart(chart protocol.ChartSpec) bool {
	switch chart.Type {
	case "line":
		return len(chart.Series) == 0
	case "bar", "pie":
		return len(chart.Items) == 0 && len(chart.Series) == 0
	case "timeline":
		return len(chart.Events) == 0
	case "topo":
		return len(chart.Nodes) == 0 && len(chart.Edges) == 0
	default:
		return true // 未知/空 type=无效 spec，同剔除
	}
}

func extractStructured(output string) (string, map[string]any, bool) {
	idx := strings.LastIndex(output, renderMarker)
	if idx < 0 {
		return output, nil, false
	}
	rest := output[idx+len(renderMarker):]
	end := strings.Index(rest, "\n```")
	if end < 0 {
		return output, nil, false
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(rest[:end]), &data); err != nil {
		return output, nil, false
	}
	return output[:idx] + rest[end+4:], data, true
}

func (c *renderCollector) apply(rule agents.PackRenderRule, data map[string]any) {
	roots := []any{data}
	if rule.Foreach != "" {
		roots = evalPath(data, rule.Foreach)
	}
	for _, root := range roots {
		if len(c.charts) >= maxRenderCharts {
			return
		}
		chart, ok := buildChart(rule, root)
		if !ok {
			continue
		}
		c.charts = append(c.charts, chart)
	}
}

func buildChart(rule agents.PackRenderRule, root any) (protocol.ChartSpec, bool) {
	chart := protocol.ChartSpec{Type: rule.Chart.Type}
	chart.Title = resolveString(root, rule.Chart.Title)
	if chart.Title == "" {
		chart.Title = rule.ID
	}
	chart.Unit = resolveString(root, rule.Chart.Unit)

	if rule.Chart.Series != "" {
		for _, raw := range resolveValues(root, rule.Chart.Series) {
			if len(chart.Series) >= maxRenderSeries {
				break
			}
			if series, ok := convertSeries(raw, rule.Chart); ok {
				chart.Series = append(chart.Series, series)
			}
		}
		if rule.Chart.Type == "bar" && len(chart.Series) > 0 && len(rule.Chart.Items) == 0 {
			chart.Items = barItems(chart.Series, rule.Chart.BarValue)
			chart.Series = nil
		}
	}
	for _, item := range rule.Chart.Items {
		label := resolveString(root, item.Label)
		value, ok := resolveNumber(root, item.Value)
		if label == "" || !ok {
			continue
		}
		chart.Items = append(chart.Items, protocol.ChartItem{Label: label, Value: value})
	}
	for _, event := range rule.Chart.Events {
		chart.Events = append(chart.Events, protocol.ChartEvent{
			Time:   resolveString(root, event.Time),
			Label:  resolveString(root, event.Label),
			Desc:   resolveString(root, event.Desc),
			Status: resolveString(root, event.Status),
		})
	}
	for _, node := range rule.Chart.Nodes {
		id := resolveString(root, node.ID)
		if id == "" {
			continue
		}
		chart.Nodes = append(chart.Nodes, protocol.ChartNode{
			ID:     id,
			Label:  resolveString(root, node.Label),
			Status: resolveString(root, node.Status),
			Group:  resolveString(root, node.Group),
		})
	}
	for _, edge := range rule.Chart.Edges {
		from := resolveString(root, edge.From)
		to := resolveString(root, edge.To)
		if from == "" || to == "" {
			continue
		}
		chart.Edges = append(chart.Edges, protocol.ChartEdge{
			From:   from,
			To:     to,
			Label:  resolveString(root, edge.Label),
			Status: resolveString(root, edge.Status),
		})
	}

	switch chart.Type {
	case "line":
		return chart, len(chart.Series) > 0
	case "bar":
		return chart, len(chart.Items) > 0 || len(chart.Series) > 0
	case "pie":
		return chart, len(chart.Items) > 0
	case "timeline":
		return chart, len(chart.Events) > 0
	case "topo":
		return chart, len(chart.Nodes) > 0 || len(chart.Edges) > 0
	default:
		return chart, false
	}
}

func convertSeries(raw any, spec agents.RenderChart) (protocol.ChartSeries, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return protocol.ChartSeries{}, false
	}
	label := ""
	if spec.SeriesLabel != "" {
		label = resolveString(m, spec.SeriesLabel)
	}
	if label == "" {
		label = stringOf(m["label"])
	}
	if label == "" {
		label = stringOf(m["name"])
	}
	pointsRaw, _ := m["points"].([]any)
	series := protocol.ChartSeries{Label: label}
	for _, point := range pointsRaw {
		if len(series.Points) >= maxRenderPoints {
			break
		}
		t, v, ok := pointOf(point)
		if !ok {
			continue
		}
		series.Points = append(series.Points, protocol.ChartPoint{
			T: formatPoint(t, spec.PointFormat),
			V: v,
		})
	}
	return series, len(series.Points) > 0
}

func pointOf(raw any) (any, float64, bool) {
	switch point := raw.(type) {
	case []any:
		if len(point) < 2 {
			return nil, 0, false
		}
		v, ok := number(point[1])
		return point[0], v, ok
	case map[string]any:
		v, ok := number(point["v"])
		return point["t"], v, ok
	default:
		return nil, 0, false
	}
}

func barItems(series []protocol.ChartSeries, mode string) []protocol.ChartItem {
	out := make([]protocol.ChartItem, 0, len(series))
	for _, s := range series {
		if len(s.Points) == 0 {
			continue
		}
		var value float64
		switch mode {
		case "avg":
			for _, p := range s.Points {
				value += p.V
			}
			value /= float64(len(s.Points))
		case "max":
			value = math.Inf(-1)
			for _, p := range s.Points {
				value = math.Max(value, p.V)
			}
		case "min":
			value = math.Inf(1)
			for _, p := range s.Points {
				value = math.Min(value, p.V)
			}
		default:
			value = s.Points[len(s.Points)-1].V
		}
		out = append(out, protocol.ChartItem{Label: s.Label, Value: value})
	}
	return out
}

func formatPoint(value any, format string) string {
	switch format {
	case "unix_ms":
		if f, ok := number(value); ok {
			return time.UnixMilli(int64(f)).Format("15:04")
		}
	case "unix_s":
		if f, ok := number(value); ok {
			return time.Unix(int64(f), 0).Format("15:04")
		}
	}
	return stringOf(value)
}

func resolveValues(root any, expr string) []any {
	if expr == "" {
		return nil
	}
	if !strings.HasPrefix(expr, "$") {
		return []any{expr}
	}
	values := evalPath(root, expr)
	// series: "$.series" 语义是「取这个数组的每个元素」，不是「把数组当一个值」；
	// 单层数组扁平化，避免规则作者被迫写 $.series[*]。
	if len(values) == 1 {
		if list, ok := values[0].([]any); ok {
			return list
		}
	}
	return values
}

func resolveString(root any, expr string) string {
	if expr == "" {
		return ""
	}
	if !strings.HasPrefix(expr, "$") {
		return expr
	}
	values := evalPath(root, expr)
	if len(values) == 0 {
		return ""
	}
	return stringOf(values[0])
}

func resolveNumber(root any, expr string) (float64, bool) {
	value := resolveString(root, expr)
	if value == "" {
		return 0, false
	}
	return number(strings.TrimSuffix(strings.TrimSpace(value), "%"))
}

func stringOf(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			parts = append(parts, key+"="+stringOf(v[key]))
		}
		return strings.Join(parts, ",")
	default:
		return fmt.Sprint(value)
	}
}

func number(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

type pathToken struct {
	kind  byte // '.' | 'n' | '*'
	name  string
	index int
}

func evalPath(root any, expr string) []any {
	tokens, ok := parsePath(expr)
	if !ok {
		return nil
	}
	current := []any{root}
	for _, token := range tokens {
		next := make([]any, 0, len(current))
		for _, value := range current {
			switch token.kind {
			case '.':
				if m, ok := value.(map[string]any); ok {
					if child, exists := m[token.name]; exists {
						next = append(next, child)
					}
				}
			case 'n':
				if list, ok := value.([]any); ok && token.index < len(list) {
					next = append(next, list[token.index])
				}
			case '*':
				if list, ok := value.([]any); ok {
					next = append(next, list...)
				}
			}
		}
		current = next
		if len(current) == 0 {
			return nil
		}
	}
	return current
}

func parsePath(expr string) ([]pathToken, bool) {
	if !strings.HasPrefix(expr, "$") {
		return nil, false
	}
	rest := expr[1:]
	var out []pathToken
	for len(rest) > 0 {
		switch rest[0] {
		case '.':
			rest = rest[1:]
			end := 0
			for end < len(rest) && (rest[end] == '_' || rest[end] >= '0' && rest[end] <= '9' || rest[end] >= 'a' && rest[end] <= 'z' || rest[end] >= 'A' && rest[end] <= 'Z') {
				end++
			}
			if end == 0 {
				return nil, false
			}
			out = append(out, pathToken{kind: '.', name: rest[:end]})
			rest = rest[end:]
		case '[':
			closing := strings.IndexByte(rest, ']')
			if closing < 0 {
				return nil, false
			}
			inner := rest[1:closing]
			if inner == "*" {
				out = append(out, pathToken{kind: '*'})
			} else {
				index, err := strconv.Atoi(inner)
				if err != nil || index < 0 {
					return nil, false
				}
				out = append(out, pathToken{kind: 'n', index: index})
			}
			rest = rest[closing+1:]
		default:
			return nil, false
		}
	}
	return out, true
}

func chartKey(chart protocol.ChartSpec) string {
	var b strings.Builder
	b.WriteString(chart.Type)
	b.WriteByte('|')
	b.WriteString(chart.Title)
	b.WriteByte('|')
	b.WriteString(chart.Unit)
	for _, series := range chart.Series {
		b.WriteString("|S:")
		b.WriteString(series.Label)
		for _, point := range series.Points {
			fmt.Fprintf(&b, ",%s=%.6g", point.T, point.V)
		}
	}
	for _, item := range chart.Items {
		fmt.Fprintf(&b, "|I:%s=%.6g", item.Label, item.Value)
	}
	for _, event := range chart.Events {
		fmt.Fprintf(&b, "|E:%s:%s", event.Time, event.Label)
	}
	for _, node := range chart.Nodes {
		fmt.Fprintf(&b, "|N:%s:%s", node.ID, node.Label)
	}
	for _, edge := range chart.Edges {
		fmt.Fprintf(&b, "|G:%s>%s", edge.From, edge.To)
	}
	return b.String()
}
