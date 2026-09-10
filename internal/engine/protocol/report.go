// Package protocol 统一报告协议（PHASE1_PLAN §4.1）——类型即协议。
// Validate 的白名单语义与被替代的 kyaiops-filter.js 完全对齐：
// 执行类动作缺 requires_approval → 拦截；snippet 超长 → warn 放行（证据保真）；
// snippet 质量启发式判据与 check_consistency.py F 节同源。
// 本包只依赖标准库，保持引擎内零外部耦合。
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// SnippetMax evidence.snippet 长度上限；超长仅 warn 不截断（证据保真）。
const SnippetMax = 200

// recommendation.action 白名单（粗粒度枚举，hook/校验用）。
const (
	ActionKillAndRestart = "kill_and_restart"
	ActionTune           = "tune"
	ActionNone           = "none"
)

// 决策与置信枚举。
const (
	DecisionPending  = "pending_approval"
	DecisionApproved = "approved"
	DecisionRejected = "rejected"

	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

var (
	// ErrNotReport 输出不是统一报告 JSON（调用方降级读 markdown 主体，不阻塞）。
	ErrNotReport = errors.New("protocol: 输出不是统一报告 JSON")
	// ErrViolation schema 白名单违规（必须拦截，违规项经 errors.Join 附带）。
	ErrViolation = errors.New("protocol: 报告未通过 schema 白名单校验")
)

// StringList 容错字符串列表：真实 LLM 常把数组字段写成字符串（""/"单步描述"）。
// 解码容忍 string/array/null，编码输出标准数组——宽容留给格式、拦截留给白名单规则。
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

// ChartSpec 单个图表定义。真实 LLM 的形态漂移（type 写成 donut/bar_chart、
// 数值写成 "62.4%"）在 UnmarshalJSON 内归一——畸形只损失该图表本身，
// 绝不影响整份报告解析（宽容留给格式，拦截留给白名单）。
type ChartSpec struct {
	Type   string        `json:"type"` // pie|line（空=无效 spec，调用方跳过）
	Title  string        `json:"title,omitempty"`
	Unit   string        `json:"unit,omitempty"`
	Items  []ChartItem   `json:"items,omitempty"`
	Series []ChartSeries `json:"series,omitempty"`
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
	c.Type = normalizeChartType(raw.Type, len(raw.Items) > 0, len(raw.Series) > 0)
	switch c.Type {
	case "pie":
		for _, m := range raw.Items {
			v, ok := chartFloat(chartField(m, "value", "percent", "v"))
			if !ok {
				continue
			}
			c.Items = append(c.Items, ChartItem{Label: chartText(chartField(m, "label", "name")), Value: v})
		}
	case "line":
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
	}
	return nil
}

// normalizeChartType 类型归一：pie/donut→pie、line/trend/timeseries→line；
// 缺失或未知时按数据形态推断（有 items→pie、有 series→line），全无为空。
func normalizeChartType(t *string, hasItems, hasSeries bool) string {
	s := strings.ToLower(strings.TrimSpace(pointerText(t)))
	switch {
	case strings.Contains(s, "pie") || strings.Contains(s, "donut"):
		return "pie"
	case strings.Contains(s, "line") || strings.Contains(s, "trend") ||
		strings.Contains(s, "timeseries") || strings.Contains(s, "time_series"):
		return "line"
	case hasItems:
		return "pie"
	case hasSeries:
		return "line"
	}
	return ""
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

// Report 统一报告协议（所有专业/流程/治理层 agent 的最终消息）。
type Report struct {
	AgentName      string      `json:"agent_name"`
	Domain         string      `json:"domain"`
	Symptom        string      `json:"symptom"` // 首句须含「检测对象：」标注
	Conclusion     string      `json:"conclusion"`
	Evidence       []Evidence  `json:"evidence,omitempty"`
	Charts         []ChartSpec `json:"charts,omitempty"` // 可视化附件（占比→pie、时序→line），畸形由 ChartSpec 容错
	Impact         string      `json:"impact,omitempty"`
	Recommendation *Rec        `json:"recommendation,omitempty"`
	RequestType    string      `json:"request_type,omitempty"` // 细粒度动作类别（风险分级用）
	Risk           string      `json:"risk,omitempty"`
	Rollback       string      `json:"rollback,omitempty"`
	RollbackSteps  StringList  `json:"rollback_steps,omitempty"`
	NeedsFollowup  StringList  `json:"needs_followup,omitempty"`
	Confidence     string      `json:"confidence"` // high|medium|low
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

// snippet 质量启发式：任一命中即视为含具体数据点（模式集与 kyaiops-filter.js / check_consistency.py 同源）。
var snippetQuality = []*regexp.Regexp{
	regexp.MustCompile(`\d`),                                // 数字（92%、503、pid 1234）
	regexp.MustCompile(`\d{4}[-/]`),                         // 时间戳前缀
	regexp.MustCompile(`\b[A-Z]{2,}\b`),                     // 全大写错误码（ENOMEM/OOM/SEGV）
	regexp.MustCompile(`(?i)error|err|fail|fault|oom|segv`), // 错误关键字
	regexp.MustCompile(`(?i)pid|proc|进程`),                   // 进程标识
	regexp.MustCompile(`[=<>≥≤]|@T\d|:\s*\d`),               // 结构化标记
}

// ParseReport 解析模型输出为报告：
//  1. trim；2) 若整体被 ```json 栅栏包裹则剥离；3) 快速判定形如报告；
//  4. 标量归一化（真实 LLM 会在字符串位输出 bool/数字——统一转文本）；5) JSON 反序列化。
//     任何一步失败返回 ErrNotReport——调用方按失败兜底降级读 markdown 主体，不阻塞聚合。
func ParseReport(raw string) (*Report, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ErrNotReport
	}
	candidate := trimmed
	if m := fenceRe.FindStringSubmatch(trimmed); m != nil {
		candidate = strings.TrimSpace(m[1])
	}
	if !reportKeyRe.MatchString(candidate) {
		return nil, ErrNotReport
	}
	tryParse := func(candidate string) (Report, bool) {
		normalized, nerr := normalizeScalars(json.RawMessage(candidate))
		if nerr == nil {
			candidate = normalized
		}
		var r Report
		if err := json.Unmarshal([]byte(candidate), &r); err != nil {
			return Report{}, false
		}
		return r, true
	}
	if r, ok := tryParse(candidate); ok {
		return &r, nil
	}
	// 修复通道：模型常见语法损坏（无效转义 \|、尾逗号、未闭合括号）——修复后重试。
	if repaired := repairJSON(candidate); repaired != candidate {
		if r, ok := tryParse(repaired); ok {
			return &r, nil
		}
	}
	// 提取通道：前缀散文/后缀散文包裹的 JSON 对象（"基于以上数据，输出统一报告：{...}供参考"）。
	if extracted := extractJSONObject(candidate); extracted != "" {
		if r, ok2 := tryParse(extracted); ok2 {
			return &r, nil
		}
		if r, ok2 := tryParse(repairJSON(extracted)); ok2 {
			return &r, nil
		}
	}
	return nil, ErrNotReport
}

// extractJSONObject 提取文本中第一个平衡的 JSON 对象（字符串字面量感知；
// 未闭合则返回剩余文本由 repairJSON 补全括号）。无对象返回 ""。
func extractJSONObject(s string) string {
	start := strings.Index(s, "{")
	if start < 0 {
		return ""
	}
	depth, inStr, esc := 0, false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	// 未闭合（截断）：剪掉最后一个 '}' 之后的垃圾，剩余缺口交 repairJSON 补全。
	tail := s[start:]
	if i := strings.LastIndex(tail, "}"); i >= 0 {
		tail = tail[:i+1]
	}
	return tail
}

var (
	invalidEscapeRe = regexp.MustCompile(`\\([^"\\/bfnrtu])`)
	trailingCommaRe = regexp.MustCompile(`,\s*([}\]])`)
)

// repairJSON 轻量 JSON 修复：剥离非法转义（如 \| → |）、清除尾逗号。
// 只处理语法级损坏；语义归一化仍由 normalizeScalars 承担。
func repairJSON(s string) string {
	s = fixFullWidth(s)
	s = invalidEscapeRe.ReplaceAllString(s, "$1")
	s = trailingCommaRe.ReplaceAllString(s, "$1")
	// 补全未闭合括号（模型输出被截断的常见形态）；跳过字符串字面量内部。
	var stack []byte
	inStr, esc := false, false
	for _, c := range s {
		switch {
		case esc:
			esc = false
		case c == '\\' && inStr:
			esc = true
		case c == '"':
			inStr = !inStr
		case !inStr && (c == '{' || c == '['):
			stack = append(stack, byte(c))
		case !inStr && (c == '}' || c == ']'):
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			s += "}"
		} else {
			s += "]"
		}
	}
	return s
}

// fixFullWidth 结构位全角标点修复（字符串感知）：JSON 结构位置的 ，： 等（LLM 中文语境常见污染）
// 替换为 ASCII 结构符；字符串字面量内部原样保留。
func fixFullWidth(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inStr, esc := false, false
	for _, r := range s {
		if inStr {
			b.WriteRune(r)
			switch {
			case esc:
				esc = false
			case r == '\\':
				esc = true
			case r == '"':
				inStr = false
			}
			continue
		}
		switch r {
		case '"':
			inStr = true
			b.WriteRune(r)
		case '，':
			b.WriteByte(',')
		case '：':
			b.WriteByte(':')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// stringKeys / stringItemKeys / listKeys：已知字符串键、字符串项列表键（标量容错归一化的作用范围）。
var (
	stringKeys = map[string]bool{
		"agent_name": true, "domain": true, "symptom": true, "conclusion": true, "impact": true,
		"request_type": true, "risk": true, "rollback": true, "summary": true,
		"redirect": true, "confidence": true, // scope/decision 有专属归一化分支
		"tool": true, "snippet": true, "interpretation": true, "action": true,
	}
	listKeys = map[string]bool{
		"steps": true, "rollback_steps": true, "needs_followup": true, "executed_steps": true,
	}
)

// normalizeScalars 把字符串位的 bool/数字统一转成文本（宽容留给格式，拦截留给白名单）。
func normalizeScalars(raw json.RawMessage) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err // 非法 JSON 原样返回，走后续 Unmarshal 的标准报错
	}
	walkNormalize(m)
	out, err := json.Marshal(m)
	if err != nil {
		return string(raw), nil
	}
	return string(out), nil
}

func walkNormalize(m map[string]any) {
	for k, v := range m {
		switch {
		case stringKeys[k]:
			if s, ok := coerceString(v); ok {
				m[k] = s
			} else if flat, ok := flattenObject(v); ok {
				// 对象形态的字符串字段（真实 LLM 会输出 redirect:{"to":..,"reason":..}）→ 扁平化文本。
				m[k] = flat
			} else if flat, ok := flattenList(v); ok {
				// 数组形态的字符串字段（实弹 2026-09-09：conclusion 输出结构化条目数组
				// [{id,title,detail},...]）→ 序号拼接为一段结论文本。类型错会让整份报告
				// ErrNotReport，而内容本身完全成立——宁归一勿炸。
				m[k] = flat
			}
		case listKeys[k]:
			// 标量形态的列表字段：needs_followup 布尔（无目标语义）→ 空数组；其余标量 → 单元素数组。
			if _, isArr := v.([]any); !isArr {
				if s, ok := coerceString(v); ok {
					if k == "needs_followup" && (s == "true" || s == "false") {
						m[k] = []any{}
					} else if s != "" {
						m[k] = []any{s}
					} else {
						m[k] = []any{}
					}
				}
				continue
			}
			if arr, ok := v.([]any); ok {
				for i, item := range arr {
					if s, ok := coerceString(item); ok {
						arr[i] = s
					}
				}
			}
		case k == "decision":
			// decision 归一：字符串 → 小写化；白名单保留；同义"无决策"词 → 空串；其余非法值保留交 Validate 拦截。
			// 对象/数组形态（模型自造结构）→ 删除键（decision 可选，无决策语义）。
			switch v.(type) {
			case map[string]any, []any:
				delete(m, k)
			default:
				if s, ok := coerceString(v); ok {
					sd := strings.ToLower(strings.TrimSpace(s))
					switch {
					case decisionAll[sd]:
						m[k] = sd
					case sd == "pending": // 常见缩写（实弹：模型输出 "pending"）→ 规范枚举
						m[k] = DecisionPending
					case decisionNoneSynonyms[sd]:
						m[k] = ""
					case decisionProse(sd):
						// 散文化 decision（含空白/中文/标点等非枚举字符）→ 同归"无决策"
						// （实弹："采集受限，需人工检查"）。枚举空间的未知 ASCII 词仍拦截。
						m[k] = ""
					default:
						m[k] = sd
					}
					// 实弹 2026-09-10（macOS 只读检查）：模型把 pending_approval 当"待处理"用，
					// 而报告无审批语义（requires_approval 缺失）→ 撞 Validate 一致性红线，
					// 整份诚实的检查报告被拦。decision 本无治理语义（真正闸门在
					// action+requires_approval）：pending_approval 而无 requires_approval
					// 真值时归一为无决策，与自造枚举同待遇。Validate 的红线检查保留作
					// 直构报告的后备防线。
					if m[k] == DecisionPending && !rawRequiresApproval(m["recommendation"]) {
						m[k] = ""
					}
				}
			}
		case k == "scope":
			// scope 只认 in|out：枚举保留；其余任意形态（主机名/对象/数组）→ in（模型给出了检测对象）。
			if s, ok := v.(string); ok && (s == "in" || s == "out") {
				m[k] = s
			} else {
				m[k] = "in"
			}
		case k == "charts":
			// charts 非数组形态：单对象 → 包一层数组；字符串/数字等无结构数据 → 删除
			// （图表可选，宁无勿炸——绝不能因附件形态让整份报告解析失败）。
			switch v.(type) {
			case []any:
				// 数组保持，元素级漂移交给 ChartSpec.UnmarshalJSON。
			case map[string]any:
				m[k] = []any{v}
			default:
				delete(m, k)
			}
		case k == "requires_execution" || k == "requires_approval":
			// 布尔字段：字符串 "true"/"false"、1/0 → bool（模型常见形态漂移）。
			if s, ok := v.(string); ok {
				switch s {
				case "true":
					m[k] = true
				case "false":
					m[k] = false
				}
			} else if f, ok := v.(float64); ok {
				m[k] = f != 0
			}
		case k == "evidence":
			// 模型常用 "type" 键承载工具名 → 回退映射到 tool（tool 优先）。
			if arr, ok := v.([]any); ok {
				for _, item := range arr {
					if em, ok := item.(map[string]any); ok {
						if _, hasTool := em["tool"]; !hasTool {
							if t, hasType := em["type"]; hasType {
								em["tool"] = t
							}
						}
					}
				}
			}
		}
		if sub, ok := v.(map[string]any); ok {
			walkNormalize(sub)
			// recommendation 特判：steps 非空而 action=none 是语义矛盾——
			// 有可运行步骤就必须走审批（action 规整为 tune），杜绝"带步骤却免审"。
			if _, hasSteps := sub["steps"]; hasSteps {
				if arr, isArr := sub["steps"].([]any); isArr && len(arr) > 0 {
					if a, hasAction := sub["action"]; !hasAction || a == "none" {
						sub["action"] = "tune"
					}
				}
			}
		}
		if arr, ok := v.([]any); ok {
			for _, item := range arr {
				if sub, ok := item.(map[string]any); ok {
					walkNormalize(sub)
				}
			}
		}
	}
}

// coerceString bool/数字 → 文本；字符串原样；其余（nil/对象/数组）不处理。
func coerceString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case bool:
		return fmt.Sprintf("%t", t), true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	}
	return "", false
}

// flattenObject 已知字符串字段收到对象形态时的兜底归一化（宽容解析）：
// 按 key 字典序取各标量值拼为「v1；v2」文本（如 redirect:{"to":..,"reason":..}）。
// 全空对象返回 false（保持原样走标准报错）。
func flattenObject(v any) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if s, ok := coerceString(m[k]); ok && strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "；"), true
}

