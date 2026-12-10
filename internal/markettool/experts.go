package markettool

// experts.go 专家发现面（spec 2026-10-05-per-expert-install §4 的装机前视角）：
// 列包内专家与各自闭包摘要（技能/工具面契约/变更块/analyzers 条目），并按派生
// 规则给出可安装性判定——用户不必翻仓库就知道能装什么、装进去会带什么。
//
// packExperts 同时是 install --expert-all 的展开源（同一套枚举=所见即所装）。

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"
)

// expertSummary 单专家闭包摘要（experts 子命令输出、--expert-all 展开与 --json 面共用）。
type expertSummary struct {
	Dir        string   `json:"dir"`                   // 专家目录名（--expert 取值）
	Slug       string   `json:"slug"`                  // agent.yaml slug
	Kind       string   `json:"kind"`                  // engine|llm|stub
	Skills     []string `json:"skills,omitempty"`      // 挂载技能（本包内可携带的）
	ToolSpec   []string `json:"tool_spec,omitempty"`   // tools server 清单，带来源标注（契约|宿主|缺契约）
	Changes    []string `json:"changes,omitempty"`     // 闭包携带的变更块 slug
	Analyzers  bool     `json:"analyzers,omitempty"`   // 包 analyzers.yaml 是否含本专家条目
	InstallErr string   `json:"install_err,omitempty"` // 非空 = 派生会失败的原因（跨包引用等）；空 = 可独立安装
}

// expertsPayload experts 子命令 --json 面。
type expertsPayload struct {
	Schema  int             `json:"schema"`
	Hub     string          `json:"hub"`
	Pack    string          `json:"pack"`
	Version string          `json:"version"`
	Experts []expertSummary `json:"experts"`
}

// reservedPackDirs 包内非专家目录（与平台 loadPack/hub validator 的保留面并集）。
var reservedPackDirs = map[string]bool{
	"skills": true, "mcp": true, "changes": true, "credentials": true, "prompts": true,
}

// hostSideMCPExpert 宿主侧工具面白名单（发现面的来源标注；镜像 hub validator
// hostSideMCP——cmd 不引重包，漂移由 install 期派生规则兜底：无契约文件即跳过）。
var hostSideMCPExpert = map[string]bool{
	"ask-ops":            true, // 宿主侧受审只读命令面
	"security-assistant": true, // 安全巡检采集面（内置）
	"datasources":        true, // 平台数据源查询面（n8n/loki 等）
}

// packExperts 枚举包内专家并做闭包摘要。派生失败类问题记入 InstallErr（列表面
// 不硬失败——发现面要能看清"坏在哪"），枚举/解析结构性错误才返回 error。
func packExperts(packDir string) ([]expertSummary, error) {
	if _, _, _, err := readPackMeta(packDir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(packDir)
	if err != nil {
		return nil, err
	}
	// analyzers 条目集（有本文件才谈条目匹配）
	analyzerSlugs := map[string]bool{}
	if raw, err := os.ReadFile(filepath.Join(packDir, "analyzers.yaml")); err == nil {
		var af analyzerFile
		if yaml.Unmarshal(raw, &af) == nil {
			for _, e := range af.Analyzers {
				analyzerSlugs[e.Slug] = true
			}
		}
	}

	var out []expertSummary
	for _, d := range entries {
		if !d.IsDir() || reservedPackDirs[d.Name()] ||
			strings.HasPrefix(d.Name(), "_") || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		araw, err := os.ReadFile(filepath.Join(packDir, d.Name(), "agent.yaml"))
		if err != nil {
			continue // 非专家目录（无 agent.yaml）跳过——与 hub validator 同口径
		}
		var agent struct {
			Slug   string `yaml:"slug"`
			Kind   string `yaml:"kind"`
			Skills []any  `yaml:"skills"`
			Tools  []struct {
				Server string `yaml:"server"`
			} `yaml:"tools"`
		}
		if err := yaml.Unmarshal(araw, &agent); err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/agent.yaml 解析", d.Name())
		}
		sum := expertSummary{Dir: d.Name(), Slug: agent.Slug, Kind: agent.Kind}

		// 技能闭包（跨包引用 = 派生硬阻断）
		for _, raw := range agent.Skills {
			s := skillRefName(raw)
			if s == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(packDir, "skills", s, "SKILL.md")); err != nil {
				sum.InstallErr = fmt.Sprintf("引用跨包技能 %s（须整包安装）", s)
				continue
			}
			sum.Skills = append(sum.Skills, s)
		}
		// 变更块闭包（技能在包内才谈其 provides_changes）
		seen := map[string]bool{}
		for _, s := range sum.Skills {
			front, err := skillFrontmatter(filepath.Join(packDir, "skills", s, "SKILL.md"))
			if err != nil {
				continue
			}
			var sf struct {
				ProvidesChanges []string `yaml:"provides_changes"`
			}
			if yaml.Unmarshal([]byte(front), &sf) != nil {
				continue
			}
			for _, slug := range sf.ProvidesChanges {
				if seen[slug] {
					continue
				}
				seen[slug] = true
				if _, err := os.Stat(filepath.Join(packDir, "changes", slug+".yaml")); err != nil {
					if sum.InstallErr == "" {
						sum.InstallErr = fmt.Sprintf("provides_changes 引用 %s 不在本包（须整包安装）", slug)
					}
					continue
				}
				sum.Changes = append(sum.Changes, slug)
			}
		}
		// 工具面来源标注
		for _, t := range agent.Tools {
			if t.Server == "" {
				continue
			}
			switch {
			case hostSideMCPExpert[t.Server]:
				sum.ToolSpec = append(sum.ToolSpec, t.Server+"(宿主)")
			default:
				if _, err := os.Stat(filepath.Join(packDir, "mcp", t.Server+".yaml")); err == nil {
					sum.ToolSpec = append(sum.ToolSpec, t.Server+"(契约)")
				} else {
					sum.ToolSpec = append(sum.ToolSpec, t.Server+"(缺契约)")
				}
			}
		}
		sum.Analyzers = agent.Slug != "" && analyzerSlugs[agent.Slug]
		out = append(out, sum)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out, nil
}

