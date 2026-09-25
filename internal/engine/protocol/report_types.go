package protocol

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// 报告协议类型契约：LLM 输出的结构面（StringList/Evidence/Rec/Chart/Report）。

type StringList []string

func (s *StringList) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*s = nil
		return nil
	}
	if trimmed[0] == '[' {
		// 元素可能是对象/数字/布尔（模型常把步骤写成 {"step":1,"description":...}）——
		// 非字符串元素规整为文本（对象压缩为 JSON 文本，数据不丢）。
		var out []any
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return err
		}
		list := make([]string, 0, len(out))
		for _, item := range out {
			switch t := item.(type) {
			case string:
				list = append(list, t)
			case bool:
				list = append(list, fmt.Sprintf("%t", t))
			case float64:
				list = append(list, strconv.FormatFloat(t, 'f', -1, 64))
			default:
				b, _ := json.Marshal(t)
				list = append(list, string(b))
			}
		}
		*s = list
		return nil
	}
	var single string
	if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
		return err
	}
	if single == "" {
		*s = nil
		return nil
	}
	*s = []string{single}
	return nil
}

func (s StringList) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(s))
}

// Std 转标准 []string（strings.Join 等调用点用）。
func (s StringList) Std() []string { return []string(s) }

// Evidence 蒸馏后的单项证据：发现 + 关键行（snippet ≤200 且须含具体数据点）。
// 模型常把工具名写在 type/item/name/source 键下——解码时回退到 tool。
type Evidence struct {
	Tool           string `json:"tool"`
	Snippet        string `json:"snippet"`
	Interpretation string `json:"interpretation"`
}

func (e *Evidence) UnmarshalJSON(data []byte) error {
	var raw struct {
		Tool           *string `json:"tool"`
		Type           *string `json:"type"`
		Item           *string `json:"item"`
		Name           *string `json:"name"`
		Source         *string `json:"source"`
		Snippet        *string `json:"snippet"`
		Interpretation *string `json:"interpretation"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, p := range []*string{raw.Tool, raw.Type, raw.Item, raw.Name, raw.Source} {
		if p != nil && *p != "" {
			e.Tool = *p
			break
		}
	}
	if raw.Snippet != nil {
		e.Snippet = *raw.Snippet
	}
	if raw.Interpretation != nil {
		e.Interpretation = *raw.Interpretation
	}
	return nil
}

// Rec recommendation 子结构。
type Rec struct {
	Action            string     `json:"action"` // kill_and_restart|tune|none
	Steps             StringList `json:"steps"`
	RequiresExecution bool       `json:"requires_execution"`
	RequiresApproval  bool       `json:"requires_approval"`
}

// ChartItem 饼图扇区；ChartPoint/ChartSeries 折线图数据点与系列。
// charts 是报告可选的可视化附件（type=pie 用 items，type=line 用 series），
// 数据必须来自真实采集——协议层只管忠实承载，不做语义校验。
type ChartItem struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

type ChartPoint struct {
	T string  `json:"t,omitempty"`
	V float64 `json:"v"`
}

type ChartSeries struct {
	Label  string       `json:"label"`
	Points []ChartPoint `json:"points"`
}

// ChartNode 拓扑图节点；ChartEdge 有向边（type=topo 用：部署/架构/依赖关系可视化）。
type ChartNode struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status,omitempty"` // ok|warn|down|空（漂移词在解码期归一）
	Group  string `json:"group,omitempty"`  // 分层/分区名（接入层/应用层…）
}

type ChartEdge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Label  string `json:"label,omitempty"`
	Status string `json:"status,omitempty"` // ok|warn|down|空
}

// 状态词白名单（实弹模型词形：healthy/down/error/正常/宕机…）。
var (
	chartStatusOK   = map[string]bool{"ok": true, "healthy": true, "health": true, "normal": true, "up": true, "running": true, "online": true, "active": true, "green": true, "pass": true, "good": true, "正常": true, "健康": true, "在线": true}
	chartStatusWarn = map[string]bool{"warn": true, "warning": true, "degraded": true, "pending": true, "yellow": true, "slow": true, "busy": true, "警告": true, "降级": true, "缓慢": true}
	chartStatusDown = map[string]bool{"down": true, "error": true, "critical": true, "crit": true, "failed": true, "fail": true, "crash": true, "crashed": true, "offline": true, "dead": true, "red": true, "unreachable": true, "stopped": true, "宕机": true, "故障": true, "异常": true, "失败": true, "停止": true, "离线": true}
)