// flattenList 已知字符串字段收到数组形态时的兜底归一化（宽容解析）：
// 每项归一为文本后按「1. x；2. y」序号拼接为一段文字。结构化条目对象取
// title/detail（id/status 等元数据键忽略），无 title/detail 退回 flattenObject。
// 空数组/全空项返回 false（保持原样走标准报错）。
func flattenList(v any) (string, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(arr))
	for _, item := range arr {
		var s string
		if m, isMap := item.(map[string]any); isMap {
			title, _ := coerceString(m["title"])
			detail, _ := coerceString(m["detail"])
			switch {
			case title != "" && detail != "":
				s = title + "：" + detail
			case title != "":
				s = title
			case detail != "":
				s = detail
			default:
				s, _ = flattenObject(m)
			}
		} else {
			s, _ = coerceString(item)
		}
		if strings.TrimSpace(s) != "" {
			parts = append(parts, fmt.Sprintf("%d. %s", len(parts)+1, s))
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "；"), true
}

// Validate schema 白名单校验。
// 返回 warn 列表（snippet 超长/缺数据点/executed_steps 符号标记——放行，仅留痕）；
// 存在 critical 违规时返回包 joined error 的 ErrViolation（调用方必须拦截不传递）。
func (r *Report) Validate() ([]string, error) {
	var critical []string
	var warns []string

	// —— 必填与枚举 ——
	if strings.TrimSpace(r.Confidence) == "" {
		critical = append(critical, "confidence 缺失")
	} else if !confidenceAll[r.Confidence] {
		critical = append(critical, fmt.Sprintf("confidence 不在白名单: %q", r.Confidence))
	}
	if r.Decision != "" && !decisionAll[r.Decision] {
		critical = append(critical, fmt.Sprintf("decision 不在白名单: %q", r.Decision))
	}
	if r.Scope != "" && !scopeAll[r.Scope] {
		critical = append(critical, fmt.Sprintf("scope 不在白名单: %q", r.Scope))
	}
	if r.Scope == "out" && strings.TrimSpace(r.Redirect) == "" {
		critical = append(critical, "scope=out 时 redirect 必填")
	}

	// —— recommendation 白名单与治理铁律 ——
	if rec := r.Recommendation; rec != nil {
		isExec := rec.RequiresExecution || (rec.Action != "" && rec.Action != ActionNone)
		switch {
		case rec.Action != "" && !actionWhitelist[rec.Action]:
			critical = append(critical, fmt.Sprintf("action 不在白名单: %q", rec.Action))
		case isExec && !rec.RequiresApproval:
			critical = append(critical, "执行类动作 requires_approval 必须为 true")
		}
		// —— steps 执行契约（实弹 2026-09-08）：RealRun 逐步骤当 shell 命令执行，
		// 行动指南 JSON / 中文条目形态会"假成功"（exit=0 但什么都没执行）。一律 critical 拦截重试。
		for i, st := range rec.Steps.Std() {
			t := strings.TrimSpace(st)
			if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "【") {
				critical = append(critical,
					fmt.Sprintf("steps[%d] 非可执行命令形态（须为单条 shell 命令字符串，说明性内容放 needs_followup）", i))
			}
		}
	}

	// —— 审批决策一致性 ——
	if r.Decision == DecisionPending {
		if r.Recommendation == nil || !r.Recommendation.RequiresApproval {
			critical = append(critical, "decision=pending_approval 时 requires_approval 必须为 true")
		}
	}

	// —— evidence 蒸馏（warn 级：放行，留痕） ——
	// 长度按字符（rune）计——与 kyaiops-filter.js 的 JS length 同判据，AGENTS.md「snippet ≤200 字符」。
	for i, ev := range r.Evidence {
		if ev.Snippet == "" {
			continue
		}
		rlen := len([]rune(ev.Snippet))
		if rlen > SnippetMax {
			warns = append(warns, fmt.Sprintf(
				"evidence[%d].snippet 超长（%d 字符 > %d），agent 未充分蒸馏，原样保留", i, rlen, SnippetMax))
		}
		if rlen > 20 && !hasConcreteData(ev.Snippet) {
			warns = append(warns, fmt.Sprintf(
				"evidence[%d].snippet 可能缺少具体数据点（无数值/时间戳/错误码/进程名）: %.60q", i, ev.Snippet))
		}
	}

	// —— executed_steps 纯 slug（warn 级） ——
	for _, s := range r.ExecutedSteps {
		if !slugRe.MatchString(s) {
			warns = append(warns, fmt.Sprintf("executed_steps 含非 slug 项（禁符号标记）: %q", s))
		}
	}

	if len(critical) > 0 {
		return warns, fmt.Errorf("%w: %s", ErrViolation, strings.Join(critical, "；"))
	}
	return warns, nil
}

