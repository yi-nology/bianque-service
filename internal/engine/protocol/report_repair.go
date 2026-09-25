package protocol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// LLM 输出宽容解析与结构修复：栅栏剥离 → 散文抽 JSON → 五级修复 → 标量归一。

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
//
// maxReportInput 解析输入上限（实弹审计）：repair 通道对超大输入的多次整串处理是
// O(n·k)——2MB 已远超任何合法报告（max_output_tokens 上限约数百 KB），超限直接判非报告。
const maxReportInput = 2 << 20

func ParseReport(raw string) (*Report, error) {
	if len(raw) > maxReportInput {
		raw = raw[:maxReportInput]
	}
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
	// 修复产物整体降置信 low + 追加 warn：能救回结构但字段完整性已不可证（截断报告
	// 补括号后只剩 agent_name+confidence 的空壳曾以「解析成功」放行——实弹审计 Critical）。
	if repaired := repairJSON(candidate); repaired != candidate {
		if r, ok := tryParse(repaired); ok {
			return markRepaired(&r), nil
		}
	}
	// 提取通道：前缀散文/后缀散文包裹的 JSON 对象（"基于以上数据，输出统一报告：{...}供参考"）。
	if extracted := extractJSONObject(candidate); extracted != "" {
		if r, ok2 := tryParse(extracted); ok2 {
			return &r, nil
		}
		if r, ok2 := tryParse(repairJSON(extracted)); ok2 {
			return markRepaired(&r), nil
		}
	}
	return nil, ErrNotReport
}

// markRepaired 修复通道产物降级：置信钳 low（下游 verify/needs_review 语义承接）。
func markRepaired(r *Report) *Report {
	r.Confidence = ConfidenceLow
	return r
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
	s += closeBrackets(stack)
	return s
}

// 上一实现的逐次 `s += ...` 是 O(n·k) 整串拷贝——超大退化输入（{ 洪泛）会卡死会话协程
// （实弹审计发现）。改为一次性按栈深构造补全后缀。
func closeBrackets(stack []byte) string {
	if len(stack) == 0 {
		return ""
	}
	suffix := make([]byte, len(stack))
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			suffix[len(stack)-1-i] = '}'
		} else {
			suffix[len(stack)-1-i] = ']'
		}
	}
	return string(suffix)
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
			normalizeStringKey(m, k, v)
		case listKeys[k]:
			normalizeListKey(m, k, v)
		case k == "decision":
			normalizeDecision(m, k, v)
		case k == "scope":
			normalizeScope(m, k, v)
		case k == "charts":
			normalizeCharts(m, k, v)
		case k == "requires_execution" || k == "requires_approval":
			normalizeBoolField(m, k, v)
		case k == "evidence":
			normalizeEvidenceTools(m, k, v)
		}
		if sub, ok := v.(map[string]any); ok {
			walkNormalize(sub)
			fixRecommendationContradiction(sub)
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

// normalizeStringKey 字符串字段：标量 coerce；对象/数组形态（真实 LLM 会输出
// redirect:{"to":..,"reason":..}、conclusion 输出结构化条目数组）→ 扁平化为文本。
// 类型错会让整份报告 ErrNotReport，而内容本身完全成立——宁归一勿炸（实弹 2026-09-09）。
func normalizeStringKey(m map[string]any, k string, v any) {
	if s, ok := coerceString(v); ok {
		m[k] = s
	} else if flat, ok := flattenObject(v); ok {
		m[k] = flat
	} else if flat, ok := flattenList(v); ok {
		m[k] = flat
	}
}

// normalizeListKey 列表字段：标量形态 → needs_followup 布尔（无目标语义）→ 空数组，
// 其余标量 → 单元素数组；数组保持并做元素级 coerce。
func normalizeListKey(m map[string]any, k string, v any) {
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
		return
	}
	if arr, ok := v.([]any); ok {
		for i, item := range arr {
			if s, ok := coerceString(item); ok {
				arr[i] = s
			}
		}
	}
}

// normalizeDecision decision 归一：字符串 → 小写化；白名单（pending_approval/approved/
// rejected）保留；**其余任意值一律归空串（无决策）**。对象/数组形态（模型自造结构）→
// 删除键。2026-09-25 两轮 215 实弹（target_scope_mismatch_no_action/redirect）证明
// 逐词收录同义族是打地鼠——真模型持续自造诚实信号词（目标不匹配/转出/无判读对象…），
// 每个漏网词都让整份专项报告被拦、巡检聚合缺域。decision 本无治理语义（真正闸门在
// action+requires_approval，09-10 已裁定），未知值收敛为无决策零成本；Validate 的
// 白名单检查保留作直构报告后备防线。
func normalizeDecision(m map[string]any, k string, v any) {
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
			default:
				// 同义"无决策"词（hold/info/platform_mismatch…）与散文化表述、未知枚举形
				// ASCII 词同待遇：一律无决策（历史词族清单见 2026-09-09/10 实弹记录）。
				m[k] = ""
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
}

// normalizeScope scope 只认 in|out：枚举保留；其余任意形态（主机名/对象/数组）→ in
// （模型给出了检测对象）。
func normalizeScope(m map[string]any, k string, v any) {
	if s, ok := v.(string); ok && (s == "in" || s == "out") {
		m[k] = s
	} else {
		m[k] = "in"
	}
}

// normalizeCharts charts 非数组形态：单对象 → 包一层数组；字符串/数字等无结构数据 →
// 删除（图表可选，宁无勿炸——绝不能因附件形态让整份报告解析失败）。数组保持，元素级
// 漂移交给 ChartSpec.UnmarshalJSON。
func normalizeCharts(m map[string]any, k string, v any) {
	switch v.(type) {
	case []any:
	case map[string]any:
		m[k] = []any{v}
	default:
		delete(m, k)
	}
}

// normalizeBoolField 布尔字段：字符串 "true"/"false"、1/0 → bool（模型常见形态漂移）。
func normalizeBoolField(m map[string]any, k string, v any) {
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
}

// normalizeEvidenceTools 模型常用 "type" 键承载工具名 → 回退映射到 tool（tool 优先）。
func normalizeEvidenceTools(m map[string]any, k string, v any) {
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

// fixRecommendationContradiction recommendation 特判：steps 非空而 action=none 是语义
// 矛盾——有可运行步骤就必须走审批（action 规整为 tune），杜绝"带步骤却免审"。同步
// requires_approval=true（实弹审计 Critical）：只改 action 不改审批位时，approval=false
// 的报告被 Validate 判「可执行但未要求审批」直接整份拒掉（"必拒"而非注释宣称的
// "走审批"），而 approval=true 的查看类步骤会被提审。
func fixRecommendationContradiction(sub map[string]any) {
	if _, hasSteps := sub["steps"]; hasSteps {
		if arr, isArr := sub["steps"].([]any); isArr && len(arr) > 0 {
			if a, hasAction := sub["action"]; !hasAction || a == "none" {
				sub["action"] = "tune"
				sub["requires_approval"] = true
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
