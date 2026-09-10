package agents

import "sync/atomic"

// Plugboard 专家插拔视图（登记 slug → 是否启用）。并发安全；nil 指针=全启用
// （未接插拔的测试/装配路径零成本兼容）。未登记 slug 视为启用——注册表校验才是它的
// 错误路径，插拔视图不越权拦截。
type Plugboard struct {
	v atomic.Pointer[map[string]bool] // value: slug → enabled
}

// NewPlugboard 构造：all=登记 slug 全集；disabled=被禁集合（含已卸载 slug 时忽略）。
func NewPlugboard(all []string, disabled map[string]bool) *Plugboard {
	m := make(map[string]bool, len(all))
	for _, s := range all {
		m[s] = true
	}
	for s := range disabled {
		if _, ok := m[s]; ok {
			m[s] = false
		}
	}
	p := &Plugboard{}
	p.v.Store(&m)
	return p
}

// Enabled 是否启用。
func (p *Plugboard) Enabled(slug string) bool {
	if p == nil {
		return true
	}
	if m := p.v.Load(); m != nil {
		if en, ok := (*m)[slug]; ok {
			return en
		}
	}
	return true
}

// Disabled 被禁 slug 列表（剔除已不在册的漂移项）。
func (p *Plugboard) Disabled() []string {
	var out []string
	if m := p.v.Load(); m != nil {
		for s, en := range *m {
			if !en {
				out = append(out, s)
			}
		}
	}
	return out
}