func hasConcreteData(s string) bool {
	for _, re := range snippetQuality {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// flattenSnippet 把证据关键行拍平为单行（模型常把多行 JSON 快照回填进 snippet，
// 原样内插会打断 markdown 列表且形似原始 JSON dump）；协议数据层保持原样（证据保真）。
func flattenSnippet(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// Render 用户可见 Markdown（大纲：标题→结论→证据要点→影响范围→方案与下一步→风险与回退→未决项与置信度）。
// JSON 仅内部协议——渲染结果禁止出现原始 JSON dump。
func Render(r *Report) string {
	var b strings.Builder
	title := r.AgentName
	if title == "" {
		title = "运维诊断报告"
	}
	fmt.Fprintf(&b, "## %s\n\n", title)
	if r.Symptom != "" {
		fmt.Fprintf(&b, "**现象**：%s\n\n", r.Symptom)
	}

	fmt.Fprintf(&b, "**结论**：%s\n\n", r.Conclusion)

	if len(r.Evidence) > 0 {
		b.WriteString("**证据要点**：\n\n")
		for _, ev := range r.Evidence {
			fmt.Fprintf(&b, "- [%s] %s", ev.Tool, ev.Interpretation)
			if ev.Snippet != "" {
				fmt.Fprintf(&b, "（关键行：%s）", flattenSnippet(ev.Snippet))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if r.Impact != "" {
		fmt.Fprintf(&b, "**影响范围**：%s\n\n", r.Impact)
	}

	if rec := r.Recommendation; rec != nil && rec.Action != ActionNone {
		fmt.Fprintf(&b, "**方案与下一步**（动作：%s）\n\n", rec.Action)
		for i, step := range rec.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, step)
		}
		b.WriteString("\n")
		switch r.Decision {
		case DecisionPending:
			b.WriteString("⏸ 该方案待审批确认后执行。\n\n")
		case DecisionApproved:
			b.WriteString("✅ 该方案已审批通过并进入执行。\n\n")
		case DecisionRejected:
			b.WriteString("❌ 该方案已驳回，需修订后重提。\n\n")
		}
	}

	if r.Risk != "" || r.Rollback != "" {
		b.WriteString("**风险与回退**：\n\n")
		if r.Risk != "" {
			fmt.Fprintf(&b, "- 风险：%s\n", r.Risk)
		}
		if r.Rollback != "" {
			fmt.Fprintf(&b, "- 回退：%s\n", r.Rollback)
		}
		b.WriteString("\n")
	}

	b.WriteString("**未决项与置信度**：\n\n")
	if len(r.NeedsFollowup) > 0 {
		fmt.Fprintf(&b, "- 待追加域：%s\n", strings.Join(r.NeedsFollowup, "、"))
	}
	fmt.Fprintf(&b, "- 置信度：%s\n", r.Confidence)
	if r.Summary != "" {
		fmt.Fprintf(&b, "- 小结：%s\n", r.Summary)
	}
	return b.String()
}
