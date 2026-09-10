// Package agents 管理 agent 声明式定义（defs/*.yaml）与 prompt 资产（prompts/**，go:embed）。
// registry 的启动校验承接被替代项目 check_consistency.py 的 A/C/D 断言：
// 悬空 allow 引用、slug 唯一性、静态最深链 ≤ MaxDepth——配置错了启动即失败。
package agents

import (
	"embed"
	"fmt"
	"io/fs"
	"path"

	"gopkg.in/yaml.v3"
)

//go:embed defs
var defsFS embed.FS

//go:embed prompts
var promptsFS embed.FS

// Kind agent 实现形态。
const (
	KindEngine = "engine" // 引擎代码节点（编排/执行器/闸门），不经 LLM
	KindLLM    = "llm"    // LLM agent（agentrun ReAct 运行）
	KindStub   = "stub"   // 占位专家：固定低置信报告，验证协议往返
)

// ToolGrant 一次 MCP server 的工具白名单授予；Allow 空 = 该 server 全部工具。
type ToolGrant struct {
	Server string   `yaml:"server"`
	Allow  []string `yaml:"allow"`
}

// AgentDef 单个 agent 的声明式定义（延续 kyaiops frontmatter 心智）。
type AgentDef struct {
	Slug            string      `yaml:"slug"`
	Name            string      `yaml:"name"`
	Layer           string      `yaml:"layer"` // primary|flow|expert|support|governance
	Kind            string      `yaml:"kind"`  // engine|llm|stub
	Temperature     float64     `yaml:"temperature"`
	MaxIterations   int         `yaml:"max_iterations"`  // agentrun.MaxIterations（原 steps 预算）
	PromptFile      string      `yaml:"prompt_file"`     // kind=llm 必填（包内相对路径；_shared/ 前缀=根相对）
	PromptIncludes  []string    `yaml:"prompt_includes"` // 共享 prompt 段（路径语义同上，按序拼于主文件之后）
	Skills          []string    `yaml:"skills"`
	Tools           []ToolGrant `yaml:"tools"`
	DispatchAllow   []string    `yaml:"dispatch_allow"`   // 原 permission.task 白名单；缺省基线 = 全部 deny
	ApprovalSubject bool        `yaml:"approval_subject"` // 产出须进审批（decision 恒 pending_approval）
	// Pluggable 插拔开关（平台化新字段）：nil=true；false=基座锁定（页面不可禁用）。
	Pluggable *bool               `yaml:"pluggable"`
	Extras    map[string]string   `yaml:"-"` // ui.yaml extra_fields（名册卡片增强，spec §6）
	baseDir   string              `yaml:"-"` // 资产解析基目录（包内相对路径的根）
}

// Locked 是否基座锁定（引用闭包锁/平台固定锁/P0 红线均在加载期落到此字段）。
func (d *AgentDef) Locked() bool { return d.Pluggable != nil && !*d.Pluggable }

// Registry 编译期 agent 拓扑（只读，并发安全）。
type Registry struct {
	bySlug  map[string]*AgentDef
	order   []string
	routing *RoutingTable
	assets  fs.FS             // 资产根（领域包 FS 或旧 prompts embed）；Prompt 解析用
	packOf  map[string]string // slug → 来源包（"_shared"=平台级；""=未知/旧装配）
}

// Routing 返回路由注册表（agents.yaml；LoadFS 启动时已通过校验矩阵）。
func (r *Registry) Routing() *RoutingTable { return r.routing }

// LoadFS 从内嵌 defs/**.yaml 加载并校验注册表；maxDepth 为派发深度上限（静态最深链校验）。
func LoadFS(maxDepth int) (*Registry, error) {
	var defs []*AgentDef
	err := fs.WalkDir(defsFS, "defs", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(p) != ".yaml" {
			return nil
		}
		data, err := defsFS.ReadFile(p)
		if err != nil {
			return fmt.Errorf("读取 %s: %w", p, err)
		}
		var def AgentDef
		if err := yaml.Unmarshal(data, &def); err != nil {
			return fmt.Errorf("解析 %s: %w", p, err)
		}
		def.baseDir = "prompts" // 旧 embed 布局：prompt 路径相对 prompts/ 根
		defs = append(defs, &def)
		return nil
	})
	if err != nil {
		return nil, err
	}
	reg, err := NewRegistry(defs, maxDepth)
	if err != nil {
		return nil, err
	}
	reg.assets = promptsFS
	// kind=llm 的 prompt 及其 includes 必须存在于内嵌资产（缺失=启动失败）。
	for slug := range reg.bySlug {
		def := reg.bySlug[slug]
		if def.Kind == KindLLM {
			if _, err := fs.Stat(promptsFS, path.Join("prompts", def.PromptFile)); err != nil {
				return nil, fmt.Errorf("%s: prompt_file 不存在: %s", def.Slug, def.PromptFile)
			}
			for _, inc := range def.PromptIncludes {
				if _, err := fs.Stat(promptsFS, path.Join("prompts", inc)); err != nil {
					return nil, fmt.Errorf("%s: prompt_includes 不存在: %s", def.Slug, inc)
				}
			}
		}
	}
	// 路由注册表（agents.yaml 唯一事实源）：与 defs 交叉校验，配错即启动失败。
	routing, err := loadEmbeddedRouting(reg)
	if err != nil {
		return nil, err
	}
	reg.routing = routing
	return reg, nil
}

