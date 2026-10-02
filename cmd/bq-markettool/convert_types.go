// convert 契约层（自 convert.go 拆出）：curation 覆盖文件模型（Curation/SkillOverride/
// MCPDep/EmployeeOverride）、包落地形态（skillFm/agentYAML/grantYAML/ConvertReport/
// convertCtx）、librarian 桶位与产出。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Curation struct {
	Defaults struct {
		SkillMode                  string  `yaml:"skill_mode"`
		SkillMaturity              string  `yaml:"skill_maturity"`
		EmployeeRoutePriority      string  `yaml:"employee_route_priority"`
		EmployeeRouteGroupFallback string  `yaml:"employee_route_group_fallback"`
		EmployeeTemperature        float64 `yaml:"employee_temperature"`
		EmployeeMaxIterations      int     `yaml:"employee_max_iterations"`
		ServerKeyPrefix            string  `yaml:"server_key_prefix"`
	} `yaml:"defaults"`
	RouteGroupMap map[string]string `yaml:"route_group_map"`
	Skills        struct {
		Skip      []string                 `yaml:"skip"`
		Overrides map[string]SkillOverride `yaml:"overrides"`
	} `yaml:"skills"`
	Employees struct {
		Skip      []string                    `yaml:"skip"`
		Overrides map[string]EmployeeOverride `yaml:"overrides"`
	} `yaml:"employees"`
	MCPs struct {
		Skip []string `yaml:"skip"` // 市场 MCP id 列表（报告里降为 skipped）
	} `yaml:"mcps"`
	EmployeeAppendix string   `yaml:"employee_appendix"` // curation 相对路径；空=不附加
	PhantomToolWords []string `yaml:"phantom_tool_words"`
}

type SkillOverride struct {
	Mode        string   `yaml:"mode"`
	Maturity    string   `yaml:"maturity"`
	Version     string   `yaml:"version"`
	RequiresMCP []MCPDep `yaml:"requires_mcp"`
}

type MCPDep struct {
	Server     string   `yaml:"server"`
	MinVersion string   `yaml:"min_version,omitempty"`
	Tools      []string `yaml:"tools,omitempty"`
}

type EmployeeOverride struct {
	Name          string   `yaml:"name"`
	RouteGroup    string   `yaml:"route_group"`
	RoutePriority string   `yaml:"route_priority"`
	RouteKeywords []string `yaml:"route_keywords"`
	Symptoms      []string `yaml:"symptoms"`
	SkipMCP       bool     `yaml:"skip_mcp"`
	// Tools 平台工具面授予（grantYAML.Server=conf 里的 server 键）。非空=替换员工自带
	// mcpServers 的授予——OO 生态 server 多为站点外依赖（npx 拉起+外部端点），员工先以
	// 「方法论+扁鹊自有工具面」接入（治理：员工不再是没有工具面的空壳）；原生片段仍
	// 产出供站点可选接线。
	Tools []grantYAML `yaml:"tools"`
}

func loadCuration(path string) (*Curation, error) {
	c := &Curation{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 curation %s: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("curation 解析: %w", err)
	}
	// 缺省值（与 spec 缺省一致）
	d := &c.Defaults
	if d.SkillMode == "" {
		d.SkillMode = "on_demand"
	}
	if d.SkillMaturity == "" {
		d.SkillMaturity = "experimental"
	}
	if d.EmployeeRoutePriority == "" {
		d.EmployeeRoutePriority = "P6"
	}
	if d.EmployeeRouteGroupFallback == "" {
		d.EmployeeRouteGroupFallback = "infra"
	}
	if d.EmployeeMaxIterations == 0 {
		d.EmployeeMaxIterations = 12
	}
	if d.ServerKeyPrefix == "" {
		d.ServerKeyPrefix = "oo-"
	}
	if len(c.PhantomToolWords) == 0 {
		c.PhantomToolWords = []string{"local_agent", "browser", "computer", "desktop_control", "notify_user"}
	}
	return c, nil
}

// ── 生成物数据结构 ──

type skillFm struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Mode        string   `yaml:"mode"`
	Version     string   `yaml:"version,omitempty"`
	Maturity    string   `yaml:"maturity,omitempty"`
	RequiresMCP []MCPDep `yaml:"requires_mcp,omitempty"`
}

