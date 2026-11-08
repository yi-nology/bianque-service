package promptsurface

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Baseline 逐单元预算基线（缺省 docs/prompt-budget.tsv）。
//
// 为什么用 TSV 而不是 YAML：这是**数据不是策略**（容差与绝对上限在代码里），
// 数据用最笨的格式最不容易在 review 里被静默改写；也让「只改了哪个数字」在
// diff 里一眼可见。
type Baseline struct {
	Values map[string]int
	Order  []string // 文件内登记顺序（写回时保持，diff 只显示真正变化）
}

// NewBaseline 空基线。
func NewBaseline() *Baseline {
	return &Baseline{Values: map[string]int{}}
}

// Get 取基线值；未登记时 ok=false。
func (b *Baseline) Get(key string) (int, bool) {
	if b == nil {
		return 0, false
	}
	v, ok := b.Values[key]
	return v, ok
}

// Set 登记/更新一个值。
func (b *Baseline) Set(key string, bytes int) {
	if _, ok := b.Values[key]; !ok {
		b.Order = append(b.Order, key)
	}
	b.Values[key] = bytes
}

// Delete 删除一个条目（幽灵条目清理）。
func (b *Baseline) Delete(key string) {
	delete(b.Values, key)
	for i, k := range b.Order {
		if k == key {
			b.Order = append(b.Order[:i], b.Order[i+1:]...)
			return
		}
	}
}

// Keys 全部登记键（写回顺序：文件内顺序优先，新键按字典序追加在末尾，
// 保证两次同样输入产出同样文件）。
//
// nil 安全：Check 的文档承诺「base 可为 nil（等价空基线）」，而此处是那条
// 承诺唯一的解引用点——不 nil 检查，空基线会以 panic 的形式出现，
// 看起来像门禁崩了，而不是「没有基线」。
func (b *Baseline) Keys() []string {
	if b == nil {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(b.Values))
	for _, k := range b.Order {
		if _, ok := b.Values[k]; !ok || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	rest := make([]string, 0)
	for k := range b.Values {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// ParseBaseline 解析基线文件内容。
//
// 格式：每行 "key<TAB>bytes"；空行与 # 开头的注释行忽略。任何一行不符合契约都
// 记一条 baseline-schema 违规——**基线文件坏了不能当成空基线**，否则整份判据
// 静默失效（「配置读不懂就当没配」是本仓反复踩过的失效形态）。
func ParseBaseline(raw []byte) (*Baseline, []Violation) {
	b := NewBaseline()
	var vs []Violation
	for i, line := range strings.Split(string(raw), "\n") {
		ln := i + 1
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "	")
		key = strings.TrimSpace(key)
		if !ok {
			vs = append(vs, Violation{Rule: RuleBaselineSchema, Key: key,
				Detail: fmt.Sprintf("第 %d 行缺少 TAB 分隔（应为 key<TAB>bytes）", ln)})
			continue
		}
		if key == "" {
			vs = append(vs, Violation{Rule: RuleBaselineSchema, Key: key,
				Detail: fmt.Sprintf("第 %d 行 key 为空", ln)})
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil || n < 0 {
			vs = append(vs, Violation{Rule: RuleBaselineSchema, Key: key,
				Detail: fmt.Sprintf("第 %d 行字节数非法 %q（应为非负整数）", ln, strings.TrimSpace(val))})
			continue
		}
		if _, dup := b.Values[key]; dup {
			vs = append(vs, Violation{Rule: RuleBaselineSchema, Key: key,
				Detail: fmt.Sprintf("第 %d 行重复登记（同一 key 只能出现一次）", ln)})
			continue
		}
		b.Set(key, n)
	}
	return b, vs
}

// Render 渲染基线文件（含文件头注释；写回与初始生成共用）。
func (b *Baseline) Render(header string) []byte {
	var sb strings.Builder
	sb.WriteString(header)
	for _, k := range b.Keys() {
		sb.WriteString(k)
		sb.WriteString("\t")
		sb.WriteString(strconv.Itoa(b.Values[k]))
		sb.WriteString("\n")
	}
	return []byte(sb.String())
}

// Tolerance 基线容差：max(基线×TolRatio, TolFloor)。
//
// 两个分量的分工：相对分量让「本来就很大的提示词」有与体量相称的增补空间；
// 绝对地板让小文件（几百字节的保留段）不会被一个词的红线卡死。
func Tolerance(base int) int {
	rel := int(float64(base) * TolRatio)
	if rel < TolFloor {
		return TolFloor
	}
	return rel
}

// Allowed 该单元允许的最大字节数。
func Allowed(base int) int { return base + Tolerance(base) }
