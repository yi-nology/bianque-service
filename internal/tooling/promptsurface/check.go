package promptsurface

import (
	"fmt"
	"regexp"
	"strings"
)

// Violation 一条门禁违规。
type Violation struct {
	Rule   string // 判据名（Rule* 常量）
	Key    string // 命中的单元（agent slug 或保留键）
	Detail string // 人话说明（含行号/字节数；不是模型可见文本的一部分）
}

func (v Violation) String() string {
	return fmt.Sprintf("[%s] %s: %s", v.Rule, v.Key, v.Detail)
}

// asciiMarkers 未完成标记（ASCII 形态）。
//
// 用 \b 词边界：提示词里出现 "TODO" 就是「这里还没写完」；而作为更长词的一部分
// （例如编码 TODOLIST）不是标记。**刻意只认大写**——小写 todo 常出现在示例命令里，
// 那是内容不是标记。
var asciiMarkers = regexp.MustCompile(`\b(TODO|FIXME|TBD|WIP|XXX)\b`)

// cjkMarkers 未完成标记（中文形态）。
//
// **「占位」不在此列**：seed 里有 6 处正当用法（「token 一律占位引用」），
// 把它当标记是假红（见包文档）。
var cjkMarkers = []string{"待补充", "待定", "待填"}

// templateOpen 未渲染模板的左括号。prompt 面没有渲染器，{{x}} 只会原样进模型。
const templateOpen = "{{"

// Check 执行全部判据。
//
// 入参 base 可为 nil（等价空基线）：此时所有单元都走「未登记基线」分支——
// 门禁在基线缺失时仍然会红，不会因为读不到基线就变成「没有约束」。
func Check(s *Surface, base *Baseline) []Violation {
	var vs []Violation
	if s == nil {
		return []Violation{{Rule: RuleEmptyScan, Detail: "度量结果为空（扫描未执行或加载失败）"}}
	}
	if len(s.Agents()) == 0 {
		vs = append(vs, Violation{Rule: RuleEmptyScan,
			Detail: "一个 kind=llm agent 都没扫到——扫描面失效不能表现为通过（检查 seed 布局或 -dir）"})
	}
	present := map[string]bool{}
	for _, e := range s.Entries {
		present[e.Key] = true
		vs = append(vs, checkText(e)...)
		vs = append(vs, checkIncludes(e)...)
		vs = append(vs, checkBudget(e, base)...)
	}
	for _, k := range base.Keys() {
		if !present[k] {
			vs = append(vs, Violation{Rule: RuleBaselineGhost, Key: k,
				Detail: "基线登记了但模型可见文本面里没有这个单元（agent 已改名/删除 ⇒ 删掉该行；" +
					"幽灵条目会让 budget 判据对它空转）"})
		}
	}
	return vs
}

// checkText 文本内容两条判据（marker / template）。
func checkText(e Entry) []Violation {
	var vs []Violation
	for _, m := range asciiMarkers.FindAllStringIndex(e.Text, -1) {
		vs = append(vs, Violation{Rule: RuleMarker, Key: e.Key,
			Detail: fmt.Sprintf("第 %d 行含未完成标记 %q（会原样进模型）", lineOf(e.Text, m[0]), e.Text[m[0]:m[1]])})
	}
	for _, m := range cjkMarkers {
		for idx := 0; ; {
			j := strings.Index(e.Text[idx:], m)
			if j < 0 {
				break
			}
			at := idx + j
			vs = append(vs, Violation{Rule: RuleMarker, Key: e.Key,
				Detail: fmt.Sprintf("第 %d 行含未完成标记 %q（会原样进模型）", lineOf(e.Text, at), m)})
			idx = at + len(m)
		}
	}
	if n := strings.Count(e.Text, templateOpen); n > 0 {
		vs = append(vs, Violation{Rule: RuleTemplate, Key: e.Key,
			Detail: fmt.Sprintf("含 %d 处未渲染模板 %svar}}（prompt 面没有渲染器，会原样进上下文）", n, templateOpen)})
	}
	return vs
}

// checkIncludes prompt_includes 的重复注入。
func checkIncludes(e Entry) []Violation {
	if e.PromptFile == "" && len(e.Includes) == 0 {
		return nil
	}
	var vs []Violation
	seen := map[string]string{}
	if p := normalizeInclude(e.PromptFile); p != "" {
		seen[p] = "主文件"
	}
	for _, inc := range e.Includes {
		k := normalizeInclude(inc)
		if k == "" {
			continue
		}
		if prev, dup := seen[k]; dup {
			vs = append(vs, Violation{Rule: RuleDupInclude, Key: e.Key,
				Detail: fmt.Sprintf("%s 与 %s 是同一文件（同段文本会被注入两次）", inc, prev)})
			continue
		}
		seen[k] = inc
	}
	return vs
}

// checkBudget 预算判据。
func checkBudget(e Entry, base *Baseline) []Violation {
	if b, ok := base.Get(e.Key); ok {
		if allowed := Allowed(b); e.Bytes > allowed {
			return []Violation{{Rule: RuleBudget, Key: e.Key,
				Detail: fmt.Sprintf("%d 字节 > 基线 %d + 容差 %d = %d（涨了 %d）；"+
					"确需增补请跑 prompt-surface-check -update 显式抬基线",
					e.Bytes, b, Tolerance(b), allowed, e.Bytes-allowed)}}
		}
		return nil
	}
	if e.Bytes > NewAgentCeiling {
		return []Violation{{Rule: RuleBudget, Key: e.Key,
			Detail: fmt.Sprintf("%d 字节 > 未登记基线的绝对上限 %d；请在基线里显式登记一个值"+
				"（显式登记 = 人的决定，不是默认放行）", e.Bytes, NewAgentCeiling)}}
	}
	return []Violation{{Rule: RuleBaselineMissing, Key: e.Key,
		Detail: fmt.Sprintf("%d 字节，基线未登记（新增/改名的 agent 必须显式登记；"+
			"跑 prompt-surface-check -update）", e.Bytes)}}
}

// lineOf 字节偏移 → 行号（1 基）。报告里给行号而不是偏移，是为了能直接跳过去。
func lineOf(text string, idx int) int {
	if idx > len(text) {
		idx = len(text)
	}
	return 1 + strings.Count(text[:idx], "\n")
}