type agentYAML struct {
	Slug           string      `yaml:"slug"`
	Name           string      `yaml:"name"`
	Layer          string      `yaml:"layer"`
	Kind           string      `yaml:"kind"`
	Temperature    float64     `yaml:"temperature"`
	MaxIterations  int         `yaml:"max_iterations"`
	PromptFile     string      `yaml:"prompt_file"`
	PromptIncludes []string    `yaml:"prompt_includes,omitempty"`
	Skills         []string    `yaml:"skills,omitempty"`
	Tools          []grantYAML `yaml:"tools,omitempty"`
	DispatchAllow  []string    `yaml:"dispatch_allow"`
	RoutePriority  string      `yaml:"route_priority"`
	RouteGroup     string      `yaml:"route_group"`
	Domain         []string    `yaml:"domain,omitempty"`
	RouteKeywords  []string    `yaml:"route_keywords,omitempty"`
	Symptoms       []string    `yaml:"symptoms,omitempty"`
	RouteDesc      string      `yaml:"route_desc"`
}

type grantYAML struct {
	Server string   `yaml:"server"`
	Allow  []string `yaml:"allow"`
}

type ConvertReport struct {
	Pack             string   `json:"pack"`
	Skills           int      `json:"skills_generated"`
	Employees        int      `json:"experts_generated"`
	Skipped          []string `json:"skipped"`
	Renames          []string `json:"skill_renames"`
	Deduped          []string `json:"deduped"` // 规范化同名去重（2026-09-24 重构）：≡ 幸存副本
	MCPFragment      []string `json:"mcp_fragment_servers"`
	MCPServicePreset []string `json:"mcp_service_presets_unsupported"`
	PhantomTools     []string `json:"phantom_tool_hits"`
	ToolsOverridden  []string `json:"tools_overridden"` // curation tools: 平台工具面替换的员工
	MatchedSkills    int      `json:"matched_skills"`   // 亲和匹配补挂摘的技能次数（批次五十三续）
}

// convertCtx 单次 convert 的共享转换面（各阶段函数的公共参数聚合）。
type convertCtx struct {
	mirror       string
	curationPath string
	packDir      string
	cur          *Curation
	idx          MirrorIndex
	taken        map[string]bool   // 现有 experts + 本批已落地名（技能跨包唯一铁律）
	rename       map[string]string // OO 技能标识（folder 或 employee:skill）→ 落地名
	normTaken    map[string]string // normKey → 幸存落地名（规范化同名去重，2026-09-24）
	rep          *ConvertReport

	packVersion    string            // 包版本（技能 version 缺省回退；changelog/provides 生成）
	emittedExperts []string          // 已产出专家 slug（provides 清单）
	emittedSkills  []string          // 已产出技能名（provides 清单）
	skillHay       map[string]string // 独立技能亲和索引：落地名 → 小写(名+分类+描述)

	refSkills map[string]bool // 全部员工已挂摘技能（孤儿判定基准）
}

// librarianBucket 技能管家的主题桶定义（关键词全小写，对 skillHay 子串判定）。
type librarianBucket struct {
	id            string
	name          string // 中文员工名（不含「员工」尾缀时自动补）
	domain        string
	keywords      []string // 主题词：命中 skillHay 任一即入桶
	routeKeywords []string // 员工路由词（跨包唯一，选词避让平台既有域词）
}

// librarianBuckets 主题桶（顺序即判定优先级；general 为兜底桶，不设路由词=名册可查）。
var librarianBuckets = []librarianBucket{
	{id: "cloud", name: "云平台", domain: "云平台", keywords: []string{"aws", "azure", "aliyun", "gcp", "tencent", "cloudbase", "oracle", "cloud"},
		routeKeywords: []string{"云平台技能", "公有云运维"}},
	{id: "observability", name: "可观测", domain: "可观测", keywords: []string{"prometheus", "grafana", "monitor", "alert", "logging", "logstash", "observability", "skywalking", "zabbix", "tracing"},
		routeKeywords: []string{"可观测技能", "监控告警技能"}},
	{id: "data", name: "数据技术", domain: "数据技术", keywords: []string{"mysql", "postgres", "redis", "mongo", "sql", "kafka", "clickhouse", "elastic", "etcd", "database", "数据"},
		routeKeywords: []string{"数据技术技能", "数据库选型"}},
	{id: "security", name: "安全合规", domain: "安全合规", keywords: []string{"security", "vault", "cert", "secret", "compliance", "iam", "vulnerab", "渗透"},
		routeKeywords: []string{"安全合规技能"}},
	{id: "cicd", name: "研发效能", domain: "研发效能", keywords: []string{"gitlab", "jenkins", "argocd", "terraform", "ansible", "pipeline", "nexus", "harbor", "build", "deploy"},
		routeKeywords: []string{"研发效能技能", "流水线技能"}},
	{id: "sre", name: "SRE 方法论", domain: "SRE 方法论", keywords: []string{"chaos", "capacity", "incident", "sre", "oncall", "postmortem", "itil", "architecture", "reliability"},
		routeKeywords: []string{"SRE 方法论", "混沌工程", "容量规划"}},
	{id: "general", name: "综合运维", domain: "综合运维", keywords: nil, routeKeywords: nil}, // 兜底桶
}