func cmdExperts(args []string) error {
	names, rest := splitPositionalNames(args)
	fs := flag.NewFlagSet("experts", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("包来源：git URL 或本地路径；缺省=官方 hub（%s，%s 可覆盖）", defaultHubURL, envHubURL))
	pack := fs.String("pack", "", "包名（可等价位置参：experts k8s-ops；仓内多包时必填）")
	ref := fs.String("ref", "", "git 分支/标签（缺省=远端默认分支）")
	jsonOut := fs.Bool("json", false, "机器可读输出（schema 版本化 JSON；人类提示全静默）")
	fs.Parse(rest)

	solo, err := singlePositional(names, fs.Args())
	if err != nil {
		return err
	}
	packName, err := mergePackName(*pack, solo)
	if err != nil {
		return err
	}
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault && !*jsonOut {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s\n", hubURL)
	}
	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	packDir, err := findPackDir(bundle, packName)
	if err != nil {
		return err
	}
	name, ver, _, err := readPackMeta(packDir)
	if err != nil {
		return err
	}
	sums, err := packExperts(packDir)
	if err != nil {
		return err
	}
	if *jsonOut {
		return emitJSON(expertsPayload{Schema: jsonSchema, Hub: hubURL, Pack: name, Version: ver, Experts: notNil(sums)})
	}
	fmt.Printf("包 %s v%s（%d 专家）\n", name, ver, len(sums))
	for _, s := range sums {
		state := "可独立安装"
		if s.InstallErr != "" {
			state = "不可独立安装：" + s.InstallErr
		}
		fmt.Printf("  %s\t%s\t%s\t[%s]\n", s.Dir, s.Slug, s.Kind, state)
		if len(s.Skills) > 0 {
			fmt.Printf("    技能: %s\n", strings.Join(s.Skills, ", "))
		}
		if len(s.Changes) > 0 {
			fmt.Printf("    变更块: %s\n", strings.Join(s.Changes, ", "))
		}
		if len(s.ToolSpec) > 0 {
			fmt.Printf("    工具面: %s\n", strings.Join(s.ToolSpec, ", "))
		}
		if s.Analyzers {
			fmt.Printf("    analyzers: 单条目随行\n")
		}
	}
	fmt.Printf("\n安装单专家：bianque markettool install %s --expert <目录名>\n", name)
	fmt.Printf("安装全部专家（各自独立插件）：bianque markettool install %s --expert-all\n", name)
	fmt.Printf("（--url 缺省即本包来源；目标实例缺省自动探测本机）\n")
	return nil
}