// chartStatus 状态词归一为 ok|warn|down|空；未识别词保持空（前端按未知态渲染，不臆断）。
func chartStatus(s string) string {
	t := strings.ToLower(strings.TrimSpace(s))
	switch {
	case t == "":
	case chartStatusOK[t]:
		return "ok"
	case chartStatusWarn[t]:
		return "warn"
	case chartStatusDown[t]:
		return "down"
	}
	return ""
}

// chartNodes 节点容错解码：id/label 互相回退（只写 name 时 id=label=name）、
// 状态词归一、group 键回退；无 id 且无 label 的垃圾元素丢弃。
func chartNodes(raw []map[string]any) []ChartNode {
	out := make([]ChartNode, 0, len(raw))
	for _, m := range raw {
		id := chartText(chartField(m, "id", "key", "name"))
		label := chartText(chartField(m, "label", "name", "title", "id"))
		if id == "" && label == "" {
			continue
		}
		if id == "" {
			id = label
		}
		if label == "" {
			label = id
		}
		out = append(out, ChartNode{
			ID:     id,
			Label:  label,
			Status: chartStatus(chartText(chartField(m, "status", "state", "health"))),
			Group:  chartText(chartField(m, "group", "layer", "zone", "tier", "cluster")),
		})
	}
	return out
}

// chartEdges 边容错解码：from/to 键回退（source/src、target/dst/dest）、端点缺失整条丢弃。
func chartEdges(raw []map[string]any) []ChartEdge {
	out := make([]ChartEdge, 0, len(raw))
	for _, m := range raw {
		from := chartText(chartField(m, "from", "source", "src"))
		to := chartText(chartField(m, "to", "target", "dst", "dest"))
		if from == "" || to == "" {
			continue
		}
		out = append(out, ChartEdge{
			From:   from,
			To:     to,
			Label:  chartText(chartField(m, "label", "name")),
			Status: chartStatus(chartText(chartField(m, "status", "state", "health"))),
		})
	}
	return out
}

// ChartSpec 单个图表定义。真实 LLM 的形态漂移（type 写成 donut/bar_chart、
// 数值写成 "62.4%"）在 UnmarshalJSON 内归一——畸形只损失该图表本身，
// 绝不影响整份报告解析（宽容留给格式，拦截留给白名单）。
type ChartSpec struct {
	Type   string        `json:"type"` // pie|line|bar|topo（空=无效 spec，调用方跳过）
	Title  string        `json:"title,omitempty"`
	Unit   string        `json:"unit,omitempty"`
	Items  []ChartItem   `json:"items,omitempty"`
	Series []ChartSeries `json:"series,omitempty"`
	Nodes  []ChartNode   `json:"nodes,omitempty"` // type=topo 用
	Edges  []ChartEdge   `json:"edges,omitempty"` // type=topo 用
}