// librarianEmp 待落地的技能管家实例。
type librarianEmp struct {
	id     string
	name   string
	domain string
	skills []string
	route  []string
}

// buildLibrarians 孤儿分桶：亲和匹配后仍无员工引用的技能，按主题词首中归桶
// （技能名排序遍历保证确定性）；general 兜底桶收纳无主题归属者。空桶不产出。
func buildLibrarians(c *convertCtx) []librarianEmp {
	orphans := append([]string(nil), c.emittedSkills...)
	sort.Strings(orphans)
	var order []librarianBucket
	for _, b := range librarianBuckets {
		if b.id == "general" {
			continue
		}
		order = append(order, b)
	}
	out := []librarianEmp{}
	idxOf := map[string]int{}
	geti := func(b librarianBucket) int {
		if i, ok := idxOf[b.id]; ok {
			return i
		}
		out = append(out, librarianEmp{id: "librarian-" + b.id, name: b.name + "员工", domain: b.domain, route: b.routeKeywords})
		idxOf[b.id] = len(out) - 1
		return len(out) - 1
	}
	for _, name := range orphans {
		if c.refSkills[name] {
			continue
		}
		hay := c.skillHay[name]
		placed := false
		for _, b := range order {
			for _, kw := range b.keywords {
				if strings.Contains(hay, kw) {
					i := geti(b)
					out[i].skills = append(out[i].skills, name)
					placed = true
					break
				}
			}
			if placed {
				break
			}
		}
		if !placed { // general 兜底桶
			i := geti(librarianBuckets[len(librarianBuckets)-1])
			out[i].skills = append(out[i].skills, name)
		}
	}
	// 兜底桶（general）若为空则剔除
	out2 := out[:0]
	for _, e := range out {
		if e.id == "librarian-general" && len(e.skills) == 0 {
			continue
		}
		out2 = append(out2, e)
	}
	return out2
}

// writeLibrarian 落地技能管家员工：agent.yaml + prompt.md；slug/技能登记 provides。
func writeLibrarian(c *convertCtx, e librarianEmp) error {
	ag := agentYAML{
		Slug:           "imports/" + e.id,
		Name:           e.name,
		Layer:          "expert",
		Kind:           "llm",
		Temperature:    c.cur.Defaults.EmployeeTemperature,
		MaxIterations:  c.cur.Defaults.EmployeeMaxIterations,
		PromptFile:     "prompt.md",
		PromptIncludes: []string{"_shared/prompts/platform-matrix.md"},
		Skills:         e.skills,
		Tools:          []grantYAML{{Server: "ask-ops"}},
		DispatchAllow:  []string{},
		Domain:         []string{e.domain},
		RouteKeywords:  e.route,
		RouteDesc:      e.domain + "技能管家：按需加载本领域技能库给出方法与口径（" + fmt.Sprintf("%d", len(e.skills)) + " 项技能）",
	}
	empDir := filepath.Join(c.packDir, sanitizeName(e.id))
	if err := os.MkdirAll(empDir, 0o755); err != nil {
		return err
	}
	c.emittedExperts = append(c.emittedExperts, ag.Slug) // provides 登记（此前漏挂，插件页少 6 条）
	if err := writeYAML(filepath.Join(empDir, "agent.yaml"), ag); err != nil {
		return err
	}
	prompt := "你是扁鹊平台的" + e.name + "（" + e.domain + "领域技能管家）。\n\n职责：按用户问题从你的领域技能库中选取最相关技能（use_skill 按需加载全文），结合采集工具给出口径一致的建议。\n\n- 技能未加载前不得臆测其内容；加载后以技能方法为准\n- 超出技能覆盖面的问题如实说明并给出通用最佳实践\n- 最终输出遵循统一报告 JSON 协议\n"
	return os.WriteFile(filepath.Join(empDir, "prompt.md"), []byte(prompt), 0o644)
}
