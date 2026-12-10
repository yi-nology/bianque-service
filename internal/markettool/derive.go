package markettool

// derive.go 专家级子集安装（bianque-hub docs/superpowers/specs/
// 2026-10-05-per-expert-install-design.md §2）：从整包按闭包现场合成迷你包——
// 专家目录 + 其技能 + 技能 provides_changes 引用的变更块 + tools server 的包内
// mcp 契约 + analyzers 单条目 + credentials。刻意不带 chain.yaml /
// disambiguation.yaml / README / CHANGELOG（包级跨专家资产，单专家语义下无意义
// 且链引用缺位专家会断 reload）。
//
// 产物走既有 apiInstall/destInstall 原子路径，插件名 <包>.<专家目录名>；
// provenance.json 记 derived_from 血缘（platform 靠该文件判 source=market 可卸载）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"
)

// skillRefName 技能引用取名（agent.yaml skills: 裸串 / {name, version} 双形态；
// 镜像 hub validator.skillRefName 与平台 agents deriveSkills 口径）。
func skillRefName(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		if n, ok := x["name"].(string); ok {
			return n
		}
	}
	return ""
}

// skillFrontmatter 取 SKILL.md 的 YAML frontmatter（同构复制 hub validator
// readFrontmatter：BOM/CRLF 兼容）。
func skillFrontmatter(p string) (string, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	s := strings.TrimPrefix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\ufeff")
	if !strings.HasPrefix(s, "---\n") {
		return "", ekiterrors.Newf("%s 缺 frontmatter 起始围栏", p)
	}
	end := strings.Index(s[4:], "\n---")
	if end < 0 {
		return "", ekiterrors.Newf("%s 缺 frontmatter 结束围栏", p)
	}
	return s[4 : 4+end], nil
}

type analyzerEntry struct {
	Slug   string   `yaml:"slug"`
	Groups []string `yaml:"groups"`
	Source string   `yaml:"source"`
}

type analyzerFile struct {
	Analyzers []analyzerEntry `yaml:"analyzers"`
}

// copyInto 目录/文件统一拷贝：文件先补父目录（copyTree 目录模式自带
// MkdirAll，文件模式不建父，直接落会 open 失败）。
func copyInto(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return copyTree(src, dst)
}