// NewRegistry 由 defs 构建并校验注册表（悬空引用/唯一性/静态深度）。
func NewRegistry(defs []*AgentDef, maxDepth int) (*Registry, error) {
	reg := &Registry{bySlug: make(map[string]*AgentDef, len(defs))}
	for _, def := range defs {
		if def.Slug == "" || def.Name == "" || def.Layer == "" {
			return nil, fmt.Errorf("def 缺少 slug/name/layer: %+v", def)
		}
		switch def.Kind {
		case KindEngine, KindLLM, KindStub:
		default:
			return nil, fmt.Errorf("%s: kind 非法 %q（engine|llm|stub）", def.Slug, def.Kind)
		}
		if def.Kind == KindLLM && def.PromptFile == "" {
			return nil, fmt.Errorf("%s: kind=llm 必须声明 prompt_file", def.Slug)
		}
		if def.Kind != KindLLM && len(def.PromptIncludes) > 0 {
			return nil, fmt.Errorf("%s: prompt_includes 仅 kind=llm 支持", def.Slug)
		}
		if def.Kind == KindLLM && def.MaxIterations <= 0 {
			return nil, fmt.Errorf("%s: kind=llm 必须声明正整数 max_iterations", def.Slug)
		}
		if _, dup := reg.bySlug[def.Slug]; dup {
			return nil, fmt.Errorf("slug 重复: %s", def.Slug)
		}
		reg.bySlug[def.Slug] = def
		reg.order = append(reg.order, def.Slug)
	}
	// 悬空 allow 引用（check_consistency D 节等价）。
	for _, def := range defs {
		for _, target := range def.DispatchAllow {
			if _, ok := reg.bySlug[target]; !ok {
				return nil, fmt.Errorf("悬空 dispatch_allow 引用: %s → %s（目标未注册）", def.Slug, target)
			}
		}
	}
	// 静态最深链 ≤ maxDepth（check_consistency 深度校验等价）。
	if maxDepth > 0 {
		for _, def := range defs {
			if depth := longestChain(reg, def.Slug, map[string]bool{}); depth > maxDepth {
				return nil, fmt.Errorf("%s 静态最深链 %d 超过 MaxDepth %d", def.Slug, depth, maxDepth)
			}
		}
	}
	return reg, nil
}

// longestChain 从 slug 出发沿 allow 边的最长路径（节点数计，含自身）。
func longestChain(reg *Registry, slug string, visiting map[string]bool) int {
	if visiting[slug] {
		return 0 // 环：由调用方在上层判为非法；此处防御性截断
	}
	visiting[slug] = true
	defer delete(visiting, slug)
	def := reg.bySlug[slug]
	if def == nil || len(def.DispatchAllow) == 0 {
		return 1
	}
	max := 1
	for _, next := range def.DispatchAllow {
		if d := 1 + longestChain(reg, next, visiting); d > max {
			max = d
		}
	}
	return max
}

// Get 按 slug 取定义。
func (r *Registry) Get(slug string) (*AgentDef, bool) {
	def, ok := r.bySlug[slug]
	return def, ok
}

// PackOf slug 来源包名（"_shared"=平台级 def；""=未知/旧装配路径）。
func (r *Registry) PackOf(slug string) string { return r.packOf[slug] }

// Slugs 返回全部 slug（注册顺序）。
func (r *Registry) Slugs() []string { return r.order }

// Prompt 读取 kind=llm agent 的 prompt 原文（主文件 + includes 按序拼接）。
// 路径解析走 resolveAsset：_shared/ 前缀=根相对，其余相对包目录；逃逸已在加载期校验。
func (r *Registry) Prompt(slug string) (string, error) {
	def, ok := r.bySlug[slug]
	if !ok {
		return "", fmt.Errorf("未注册的 agent: %s", slug)
	}
	if def.Kind != KindLLM {
		return "", fmt.Errorf("%s: kind=%s 无 prompt", slug, def.Kind)
	}
	main, err := resolveAsset(r.assets, def, def.PromptFile)
	if err != nil {
		return "", fmt.Errorf("%s: %w", slug, err)
	}
	data, err := fs.ReadFile(r.assets, main)
	if err != nil {
		return "", fmt.Errorf("读取 prompt %s: %w", def.PromptFile, err)
	}
	prompt := string(data)
	for _, inc := range def.PromptIncludes {
		ip, err := resolveAsset(r.assets, def, inc)
		if err != nil {
			return "", fmt.Errorf("%s: %w", slug, err)
		}
		idata, err := fs.ReadFile(r.assets, ip)
		if err != nil {
			return "", fmt.Errorf("读取 prompt include %s: %w", inc, err)
		}
		prompt += "\n\n---\n\n" + string(idata)
	}
	return prompt, nil
}
