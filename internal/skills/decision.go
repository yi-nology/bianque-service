// 决策式加载适配层：把技能库适配成 agentkit skill.Provider（渐进披露）——
// 系统提示只注入清单（名+描述），LLM 经 use_skill 工具按需取全文。
// 不用 agentkit 的 FileProvider：它单根目录且缓存假定进程内不变，与领域包
// 多前缀布局（<包>/skills/ + _shared/skills/）和 reload 热替换都冲突——
// 这里的 Resolve/ListSkills 始终读当前快照库。
package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	akskill "git.enjoye.top/enjoydream/agentkit/skill"
)

// DecisionProvider agentkit 决策式加载的 Provider 适配（无状态，持有当前快照库）。
type DecisionProvider struct {
	Lib *Library
}

// Resolve 取技能正文（剥 frontmatter）+ 描述；checksum 防内容漂移难排查（agentkit 语义）。
func (p DecisionProvider) Resolve(_ context.Context, ref akskill.Ref) (*akskill.Skill, error) {
	if p.Lib == nil {
		return nil, fmt.Errorf("技能库未装配")
	}
	e, ok := p.Lib.byName[ref.Name]
	if !ok {
		return nil, fmt.Errorf("技能 %q 不存在", ref.Name)
	}
	sum := sha256.Sum256([]byte(e.body))
	return &akskill.Skill{
		Name:        ref.Name,
		Description: e.meta.Description,
		Content:     e.body,
		Checksum:    hex.EncodeToString(sum[:])[:16],
	}, nil
}

// ListSkills 全库元数据（渐进披露清单；不含正文）。
func (p DecisionProvider) ListSkills(_ context.Context) ([]akskill.Meta, error) {
	if p.Lib == nil {
		return nil, nil
	}
	out := make([]akskill.Meta, 0, len(p.Lib.byName))
	for n, e := range p.Lib.byName {
		out = append(out, akskill.Meta{Name: n, Title: e.meta.Name, Description: e.meta.Description})
	}
	return out, nil
}

// CanonicalName 别名归一：frontmatter name（展示名）→ 目录名（规范引用名）——
// 模型回填 use_skill 时可能用清单里的展示名。
func (p DecisionProvider) CanonicalName(name string) (string, bool) {
	if p.Lib == nil {
		return "", false
	}
	for n, e := range p.Lib.byName {
		if e.meta.Name == name {
			return n, true
		}
	}
	return "", false
}