// deriveExpertPack 闭包合成迷你包。dir 为临时目录（调用方必须调 cleanup）；
// name 为插件名（<包>.<专家目录名>）。
func deriveExpertPack(packDir, expert, srcURL string) (string, string, func(), error) {
	srcExpert := filepath.Join(packDir, expert)
	if _, err := os.Stat(filepath.Join(srcExpert, "agent.yaml")); err != nil {
		return "", "", nil, ekiterrors.Newf("包 %s 内无专家 %q（缺 agent.yaml）", filepath.Base(packDir), expert)
	}
	packName, packVersion, _, err := readPackMeta(packDir)
	if err != nil {
		return "", "", nil, err
	}
	name := packName + "." + expert

	tmp, err := os.MkdirTemp("", "bq-expert-"+expert+"-")
	if err != nil {
		return "", "", nil, err
	}
	boom := func(err error) (string, string, func(), error) {
		os.RemoveAll(tmp)
		return "", "", nil, err
	}

	// ① 专家目录全量
	if err := copyTree(srcExpert, filepath.Join(tmp, expert)); err != nil {
		return boom(err)
	}
	var agent struct {
		Slug   string `yaml:"slug"`
		Skills []any  `yaml:"skills"`
		Tools  []struct {
			Server string `yaml:"server"`
		} `yaml:"tools"`
	}
	araw, err := os.ReadFile(filepath.Join(srcExpert, "agent.yaml"))
	if err != nil {
		return boom(err)
	}
	if err := yaml.Unmarshal(araw, &agent); err != nil {
		return boom(ekiterrors.Wrapf(err, "%s/agent.yaml 解析", srcExpert))
	}

	// ② 技能闭包：必须在本包（跨包引用无法携带——hub validator 硬规则 11 拦，
	// 这里是安装期最后防线）
	var skills []string
	for _, raw := range agent.Skills {
		s := skillRefName(raw)
		if s == "" {
			continue
		}
		sdir := filepath.Join(packDir, "skills", s)
		if _, err := os.Stat(filepath.Join(sdir, "SKILL.md")); err != nil {
			return boom(ekiterrors.Newf("专家 %s 引用技能 %q 不在包 %s 内——专家级安装无法携带（跨包技能引用请整包安装）", expert, s, packName))
		}
		if err := copyTree(sdir, filepath.Join(tmp, "skills", s)); err != nil {
			return boom(err)
		}
		skills = append(skills, s)
	}

	// ③ 变更块闭包：所携技能 frontmatter provides_changes（跨包编目同样不可携带）
	if len(skills) > 0 {
		seen := map[string]bool{}
		for _, s := range skills {
			front, err := skillFrontmatter(filepath.Join(tmp, "skills", s, "SKILL.md"))
			if err != nil {
				return boom(err)
			}
			var sf struct {
				ProvidesChanges []string `yaml:"provides_changes"`
			}
			if err := yaml.Unmarshal([]byte(front), &sf); err != nil {
				return boom(ekiterrors.Wrapf(err, "技能 %s frontmatter 解析", s))
			}
			for _, slug := range sf.ProvidesChanges {
				if seen[slug] {
					continue
				}
				seen[slug] = true
				src := filepath.Join(packDir, "changes", slug+".yaml")
				if _, err := os.Stat(src); err != nil {
					return boom(ekiterrors.Newf("技能 %s provides_changes 引用 %q 不在包 %s changes/ 内——专家级安装无法携带（跨包编目请整包安装）", s, slug, packName))
				}
				if err := copyInto(src, filepath.Join(tmp, "changes", slug+".yaml")); err != nil {
					return boom(err)
				}
			}
		}
	}

	// ④ mcp 契约：只带包内有契约文件的 server；宿主侧（ask-ops 等）无文件，跳过
	for _, t := range agent.Tools {
		if t.Server == "" {
			continue
		}
		src := filepath.Join(packDir, "mcp", t.Server+".yaml")
		if _, err := os.Stat(src); err == nil {
			if err := copyInto(src, filepath.Join(tmp, "mcp", t.Server+".yaml")); err != nil {
				return boom(err)
			}
		}
	}

	// ⑤ analyzers 单条目（装载期跨包归并、组键跨包唯一——只带本专家条目即本包视角全覆盖）
	if raw, err := os.ReadFile(filepath.Join(packDir, "analyzers.yaml")); err == nil {
		var af analyzerFile
		if err := yaml.Unmarshal(raw, &af); err != nil {
			return boom(ekiterrors.Wrap(err, "analyzers.yaml 解析"))
		}
		var mine []analyzerEntry
		for _, e := range af.Analyzers {
			if e.Slug == agent.Slug {
				mine = append(mine, e)
			}
		}
		if len(mine) > 0 {
			out, err := yaml.Marshal(analyzerFile{Analyzers: mine})
			if err != nil {
				return boom(err)
			}
			if err := os.WriteFile(filepath.Join(tmp, "analyzers.yaml"), out, 0o644); err != nil {
				return boom(err)
			}
		}
	}

	// ⑥ credentials 整目录（凭证类型定义面；当前无包使用，前向兼容）
	if _, err := os.Stat(filepath.Join(packDir, "credentials")); err == nil {
		if err := copyTree(filepath.Join(packDir, "credentials"), filepath.Join(tmp, "credentials")); err != nil {
			return boom(err)
		}
	}

	// ⑦ 合成 pack.yaml：name/version/api_version 承源包，provides 按实际携带
	var provides struct {
		Experts []string `yaml:"experts"`
		Skills  []string `yaml:"skills,omitempty"`
	}
	provides.Experts = []string{agent.Slug}
	provides.Skills = skills
	mf := struct {
		APIVersion  int    `yaml:"api_version"`
		Name        string `yaml:"name"`
		Version     string `yaml:"version"`
		Description string `yaml:"description"`
		Provides    any    `yaml:"provides"`
	}{APIVersion: packAPIVersion, Name: name, Version: packVersion,
		Description: fmt.Sprintf("自 %s v%s 子集安装（仅专家 %s）", packName, packVersion, agent.Slug),
		Provides:    provides}
	out, err := yaml.Marshal(mf)
	if err != nil {
		return boom(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "pack.yaml"), out, 0o644); err != nil {
		return boom(err)
	}

	// ⑧ provenance.json：base_url 承源包，derived_from 记血缘；版本落账字段
	// （resolved_ref/commit，批次一百三十九）自源包 provenance 承接——迷你包同样
	// 可回答「装的是哪个 commit」。
	baseURL := srcURL
	var srcProv struct {
		BaseURL        string `json:"base_url"`
		ResolvedRef    string `json:"resolved_ref"`
		ResolvedCommit string `json:"resolved_commit"`
	}
	if raw, err := os.ReadFile(filepath.Join(packDir, "provenance.json")); err == nil &&
		json.Unmarshal(raw, &srcProv) == nil && srcProv.BaseURL != "" {
		baseURL = srcProv.BaseURL
	}
	prov := map[string]any{
		"base_url": baseURL,
		"pack":     name,
		"edition":  "community",
		"derived_from": map[string]string{
			"pack": packName, "version": packVersion, "expert": expert,
		},
	}
	if srcProv.ResolvedRef != "" {
		prov["resolved_ref"] = srcProv.ResolvedRef
	}
	if srcProv.ResolvedCommit != "" {
		prov["resolved_commit"] = srcProv.ResolvedCommit
	}
	pout, err := json.MarshalIndent(prov, "", "  ")
	if err != nil {
		return boom(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "provenance.json"), append(pout, '\n'), 0o644); err != nil {
		return boom(err)
	}
	return tmp, name, func() { os.RemoveAll(tmp) }, nil
}