// UnmarshalJSON 容错解码：type 漂移归一、数值字符串化容忍、无效数据点丢弃。
// 解析失败一律返回 nil 并置空 spec——图表是锦上添花，不能成为报告的故障点。
func (c *ChartSpec) UnmarshalJSON(data []byte) error {
	*c = ChartSpec{}
	var raw struct {
		Type   *string          `json:"type"`
		Title  *string          `json:"title"`
		Unit   *string          `json:"unit"`
		Items  []map[string]any `json:"items"`
		Series []map[string]any `json:"series"`
		Nodes  []map[string]any `json:"nodes"`
		Edges  []map[string]any `json:"edges"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	if raw.Title != nil {
		c.Title = *raw.Title
	}
	if raw.Unit != nil {
		c.Unit = *raw.Unit
	}
	hasNodes, hasEdges := len(raw.Nodes) > 0, len(raw.Edges) > 0
	c.Type = normalizeChartType(raw.Type, len(raw.Items) > 0, len(raw.Series) > 0, hasNodes, hasEdges)
	switch c.Type {
	case "pie":
		for _, m := range raw.Items {
			v, ok := chartFloat(chartField(m, "value", "percent", "v"))
			if !ok {
				continue
			}
			c.Items = append(c.Items, ChartItem{Label: chartText(chartField(m, "label", "name")), Value: v})
		}
	case "line", "bar":
		for _, sm := range raw.Series {
			s := ChartSeries{Label: chartText(chartField(sm, "label", "name"))}
			points, _ := sm["points"].([]any)
			for _, p := range points {
				pm, ok := p.(map[string]any)
				if !ok {
					continue
				}
				pv, ok := chartFloat(chartField(pm, "v", "value"))
				if !ok {
					continue
				}
				s.Points = append(s.Points, ChartPoint{T: chartText(chartField(pm, "t", "time", "label")), V: pv})
			}
			if len(s.Points) > 0 {
				c.Series = append(c.Series, s)
			}
		}
	case "topo":
		c.Nodes = chartNodes(raw.Nodes)
		c.Edges = chartEdges(raw.Edges)
	}
	// bar+items 漂移（bar_chart 配 items 是真实 LLM 常见形态）：类目数据转单系列，数据不丢。
	if c.Type == "bar" && len(c.Series) == 0 {
		pts := make([]ChartPoint, 0, len(raw.Items))
		for _, m := range raw.Items {
			v, ok := chartFloat(chartField(m, "value", "percent", "v"))
			if !ok {
				continue
			}
			pts = append(pts, ChartPoint{T: chartText(chartField(m, "label", "name")), V: v})
		}
		if len(pts) > 0 {
			c.Series = append(c.Series, ChartSeries{Points: pts})
		}
	}
	return nil
}

// normalizeChartType 类型归一：pie/donut→pie、line/trend/timeseries→line、
// bar/bar_chart/column/histogram→bar、topology/architecture/deployment→topo；
// 缺失或未知时按数据形态推断（nodes+edges→topo、有 items→pie、有 series→line、
// 仅 nodes→topo），全无为空。
func normalizeChartType(t *string, hasItems, hasSeries, hasNodes, hasEdges bool) string {
	s := strings.ToLower(strings.TrimSpace(pointerText(t)))
	switch {
	case strings.Contains(s, "pie") || strings.Contains(s, "donut"):
		return "pie"
	case strings.Contains(s, "bar") || strings.Contains(s, "column") || strings.Contains(s, "histogram"):
		return "bar"
	case strings.Contains(s, "line") || strings.Contains(s, "trend") ||
		strings.Contains(s, "timeseries") || strings.Contains(s, "time_series"):
		return "line"
	case chartTypeTopo(s):
		return "topo"
	case hasNodes && hasEdges:
		return "topo"
	case hasItems:
		return "pie"
	case hasSeries:
		return "line"
	case hasNodes:
		return "topo"
	}
	return ""
}

// chartTypeTopo 拓扑类别名：整词别名集合 + 含 topo/拓扑 的包含匹配
// （"paragraph" 这类意外含 graph 的词不命中——graph 只整词收）。
func chartTypeTopo(s string) bool {
	switch s {
	case "topo", "topology", "graph", "arch", "architecture", "deployment", "deploy",
		"dependency", "dependencies", "flow", "flowchart", "tree",
		"拓扑", "拓扑图", "架构", "架构图", "部署", "部署图", "依赖":
		return true
	}
	return strings.Contains(s, "topo") || strings.Contains(s, "拓扑")
}

func pointerText(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// chartField 键名回退取值（模型常把 value 写在 percent/v 等键下）。
func chartField(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return nil
}

func chartText(v any) string {
	s, _ := coerceString(v)
	return s
}

// chartFloat 数值容错：数字直接收；字符串剥 % 与空白后 ParseFloat；
// 非有限值（NaN/Inf）视为无效。
func chartFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, isFiniteFloat(t)
	case string:
		s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(t), "%"))
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		return f, isFiniteFloat(f)
	}
	return 0, false
}

func isFiniteFloat(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// 合议三值裁决（verdict-judge 专属；spec 2026-09-15-verdict-judge-design §6）。
const (
	VerdictAdopt   = "adopt"
	VerdictDispute = "dispute"
	VerdictReject  = "reject"
)

var stanceAll = map[string]bool{VerdictAdopt: true, VerdictDispute: true, VerdictReject: true}

// VerdictItem 合议对单份专家报告的裁决。
type VerdictItem struct {
	Agent  string `json:"agent"`
	Stance string `json:"stance"` // adopt|dispute|reject
	Reason string `json:"reason,omitempty"`
}

// Verdicts 宽容解码（仿 ChartSpec）：stance 非法或 agent 为空的条目丢弃，绝不影响整报解析。
type Verdicts []VerdictItem

func (v *Verdicts) UnmarshalJSON(data []byte) error {
	var raw []VerdictItem
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil // 形态不是数组等畸形：整体放弃，不炸报告
	}
	out := make(Verdicts, 0, len(raw))
	for _, it := range raw {
		if it.Agent == "" || !stanceAll[it.Stance] {
			continue
		}
		out = append(out, it)
	}
	*v = out
	return nil
}

// Report 统一报告协议（所有专业/流程/治理层 agent 的最终消息）。
type Report struct {
	AgentName      string      `json:"agent_name"`
	Domain         string      `json:"domain"`
	Symptom        string      `json:"symptom"` // 首句须含「检测对象：」标注
	Conclusion     string      `json:"conclusion"`
	Evidence       []Evidence  `json:"evidence,omitempty"`
	Charts         []ChartSpec `json:"charts,omitempty"` // 可视化附件（占比→pie、时序→line、对比→bar、部署/依赖→topo），畸形由 ChartSpec 容错
	Impact         string      `json:"impact,omitempty"`
	Recommendation *Rec        `json:"recommendation,omitempty"`
	RequestType    string      `json:"request_type,omitempty"` // 细粒度动作类别（风险分级用）
	Risk           string      `json:"risk,omitempty"`
	Rollback       string      `json:"rollback,omitempty"`
	RollbackSteps  StringList  `json:"rollback_steps,omitempty"`
	NeedsFollowup  StringList  `json:"needs_followup,omitempty"`
	Confidence     string      `json:"confidence"`         // high|medium|low
	Verdicts       Verdicts    `json:"verdicts,omitempty"` // 合议裁决（workflow/verdict-judge 专属）
	Summary        string      `json:"summary"`
	Scope          string      `json:"scope,omitempty"`    // in|out（kyaiops 扩展字段）
	Redirect       string      `json:"redirect,omitempty"` // scope=out 时的目标 slug，仅一层
	Decision       string      `json:"decision,omitempty"` // pending_approval|approved|rejected
	ExecutedSteps  StringList  `json:"executed_steps,omitempty"`
}

var (
	fenceRe = regexp.MustCompile("(?s)^```(?:json)?\\s*(.*?)```\\s*$")
	// reportKeyRe 形如统一报告的快速判定（与 kyaiops-filter.js 同判据）。
	reportKeyRe = regexp.MustCompile(`"(agent_name|domain|conclusion|recommendation|confidence)"`)

	actionWhitelist = map[string]bool{ActionKillAndRestart: true, ActionTune: true, ActionNone: true}
	confidenceAll   = map[string]bool{ConfidenceHigh: true, ConfidenceMedium: true, ConfidenceLow: true}
	decisionAll     = map[string]bool{DecisionPending: true, DecisionApproved: true, DecisionRejected: true}
	scopeAll        = map[string]bool{"in": true, "out": true}

	// decisionNoneSynonyms 自造"无决策"枚举容错（实弹：模型输出 decision="hold"）：
	// 这些同义词归一为空串（decision 可选，无决策语义）；其余非法值保留由 Validate 拦截。
	// "info"（实弹 2026-09-09：巡检类 agent 用 info 表达"仅告知，无决策"）同此归一。
	// 2026-09-09 复盘扩充：目标机不可达/平台不匹配时专家自述无法给出决策
	// （host_unreachable/platform_mismatch_stop/degraded/awaiting_input…）——这些诚实信号
	// 曾被全量拦截成"5 连违约"；decision 无治理语义，真正闸门在 action+requires_approval。
	decisionNoneSynonyms = map[string]bool{
		"hold": true, "none": true, "unknown": true, "na": true, "n/a": true,
		"no_action": true, "defer": true, "observe": true, "hold_off": true,
		"info": true, "informational": true,
		"degraded": true, "blocked": true, "skipped": true, "not_applicable": true,
		"host_unreachable": true, "unreachable": true, "host_unresolvable": true,
		"platform_mismatch": true, "platform_mismatch_stop": true, "platform_unsupported": true,
		"cannot_collect": true, "collection_blocked": true, "collection_failed": true,
		"awaiting_input": true, "awaiting_info": true, "need_input": true,
		"need_more_info": true, "clarification_needed": true, "needs_clarification": true,
		"escalate": true, "escalated": true, "escalation": true, // 实弹 2026-09-10：平台无工具可用时表达"转人工升级"，无自动决策语义
	}

	// slugRe executed_steps 须为纯 slug（禁 ✓/✗/(命中) 等符号标记——AGENTS.md 协议规则）。
	slugRe = regexp.MustCompile(`^(workflow|specialists|platform|compliance)/[\w-]+$`)
)

// IsConfidenceValid 合议触发门用（scheduler 层过滤无效报告）。
func IsConfidenceValid(c string) bool { return confidenceAll[c] }

// decisionProse 散文判据：小写化后仍含 [a-z0-9_-] 之外字符（空格/中文/标点）即非枚举词。
func decisionProse(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-'
	}) >= 0
}

// rawRequiresApproval 从归一化前的 recommendation 原始 map 判定 requires_approval 真值
// （bool / 字符串 "true" 双形态；结构缺失或不可判 → false）。decision 归一在字段游走期
// 执行，map 迭代序不定，兄弟字段必须自带解析、不依赖先后的归一结果。
func rawRequiresApproval(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	switch t := m["requires_approval"].(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true")
	default:
		return false
	}
}
