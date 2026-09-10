// Package skills 技能资产加载（PHASE1_PLAN §8）：领域包内 SKILL.md + 按 name 注入。
// 平台化（spec 2026-09-10）：技能资产外置于 experts FS——`<包>/skills/<名>/SKILL.md`
// （包自带）与 `_shared/skills/<名>/SKILL.md`（平台共享），名字全局唯一；专家 agent.yaml
// 的 skills 列表跨包自由引用（引用存在性由 agents.LoadExperts 校验）。
// Phase① 采用静态注入（系统提示追加全文）；Phase② 接 agentkit skill 的 use_skill 决策式加载。
package skills

import (
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// SkillMeta 技能元数据（SKILL.md frontmatter，名册展示用）。
type SkillMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`  // static（默认，全文注入）| on_demand（决策式：目录+use_skill 按需加载）
	Source      string `json:"source"` // 来源（领域包名或 _shared）
	Path        string `json:"-"`      // SKILL.md 相对路径（mode 切换写回用；不外发）
}

const (
	// ModeStatic 静态注入：引用技能全文拼进系统提示（SOP/流程类技能适用）。
	ModeStatic = "static"
	// ModeOnDemand 决策式：系统提示只注入清单（名+描述），LLM 经 use_skill 工具按需取全文
	// （参考类/检测类技能适用，技能多/大时不撑爆系统提示）。
	ModeOnDemand = "on_demand"
)

// entry 单技能存储：full=全文（静态注入语义不变）；body=剥 frontmatter 正文（决策式 Content）。
type entry struct {
	full string
	body string
	meta SkillMeta
	path string // SKILL.md 相对路径
}

// Library 技能库（只读；内容 + 元数据）。
type Library struct {
	byName map[string]entry
}

// LoadFromFS 扫描领域包 FS 构建技能库：`_shared/skills/<名>/SKILL.md`（平台共享）与
// `<包>/skills/<名>/SKILL.md`（包自带）。名字取目录名，全局唯一。
func LoadFromFS(fsys fs.FS) (*Library, error) {
	lib := &Library{byName: map[string]entry{}}
	// sourceOf 前缀 → 来源名（_shared/skills → _shared；<包>/skills → <包>）。
	sourceOf := func(prefix string) string {
		return strings.TrimSuffix(prefix, "/skills")
	}
	collect := func(prefix string) error {
		sub, err := fs.ReadDir(fsys, prefix)
		if err != nil {
			return nil // 目录不存在=无技能，合法
		}
		for _, d := range sub {
			if !d.IsDir() {
				continue
			}
			name := d.Name()
			p := path.Join(prefix, name, "SKILL.md")
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				continue // 缺 SKILL.md 的目录不认作技能
			}
			if _, dup := lib.byName[name]; dup {
				return fmt.Errorf("技能名重复: %s（%s）", name, p)
			}
			meta, body, err := parseFrontmatter(name, string(data))
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			meta.Source = sourceOf(prefix)
			meta.Path = p
			lib.byName[name] = entry{full: string(data), body: body, meta: meta, path: p}
		}
		return nil
	}
	if err := collect(path.Join("_shared", "skills")); err != nil {
		return nil, err
	}
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), "_") {
			continue
		}
		if err := collect(path.Join(d.Name(), "skills")); err != nil {
			return nil, err
		}
	}
	return lib, nil
}

// parseFrontmatter 极简 frontmatter 解析（name/description/mode，行式 key: value）。
// 返回 元数据、剥离 frontmatter 的正文。mode 非法即报错（fail-fast，防静默降级注入语义）。
func parseFrontmatter(name, content string) (SkillMeta, string, error) {
	meta := SkillMeta{Name: name, Mode: ModeStatic}
	body := content
	if strings.HasPrefix(content, "---") {
		inner := content[3:]
		i := strings.Index(inner, "---")
		if i < 0 {
			return meta, body, fmt.Errorf("frontmatter 未闭合")
		}
		for _, line := range strings.Split(inner[:i], "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch strings.TrimSpace(k) {
			case "name":
				if v != "" {
					meta.Name = v
				}
			case "description":
				meta.Description = v
			case "mode":
				meta.Mode = v
			}
		}
		body = strings.TrimSpace(inner[i+3:])
	}
	if meta.Mode != ModeStatic && meta.Mode != ModeOnDemand {
		return meta, body, fmt.Errorf("mode 非法 %q（static|on_demand）", meta.Mode)
	}
	return meta, body, nil
}

// Get 取技能全文（含 frontmatter；静态注入语义不变）。
func (l *Library) Get(name string) (string, bool) {
	if l == nil {
		return "", false
	}
	e, ok := l.byName[name]
	return e.full, ok
}

// Body 取剥离 frontmatter 的正文（决策式 Content）。
func (l *Library) Body(name string) (string, bool) {
	if l == nil {
		return "", false
	}
	e, ok := l.byName[name]
	return e.body, ok
}

// Has 技能是否存在。
func (l *Library) Has(name string) bool {
	if l == nil {
		return false
	}
	_, ok := l.byName[name]
	return ok
}

// Describe 技能元数据（名册展示；未知名字返回仅含名字的零值）。
func (l *Library) Describe(name string) SkillMeta {
	if l == nil {
		return SkillMeta{Name: name}
	}
	return l.byName[name].meta
}

// Names 全部技能名。
func (l *Library) Names() []string {
	if l == nil {
		return nil
	}
	out := make([]string, 0, len(l.byName))
	for n := range l.byName {
		out = append(out, n)
	}
	return out
}

// Entries 全部技能条目（名字+元数据+正文；DecisionProvider 遍历用）。
func (l *Library) Entries() []struct {
	Name string
	Meta SkillMeta
	Body string
} {
	if l == nil {
		return nil
	}
	out := make([]struct {
		Name string
		Meta SkillMeta
		Body string
	}, 0, len(l.byName))
	for n, e := range l.byName {
		out = append(out, struct {
			Name string
			Meta SkillMeta
			Body string
		}{n, e.meta, e.body})
	}
	return out
}
