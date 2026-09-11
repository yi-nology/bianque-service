// Package skills 技能资产加载（PHASE1_PLAN §8）：领域包内 SKILL.md + 按 name 注入。
// 平台化（spec 2026-09-10）：技能资产外置于 experts FS——`<包>/skills/<名>/SKILL.md`
// （包自带）与 `_shared/skills/<名>/SKILL.md`（平台共享），名字全局唯一；专家 agent.yaml
// 的 skills 列表跨包自由引用（引用存在性由 agents.LoadExperts 校验）。
// 解耦 MVP（spec 2026-09-10-expert-skill-mcp-decoupling）：frontmatter yaml.v3；
// version/maturity/requires_mcp/deprecated；_shared 路径缺省 frozen。
package skills

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// SkillMeta 技能元数据（SKILL.md frontmatter，名册展示与血缘用）。
type SkillMeta struct {
	Name          string      `json:"name" yaml:"name"`
	Description   string      `json:"description" yaml:"description"`
	Mode          string      `json:"mode" yaml:"mode"` // static（默认）| on_demand
	Source        string      `json:"source" yaml:"-"`  // 来源（领域包名或 _shared）
	Path          string      `json:"-" yaml:"-"`       // SKILL.md 相对路径（写回用；不外发）
	Version       string      `json:"version,omitempty" yaml:"version,omitempty"`
	Maturity      string      `json:"maturity,omitempty" yaml:"maturity,omitempty"`
	RequiresMCP   []MCPDep    `json:"requires_mcp,omitempty" yaml:"requires_mcp,omitempty"`
	Deprecated    *Deprecated `json:"deprecated,omitempty" yaml:"deprecated,omitempty"`
	Provides      []string    `json:"provides,omitempty" yaml:"provides,omitempty"` // 能力标签（Phase A：仅登记/展示，不做自动选型）
	Compatibility string      `json:"compatibility,omitempty" yaml:"compatibility,omitempty"`
}

// MCPDep 技能声明的 MCP 依赖（静态契约：血缘展示 + 配置存在性；不拦截派发）。
type MCPDep struct {
	Server     string   `json:"server" yaml:"server"`
	Tools      []string `json:"tools,omitempty" yaml:"tools,omitempty"`
	MinVersion string   `json:"min_version,omitempty" yaml:"min_version,omitempty"` // Phase B：对 manifest.version（警告级对账）
}

// Deprecated 弃用窗口（maturity=deprecated 时 remove_after 必填）。
type Deprecated struct {
	ReplacedBy  string `json:"replaced_by,omitempty" yaml:"replaced_by,omitempty"`
	RemoveAfter string `json:"remove_after,omitempty" yaml:"remove_after,omitempty"` // YYYY-MM-DD
}

const (
	// ModeStatic 静态注入：引用技能全文拼进系统提示（SOP/流程类技能适用）。
	ModeStatic = "static"
	// ModeOnDemand 决策式：系统提示只注入清单（名+描述），LLM 经 use_skill 工具按需取全文。
	ModeOnDemand = "on_demand"
)

// 成熟度阶梯（解耦 MVP）。
const (
	MaturityExperimental = "experimental"
	MaturityStable       = "stable"
	MaturityFrozen       = "frozen"
	MaturityDeprecated   = "deprecated"
)

// DefaultVersion 未填写 version 时的缺省。
const DefaultVersion = "0.0.0"

