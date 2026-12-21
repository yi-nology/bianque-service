package runner

// LLM 报告输出的形态宽容归一（宿主侧，r6 实弹根修）。
//
// 内核 protocol.ParseReport/ParseLLMReport 对「语法损坏」有修复通道（栅栏/散文/
// 尾逗号/缺值…），但三类**合法 JSON 但形态偏离协议**的输出不在修复面内，r6 Qwen4
// 实弹 5 份违规全部命中同一族：
//
//  1. evidence 写成字符串数组（["cmd → result", …] 4 例）——Evidence.UnmarshalJSON
//     期望对象，整份报告解码失败 ⇒ ErrNotReport；
//  2. 首跑/重试两份完整报告被首尾拼接（2 对象 1 例）——顶层多值，直解失败；ExtractObject
//     只取第一个对象且其 evidence 同样是字符串数组 ⇒ ErrNotReport；
//  3. decision:"none"（1 例）——解析成功但 Validate 判词表外 critical，重试被守卫拦下。
//  4. impact 写成对象（2026-12-21 43 实弹：{"impact":{"impact_scopes":[...]}}）——
//     Impact 是顶层 string 字段、impact_scopes 是顶层数组，嵌层形态整份解码失败
//     ErrNotReport（协议重试模型仍同形 → step failed）。
//
// 归一**只收敛形态、不放过非法值**：evidence 字符串转对象（tool=evidence，snippet 原样
// 保留全文，含数据点由内核 warn 通道照常审计）；多对象取最后一个「像报告」的对象
// （实弹形态是修订稿在后）；decision 仅 none/null/无 这类「无决策」同义写法删字段
// （协议里「未声明」是合法态）；impact 对象抽出 impact_scopes 提顶层、文本字段还原
// 为字符串或删字段（optional）。词表外其它取值仍原样交 Validate 拒收。

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/yi-nology/goagent-kernel/protocol"
)

// reportShapeMarker 与内核 reportKeyRe 同判据：快速判定一个 JSON 对象「像报告」。
var reportShapeMarker = regexp.MustCompile(`"(agent_name|domain|conclusion|recommendation|confidence)"`)

// normalizeLLMReportShapes 把模型输出归一为内核可直解的单个报告 JSON 文本。
// 无需改写时原样返回 out（保留内核自己的围栏/散文修复语义，零行为漂移）。
func normalizeLLMReportShapes(out string) string {
	objs := scanTopLevelObjects(out)
	if len(objs) == 0 {
		return out
	}
	chosen := ""
	for i := len(objs) - 1; i >= 0; i-- {
		if reportShapeMarker.MatchString(objs[i]) {
			chosen = objs[i]
			break
		}
	}
	if chosen == "" {
		return out
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(chosen), &m); err != nil || m == nil {
		return out
	}
	changed := len(objs) > 1 || strings.TrimSpace(chosen) != strings.TrimSpace(out)

	// 1) evidence 字符串数组 → 证据对象数组。
	if raw, ok := m["evidence"]; ok {
		var ev []json.RawMessage
		if err := json.Unmarshal(raw, &ev); err == nil {
			evChanged := false
			for i, it := range ev {
				var s string
				if err := json.Unmarshal(it, &s); err != nil {
					continue
				}
				b, merr := json.Marshal(map[string]string{"tool": "evidence", "snippet": s})
				if merr != nil {
					continue
				}
				ev[i] = b
				evChanged = true
			}
			if evChanged {
				if b, merr := json.Marshal(ev); merr == nil {
					m["evidence"] = b
					changed = true
				}
			}
		}
	}

	// 2) decision 的「无决策」同义写法 → 删字段（未声明为合法态）。
	if raw, ok := m["decision"]; ok {
		var dv string
		if err := json.Unmarshal(raw, &dv); err == nil && dv != "" &&
			!protocol.IsDecisionValid(dv) && isNoneLikeDecision(dv) {
			delete(m, "decision")
			changed = true
		}
	}

	// 3) impact 写成对象/数组（2026-12-21 43 实弹两形态：
	//   a. 报告把顶层 impact_scopes 嵌进 impact={"impact_scopes":[...]}；
	//   b. cec-ds-flash 写 "impact":[]（空数组）或字符串数组。
	// Impact 是 string 字段 ⇒ 整份报告解码失败 ErrNotReport，协议重试模型仍写同形。
	// 对象：抽出 impact_scopes 提到顶层（仅当顶层未声明），impact 取对象内文本字段，
	// 否则删字段；数组：空数组删字段（未声明），字符串数组 join 成字符串。
	// impact 是 optional 字段（空=未声明），形态收敛后信息不丢（scopes 归位）。
	if raw, ok := m["impact"]; ok {
		var obj map[string]json.RawMessage
		var arr []json.RawMessage
		switch {
		case json.Unmarshal(raw, &obj) == nil && obj != nil:
			if scopesRaw, has := obj["impact_scopes"]; has {
				if _, topHas := m["impact_scopes"]; !topHas {
					m["impact_scopes"] = scopesRaw
				}
				delete(obj, "impact_scopes")
			}
			text := ""
			for _, k := range []string{"text", "summary", "description", "impact"} {
				if r, has := obj[k]; has {
					if err := json.Unmarshal(r, &text); err == nil && strings.TrimSpace(text) != "" {
						break
					}
					text = ""
				}
			}
			if strings.TrimSpace(text) != "" {
				if b, merr := json.Marshal(text); merr == nil {
					m["impact"] = b
				} else {
					delete(m, "impact")
				}
			} else {
				delete(m, "impact")
			}
			changed = true
		case json.Unmarshal(raw, &arr) == nil:
			parts := make([]string, 0, len(arr))
			allStrings := true
			for _, it := range arr {
				var s string
				if err := json.Unmarshal(it, &s); err != nil {
					allStrings = false
					break
				}
				if strings.TrimSpace(s) != "" {
					parts = append(parts, strings.TrimSpace(s))
				}
			}
			switch {
			case len(parts) == 0:
				delete(m, "impact")
			case allStrings:
				if b, merr := json.Marshal(strings.Join(parts, "；")); merr == nil {
					m["impact"] = b
				} else {
					delete(m, "impact")
				}
			default:
				delete(m, "impact")
			}
			changed = true
		}
	}

	if !changed {
		return out
	}
	b, err := json.Marshal(m)
	if err != nil {
		return out
	}
	return string(b)
}

// isNoneLikeDecision 判定词表外的「无决策」同义写法。非此类取值（如自由文本
// "先观察"）不归一，交 Validate 拒收并触发自纠重试。
func isNoneLikeDecision(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "none", "null", "nil", "no", "n/a", "na", "无", "不适用":
		return true
	}
	return false
}

// scanTopLevelObjects 从任意文本中按大括号配平（字符串/转义感知）扫描全部顶层
// JSON 对象原始串。允许前后散文/围栏/对象间空白——json.Decoder 遇前置散文即停，
// 不够宽容；这里只负责切出候选对象，合法性仍由 json.Unmarshal 判定。
func scanTopLevelObjects(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		depth, inStr, esc := 0, false, false
		end := -1
		for j := i; j < len(s); j++ {
			c := s[j]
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
					end = j
				}
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return out // 未闭合对象之后不会有完整对象
		}
		out = append(out, s[i:end+1])
		i = end
	}
	return out
}