var (
	semverRe = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	dateRe   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// entry 单技能存储：full=全文（静态注入语义不变）；body=剥 frontmatter 正文（决策式 Content）。
type entry struct {
	full string
	body string
	meta SkillMeta
	path string
}

// Library 技能库（只读；内容 + 元数据）。
type Library struct {
	byName map[string]entry
}

// LoadFromFS 扫描领域包 FS 构建技能库：`_shared/skills/<名>/SKILL.md`（平台共享）与
// `<包>/skills/<名>/SKILL.md`（包自带）。名字取目录名，全局唯一。
// frontmatter 走 yaml.v3；maturity 缺省：_shared/=frozen，其余=experimental。
func LoadFromFS(fsys fs.FS) (*Library, error) {
	lib := &Library{byName: map[string]entry{}}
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
			// 缺省成熟度由路径强制（保护 _shared 高爆炸半径，不靠种子手写）。
			if meta.Maturity == "" {
				if meta.Source == "_shared" {
					meta.Maturity = MaturityFrozen
				} else {
					meta.Maturity = MaturityExperimental
				}
			}
			if meta.Version == "" {
				meta.Version = DefaultVersion
			}
			if err := validateMeta(meta); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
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

// validateMeta frontmatter 元数据硬校验（reload fail-fast）。
func validateMeta(m SkillMeta) error {
	switch m.Mode {
	case ModeStatic, ModeOnDemand:
	default:
		return fmt.Errorf("mode 非法 %q（static|on_demand）", m.Mode)
	}
	switch m.Maturity {
	case MaturityExperimental, MaturityStable, MaturityFrozen, MaturityDeprecated:
	default:
		return fmt.Errorf("maturity 非法 %q（experimental|stable|frozen|deprecated）", m.Maturity)
	}
	if m.Version != "" && m.Version != DefaultVersion && !semverRe.MatchString(m.Version) {
		return fmt.Errorf("version 非法 %q（SemVer）", m.Version)
	}
	if m.Maturity == MaturityDeprecated {
		if m.Deprecated == nil || m.Deprecated.RemoveAfter == "" {
			return fmt.Errorf("maturity=deprecated 必须填写 deprecated.remove_after（YYYY-MM-DD）")
		}
		if !dateRe.MatchString(m.Deprecated.RemoveAfter) {
			return fmt.Errorf("deprecated.remove_after 非法 %q（YYYY-MM-DD）", m.Deprecated.RemoveAfter)
		}
	}
	for i, dep := range m.RequiresMCP {
		if dep.Server == "" {
			return fmt.Errorf("requires_mcp[%d].server 不能为空", i)
		}
	}
	return nil
}

// DeprecationExpired 弃用窗口是否已过（remove_after 当日结束算未过期）。
func (m SkillMeta) DeprecationExpired(now time.Time) bool {
	if m.Maturity != MaturityDeprecated || m.Deprecated == nil || m.Deprecated.RemoveAfter == "" {
		return false
	}
	d, err := time.ParseInLocation("2006-01-02", m.Deprecated.RemoveAfter, time.Local)
	if err != nil {
		return false
	}
	// 窗口终点 = remove_after 当日 23:59:59.999…；次日 00:00 起算过期。
	return now.After(d.Add(24*time.Hour - time.Nanosecond))
}

// parseFrontmatter yaml.v3 解析 frontmatter。返回元数据、剥离 frontmatter 的正文。
func parseFrontmatter(name, content string) (SkillMeta, string, error) {
	meta := SkillMeta{Name: name, Mode: ModeStatic}
	body := content
	if !strings.HasPrefix(content, "---") {
		return meta, body, nil
	}
	inner := content[3:]
	rest := strings.TrimPrefix(inner, "\n")
	// 定位独立成行的闭合 ---。
	closeAt := -1
	for off := 0; ; {
		j := strings.Index(rest[off:], "\n---")
		if j < 0 {
			break
		}
		pos := off + j
		endLine := pos + 4 // 指向 \n--- 之后
		if endLine >= len(rest) || rest[endLine] == '\n' || rest[endLine] == '\r' {
			closeAt = pos
			break
		}
		off = pos + 1
	}
	if closeAt < 0 {
		return meta, body, fmt.Errorf("frontmatter 未闭合")
	}
	fmRaw := rest[:closeAt]
	after := strings.TrimPrefix(rest[closeAt+1:], "---")
	body = strings.TrimSpace(after)

	var raw map[string]any
	if err := yaml.Unmarshal([]byte(fmRaw), &raw); err != nil {
		return meta, body, fmt.Errorf("frontmatter YAML 非法: %w", err)
	}
	// 显式结构化解析（丢弃未知顶层键，保持向前兼容）。
	var typed struct {
		Name          string      `yaml:"name"`
		Description   string      `yaml:"description"`
		Mode          string      `yaml:"mode"`
		Version       string      `yaml:"version"`
		Maturity      string      `yaml:"maturity"`
		RequiresMCP   []MCPDep    `yaml:"requires_mcp"`
		Deprecated    *Deprecated `yaml:"deprecated"`
		Provides      []string    `yaml:"provides"`
		Compatibility string      `yaml:"compatibility"`
	}
	if err := yaml.Unmarshal([]byte(fmRaw), &typed); err != nil {
		return meta, body, fmt.Errorf("frontmatter 字段非法: %w", err)
	}
	if typed.Name != "" {
		meta.Name = typed.Name
	}
	meta.Description = typed.Description
	if typed.Mode != "" {
		meta.Mode = typed.Mode
	}
	meta.Version = typed.Version
	meta.Maturity = typed.Maturity
	meta.RequiresMCP = typed.RequiresMCP
	meta.Deprecated = typed.Deprecated
	meta.Provides = typed.Provides
	meta.Compatibility = typed.Compatibility
	return meta, body, nil
}

// RewriteMode 结构化切换 mode：解析 frontmatter → 改 mode → yaml 序列化写回，
// 正文原样保留。无 frontmatter 或未闭合 → 报错（与旧行为一致）。
func RewriteMode(content, mode string) (string, error) {
	if mode != ModeStatic && mode != ModeOnDemand {
		return "", fmt.Errorf("mode 非法 %q（static|on_demand）", mode)
	}
	if !strings.HasPrefix(content, "---") {
		return "", fmt.Errorf("SKILL.md 无 frontmatter，无法切换 mode")
	}
	meta, body, err := parseFrontmatter("tmp", content)
	if err != nil {
		return "", err
	}
	meta.Mode = mode
	fm, err := marshalFrontmatter(meta)
	if err != nil {
		return "", err
	}
	if body == "" {
		return fm + "\n", nil
	}
	return fm + "\n\n" + body + "\n", nil
}

// RewriteBody 保留 frontmatter 围栏（原文不动），仅替换正文——编辑器路径。
func RewriteBody(content, body string) (string, error) {
	if !strings.HasPrefix(content, "---") {
		return "", fmt.Errorf("SKILL.md 无 frontmatter，无法编辑正文")
	}
	lines := strings.Split(content, "\n")
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", fmt.Errorf("frontmatter 未闭合，拒绝编辑")
	}
	kept := strings.Join(lines[:end+1], "\n")
	return kept + "\n\n" + strings.TrimRight(body, "\n") + "\n", nil
}

// marshalFrontmatter 序列化回 SKILL.md frontmatter（只写已知字段；omitempty）。
func marshalFrontmatter(m SkillMeta) (string, error) {
	// 不导出 Source/Path；mode 恒写出。
	out := struct {
		Name          string      `yaml:"name"`
		Description   string      `yaml:"description,omitempty"`
		Mode          string      `yaml:"mode"`
		Version       string      `yaml:"version,omitempty"`
		Maturity      string      `yaml:"maturity,omitempty"`
		RequiresMCP   []MCPDep    `yaml:"requires_mcp,omitempty"`
		Deprecated    *Deprecated `yaml:"deprecated,omitempty"`
		Provides      []string    `yaml:"provides,omitempty"`
		Compatibility string      `yaml:"compatibility,omitempty"`
	}{
		Name:          m.Name,
		Description:   m.Description,
		Mode:          m.Mode,
		Version:       m.Version,
		Maturity:      m.Maturity,
		RequiresMCP:   m.RequiresMCP,
		Deprecated:    m.Deprecated,
		Provides:      m.Provides,
		Compatibility: m.Compatibility,
	}
	// 缺省 version 0.0.0 不写回，避免文件被无意义膨胀。
	if out.Version == DefaultVersion {
		out.Version = ""
	}
	b, err := yaml.Marshal(&out)
	if err != nil {
		return "", err
	}
	return "---\n" + string(b) + "---", nil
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

// DeprecatedExpiredInUse 列出「弃用窗口已过且仍被 used 引用」的技能名（reload 失败清单）。
func (l *Library) DeprecatedExpiredInUse(used map[string][]string, now time.Time) []string {
	if l == nil {
		return nil
	}
	var out []string
	for name, e := range l.byName {
		if len(used[name]) == 0 {
			continue
		}
		if e.meta.DeprecationExpired(now) {
			out = append(out, name)
		}
	}
	return out
}
