package main

// convert 子命令：mirror + curation → 扁鹊原生领域包（experts/<pack>/）。
//
// 归化映射（spec v2 §2，与 v1 市场导入适配器同表）：
//   - skill → <pack>/skills/<folder>/SKILL.md（frontmatter 重写为平台契约，mode 缺省 on_demand，
//     maturity 缺省 experimental；OO 专有键丢弃、原始详情留在 mirror 侧查）
//   - employee → <pack>/<id>/agent.yaml + prompt.md（slug imports/<id>；route_priority P6，
//     route_desc=OO description，route_group 按 OO 分类映射；skillIds 重写到落地技能名；
//     mcpServers → tools 授予 + conf 片段，server key 统一 oo- 前缀防撞）
//   - 市场 mcp → 归化报告（不自动产 conf 条目）
//
// 产物三件：领域包、market/gen/mcp-openocta.yaml（员工 MCP conf 片段，配合 conf-merge）、
// market/gen/convert-report.md（计数/跳过/改名/幻影工具扫描）。

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ── curation 增强层 ──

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

func cmdConvert(args []string) error {
	fs := flag.NewFlagSet("convert", flag.ExitOnError)
	mirror := fs.String("mirror", "market/mirror", "镜像根目录")
	curationPath := fs.String("curation", "market/curation/curation.yaml", "curation 增强层文件")
	experts := fs.String("experts", "experts", "现有领域包根（用于技能名冲突检测）")
	out := fs.String("out", "experts", "生成包输出根目录")
	pack := fs.String("pack", "oo-devops", "生成包目录名")
	gen := fs.String("gen", "market/gen", "片段/报告输出目录")
	force := fs.Bool("force", false, "目标包已存在且非本工具生成时仍强制重生成")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cur, err := loadCuration(*curationPath)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(*mirror, "index.json"))
	if err != nil {
		return fmt.Errorf("读取镜像快照: %w（先跑 harvest）", err)
	}
	var idx MirrorIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return fmt.Errorf("镜像快照解析: %w", err)
	}

	packDir := filepath.Join(*out, *pack)
	if err := preparePackDir(packDir, *force); err != nil {
		return err
	}
	// 技能名冲突集：现有 experts 全部技能名（跨包唯一铁律）
	taken, err := existingSkillNames(*experts)
	if err != nil {
		return err
	}
	ctx := &convertCtx{
		mirror:       *mirror,
		curationPath: *curationPath,
		packDir:      packDir,
		packVersion:  "1.1.0",
		cur:          cur,
		idx:          idx,
		taken:        taken,
		rename:       map[string]string{},
		normTaken:    map[string]string{},
		rep:          &ConvertReport{Pack: *pack},
		skillHay:     map[string]string{},
		refSkills:    map[string]bool{},
	}

	// ── 1) 独立技能 ──
	if err := convertStandaloneSkills(ctx); err != nil {
		return err
	}

	// ── 2) 员工 → 专家 ──
	appendix := ""
	if cur.EmployeeAppendix != "" {
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(*curationPath), cur.EmployeeAppendix)); err == nil {
			appendix = strings.TrimSpace(string(b))
		}
	}
	frag := newMCPFragment()
	for _, e := range idx.Employees {
		if err := convertEmployee(ctx, e, appendix, frag); err != nil {
			return err
		}
	}

	// ── 3) 市场 MCP 归化报告（不自动产 conf 条目）──
	if err := writeMCPReport(*gen, *mirror, idx, cur); err != nil {
		return err
	}

	// ── 4) pack.yaml + provenance + 包声明 MCP + 报告 ──
	// ── 3.5) 孤儿技能分桶 → 主题化技能管家员工（批次五十三续）──
	// 亲和匹配后仍无员工引用的技能，按主题关键词分桶建「技能管家」承接；
	// 无桶可归的落入综合运维兜底。分桶确定性：技能名排序后顺序判定。
	librarians := buildLibrarians(ctx)
	for _, lb := range librarians {
		if err := writeLibrarian(ctx, lb); err != nil {
			return err
		}
	}

	packYAML := map[string]any{
		"api_version": 1,
		"name":        *pack,
		"version":     ctx.packVersion,
		"description": fmt.Sprintf("OpenOcta 生态运维技能包：%d 位数字员工 × %d 项运维技能，覆盖中间件、数据库、CI/CD、可观测与云厂商运维（主机与 K8s 集群域归内置核心包 os-basics）",
			len(ctx.emittedExperts), len(ctx.emittedSkills)),
		"provides": map[string]any{
			"experts": ctx.emittedExperts,
			"skills":  ctx.emittedSkills,
		},
		"changelog": "CHANGELOG.md",
	}
	changelog := fmt.Sprintf("# CHANGELOG\n\n## 1.1.0 (2026-09-24)\n\n"+
		"- 三包去重定界：规范化同名技能只落一份（站点多挂载/员工内嵌复刻，%d 条去重）；\n"+
		"- 剔除非运维噪音（AI 多媒体/浏览器爬虫/个人效率/agent 自我基建/编程教程）与主机域技能（归 os-basics）；\n"+
		"- k8s-manage-employee 并入 k8s-employee（K8s 集群域唯一入口 os-basics k8s-health）。\n\n"+
		"## 1.0.0 (2026-09-22)\n\n- 首个统一格式版本：26 位数字员工 + 377 项运维技能；包声明 MCP definition；技能 frontmatter 统一版本。\n",
		len(ctx.rep.Deduped))
	if err := os.WriteFile(filepath.Join(packDir, "CHANGELOG.md"), []byte(changelog), 0o644); err != nil {
		return err
	}
	readme := fmt.Sprintf("# oo-devops（OpenOcta 生态运维技能包）\n\nbq-markettool convert 生成的市场归化包：%d 位数字员工（专家）+ %d 项运维技能\n+ 员工 MCP server 包声明（缺省硬关）。\n\n- 激活员工 MCP：etc/config-<env>.yaml 加同名条目 enabled: true\n- 构建产物禁手改；改内容走 market/curation/patches 后重跑 make market-convert\n",
		len(ctx.emittedExperts), len(ctx.emittedSkills))
	if err := os.WriteFile(filepath.Join(packDir, "README.md"), []byte(readme), 0o644); err != nil {
		return err
	}
	if err := writeYAML(filepath.Join(packDir, "pack.yaml"), packYAML); err != nil {
		return err
	}
	// provenance 只含稳定事实（源/指纹/改名）——不嵌收割时间戳，保证跨收割重生成时
	// 未变更条目的产物字节级稳定（golden 语义；时间记录在 mirror/index.json）。
	prov, _ := json.MarshalIndent(map[string]any{
		"source":    "openocta",
		"base_url":  idx.BaseURL,
		"generator": "bq-markettool convert",
		"skills":    idx.Skills,
		"employees": idx.Employees,
		"renames":   ctx.rep.Renames,
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(packDir, "provenance.json"), prov, 0o644); err != nil {
		return err
	}
	// 包声明 MCP definition 文件（批次五十三：员工 MCP 原生归化——运行时
	// EffectiveMCPServers 合并、站点 conf 激活；conf-merge 片段流已退役）。
	nDefs, err := frag.writePackDefinitions(packDir)
	if err != nil {
		return err
	}
	ctx.rep.MCPFragment = frag.keys()
	if err := os.MkdirAll(*gen, 0o755); err != nil {
		return err
	}
	repJSON, _ := json.MarshalIndent(ctx.rep, "", "  ")
	report := "# convert 报告\n\n```json\n" + string(repJSON) + "\n```\n"
	if err := os.WriteFile(filepath.Join(*gen, "convert-report.md"), []byte(report), 0o644); err != nil {
		return err
	}

	fmt.Printf("生成包 → %s（技能 %d / 专家 %d）\n", packDir, ctx.rep.Skills, ctx.rep.Employees)
	fmt.Printf("员工 MCP 包声明 → %s/mcp/（%d 个 server，缺省不激活；站点 conf enabled 激活）\n", packDir, nDefs)
	fmt.Printf("市场 MCP 归化报告 → %s\n", filepath.Join(*gen, "mcp-report.md"))
	if len(ctx.rep.Skipped) > 0 {
		fmt.Printf("跳过 %d 条（详见报告）\n", len(ctx.rep.Skipped))
	}
	if len(ctx.rep.Deduped) > 0 {
		fmt.Printf("规范化同名去重 %d 条（≡ 幸存副本，详见报告）\n", len(ctx.rep.Deduped))
	}
	fmt.Println("下一步: go run ./cmd/pack-lint -dir " + *out + "  验证生成包过全量校验矩阵")
	return nil
}

// employeeDomain 员工名 → 域标签（取产品核心词：去掉「运维/员工/自动化」等尾缀）。
func employeeDomain(name string) string {
	for _, suffix := range []string{"运维员工", "员工", "运维"} {
		name = strings.TrimSpace(strings.Replace(name, suffix, "", 1))
	}
	if name == "" {
		return "openocta"
	}
	return name
}

// bareRouteDenylist 禁入 route_keywords 的裸泛词（2026-09-19 关键词纪律 + 2026-09-24
// 实弹复发：「什么是 Kubernetes」被亲和补挂的裸词 P6 劫持到 k8s 员工，概念题抢跑成
// 专家咨询）。这些词跨域语义过载——保留在员工产品词（employeeTokens，技能亲和匹配用）
// 与全名短语里，只是不再单独成为路由词；具体产品名（nginx/redis/mysql）语义足够窄，
// 不在拦截面。
var bareRouteDenylist = map[string]bool{
	"kubernetes": true, "k8s": true, "pod": true, "pods": true,
	"docker": true, "container": true, "linux": true, "unix": true,
	"集群": true, "容器": true, "监控": true, "日志": true, "网络": true, "数据库": true,
}

// employeeAliases 员工名派生口语路由词：全名、去尾缀核心词、ASCII 小写形态。
// 例：「Kubernetes 运维员工」→ [Kubernetes 运维员工]（核心词 Kubernetes/kubernetes 是
// 裸泛词，按词表纪律不再单独产出——2026-09-24 A27 劫持复发，引擎侧概念题守卫兜底
// 已装包，本过滤防 convert 再生成）。「Nginx 运维员工」→ […, Nginx, nginx]（具体产品词
// 语义窄，保留单字路由能力）。
func employeeAliases(name string) []string {
	core := employeeDomain(name)
	aliases := []string{name}
	if core != name && !bareRouteDenylist[strings.ToLower(core)] {
		aliases = append(aliases, core)
		if low := strings.ToLower(core); low != core {
			aliases = append(aliases, low)
		}
	}
	return aliases
}

// dedupeStrings 字符串去重（保序）。
func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// employeeTokens 员工标识/名 → 产品词集合（小写；strip -employee 后按 -/空格/下划线切分，
// 另配常见缩写别名展开，如 k8s ↔ kubernetes）。
func employeeTokens(id, name string) []string {
	id = strings.TrimSuffix(id, "-employee")
	id = strings.ReplaceAll(id, "_", "-")
	toks := map[string]bool{}
	for _, t := range strings.FieldsFunc(id+" "+name, func(r rune) bool {
		return r == '-' || r == ' ' || r == '_' || r == '/' || r == '.'
	}) {
		t = strings.ToLower(t)
		if len(t) < 3 {
			continue // 短词（ci/db）泛匹配噪声大，弃用
		}
		if t == "运维" || t == "employee" {
			continue
		}
		toks[t] = true
		switch t { // 缩写别名双向展开
		case "k8s":
			toks["kubernetes"] = true
		case "kubernetes":
			toks["k8s"] = true
		case "es":
			toks["elasticsearch"] = true
		case "elk":
			toks["elk"] = true
		}
	}
	out := make([]string, 0, len(toks))
	for t := range toks {
		out = append(out, t)
	}
	return out
}

// matchSkills 亲和匹配：员工产品词命中技能索引（子串包含）即候选，按命中词数
// 降序取前 cap 个（缺省 12）——控制单专家 on_demand 清单规模。
func (c *convertCtx) matchSkills(id, name string, existing []string) []string {
	toks := employeeTokens(id, name)
	if len(toks) == 0 {
		return nil
	}
	have := map[string]bool{}
	for _, r := range existing {
		have[strings.ToLower(r)] = true
	}
	type cand struct {
		name  string
		score int
	}
	var cands []cand
	for n, hay := range c.skillHay {
		if have[strings.ToLower(n)] {
			continue
		}
		score := 0
		for _, t := range toks {
			if strings.Contains(hay, t) {
				score++
			}
		}
		if score > 0 {
			cands = append(cands, cand{n, score})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	const capN = 12
	if len(cands) > capN {
		cands = cands[:capN]
	}
	out := make([]string, 0, len(cands))
	for _, cd := range cands {
		out = append(out, cd.name)
	}
	return out
}

// convertStandaloneSkills 阶段①：镜像独立技能逐条落地（skip 清单/正文空 → 跳过留痕；
// 冲突名 → uniqueName 改名留痕；curation override 补齐 frontmatter + patch 追加）。
func convertStandaloneSkills(c *convertCtx) error {
	taken := c.taken
	skillSkip := setOf(c.cur.Skills.Skip)
	for _, s := range c.idx.Skills {
		if skillSkip[s.ID] {
			c.rep.Skipped = append(c.rep.Skipped, "skill:"+s.ID)
			continue
		}
		detPath := filepath.Join(c.mirror, s.Detail)
		detRaw, err := os.ReadFile(detPath)
		if err != nil {
			c.rep.Skipped = append(c.rep.Skipped, "skill:"+s.ID+"(详情缺失)")
			continue
		}
		var det SkillDetail
		if err := json.Unmarshal(detRaw, &det); err != nil || strings.TrimSpace(det.Content) == "" {
			c.rep.Skipped = append(c.rep.Skipped, "skill:"+s.ID+"(正文空)")
			continue
		}
		// 规范化同名去重（2026-09-24 重构）：站点同技能多挂载（CamelCase/kebab 双份等）
		// 只落先到的一份；被去重 id 的引用经 rename 映射兜底到幸存副本。
		if prev, ok := c.normTaken[normKey(s.ID)]; ok {
			c.rename["skill:"+s.ID] = prev
			c.rep.Deduped = append(c.rep.Deduped, "skill:"+s.ID+" ≡ "+prev)
			continue
		}
		name := uniqueName(s.ID, taken)
		if name != s.ID {
			c.rep.Renames = append(c.rep.Renames, s.ID+" → "+name)
		}
		c.rename["skill:"+s.ID] = name
		ov := c.cur.Skills.Overrides[s.ID]
		fm := skillFm{
			Name:        name,
			Description: foldText(firstNonEmpty(det.Frontmatter["description"])),
			Mode:        firstNonEmpty(ov.Mode, c.cur.Defaults.SkillMode),
			Version:     firstNonEmpty(ov.Version, fmVersion(det.Frontmatter["version"]), c.packVersion),
			Maturity:    firstNonEmpty(ov.Maturity, c.cur.Defaults.SkillMaturity),
			RequiresMCP: ov.RequiresMCP,
		}
		body := appendPatch(det.Content, s.ID, c.curationPath)
		if err := writeSkill(filepath.Join(c.packDir, "skills", name), fm, body); err != nil {
			return fmt.Errorf("写技能 %s: %w", name, err)
		}
		taken[strings.ToLower(name)] = true
		c.normTaken[normKey(name)] = name
		c.emittedSkills = append(c.emittedSkills, name)
		c.skillHay[name] = strings.ToLower(name + " " + s.Category + " " + foldText(fmString(det.Frontmatter["description"])))
		c.rep.Skills++
		scanPhantom(body, "skill:"+s.ID, c.cur.PhantomToolWords, c.rep)
	}
	return nil
}

// convertEmployee 阶段②单员工：zip 解析校验 → 内嵌技能落地 → skillIds 映射（内嵌优先/
// 同名独立技能兜底/规范化匹配）→ MCP 关联面（tools 授予 + conf 片段）→ agent.yaml +
// prompt 落盘。失败只 skip 留痕不让整包失败（等价 optional 语义）；基础设施错误才返回。
func convertEmployee(c *convertCtx, e MirrorEmp, appendix string, frag *mcpFragment) error {
	cur := c.cur
	if _, skip := findSkip(cur.Employees.Skip, e.ID); skip {
		c.rep.Skipped = append(c.rep.Skipped, "employee:"+e.ID)
		return nil
	}
	cfg, readme, skillZip, err := readEmployeeZip(filepath.Join(c.mirror, e.Zip))
	if err != nil {
		c.rep.Skipped = append(c.rep.Skipped, "employee:"+e.ID+"("+err.Error()+")")
		return nil
	}
	// slug 维度 skip（2026-09-24 修）：镜像侧 e.ID 是数字序号，curation 人工口径是
	// slug（与 overrides 同键）；此前只查 e.ID，skip 黑名单对 slug 恒不命中。
	if _, skip := findSkip(cur.Employees.Skip, cfg.ID); skip {
		c.rep.Skipped = append(c.rep.Skipped, "employee:"+cfg.ID)
		return nil
	}
	if strings.TrimSpace(cfg.Prompt) == "" {
		c.rep.Skipped = append(c.rep.Skipped, "employee:"+e.ID+"(无 prompt)")
		return nil
	}
	ov := cur.Employees.Overrides[cfg.ID]

	// 员工自带技能：解嵌套 zip → 落地名
	var skillRefs []string
	if len(skillZip) > 0 {
		inner, err := extractEmployeeSkills(skillZip)
		if err != nil {
			return fmt.Errorf("员工 %s 技能包解压: %w", cfg.ID, err)
		}
		for _, is := range inner {
			// 员工域 skip（curation skills.skip 键 = "<员工slug>/<内嵌技能名>"）：内嵌
			// 技能没有独立市场 id，黑名单只能挂到员工维度。
			if _, skip := findSkip(cur.Skills.Skip, cfg.ID+"/"+is.Name); skip {
				c.rep.Skipped = append(c.rep.Skipped, "emp:"+cfg.ID+":"+is.Name)
				continue
			}
			// 员工内嵌技能与独立技能同名（规范化）只落独立份——OO 员工 zip 普遍复刻
			// 市场同名技能，此前靠 -ooN 改名双份共存（2026-09-24 重构根治）；引用经
			// rename 兜底到幸存副本，员工 skillIds 不悬空。
			if prev, ok := c.normTaken[normKey(is.Name)]; ok {
				c.rename["emp:"+cfg.ID+":"+is.Name] = prev
				c.rep.Deduped = append(c.rep.Deduped, "emp:"+cfg.ID+":"+is.Name+" ≡ "+prev)
				continue
			}
			name := uniqueName(is.Name, c.taken)
			if name != is.Name {
				c.rep.Renames = append(c.rep.Renames, cfg.ID+":"+is.Name+" → "+name)
			}
			c.taken[strings.ToLower(name)] = true
			c.normTaken[normKey(name)] = name
			c.rename["emp:"+cfg.ID+":"+is.Name] = name
			fm := skillFm{
				Name:        name,
				Description: foldText(is.Description),
				Version:     c.packVersion,
				Mode:        cur.Defaults.SkillMode,
				Maturity:    cur.Defaults.SkillMaturity,
			}
			body := appendPatch(is.Body, cfg.ID+"/"+is.Name, c.curationPath)
			if err := writeSkill(filepath.Join(c.packDir, "skills", name), fm, body); err != nil {
				return fmt.Errorf("写员工技能 %s: %w", name, err)
			}
			c.rep.Skills++
			c.emittedSkills = append(c.emittedSkills, name)
			skillRefs = append(skillRefs, name)
			scanPhantom(body, "emp:"+cfg.ID+":"+is.Name, cur.PhantomToolWords, c.rep)
		}
	}
	// config.skillIds → 落地技能名映射：内嵌技能优先，其次同名独立技能；都不存在则
	// 剔除并报告（等价 optional 语义，不让整包 reload 失败）。
	// 匹配五档：本人内嵌精确/规范化 → 独立技能精确/规范化 → 跨员工内嵌规范化
	// （OO 的 skillIds 用 kebab-case，内嵌 zip 名常见 CamelCase——"sre-engineer" 与
	// "SREEngineer" 规范化后同键；跨员工引用如 mysql-ops 员工引 mysql-dba 内嵌的
	// sql-optimization，去重重构报告的「无对应」清单多为这两档缺口，2026-09-24 回补）。
	for _, sid := range cfg.SkillIDs {
		if name, ok := c.rename["emp:"+cfg.ID+":"+sid]; ok {
			skillRefs = append(skillRefs, name)
			continue
		}
		if name, ok := matchNormalized("emp:"+cfg.ID+":", sid, c.rename); ok {
			skillRefs = append(skillRefs, name)
			continue
		}
		if name, ok := c.rename["skill:"+sid]; ok {
			skillRefs = append(skillRefs, name)
			continue
		}
		if name, ok := matchNormalized("skill:", sid, c.rename); ok {
			skillRefs = append(skillRefs, name)
			continue
		}
		if name, ok := matchEmbeddedNormalized(sid, c.rename); ok {
			skillRefs = append(skillRefs, name)
			continue
		}
		c.rep.Skipped = append(c.rep.Skipped, fmt.Sprintf("employee:%s ref:%s(无对应技能)", cfg.ID, sid))
	}
	skillRefs = dedupeNormalized(skillRefs)
	// 技能亲和匹配（批次五十三续，docs/PLUGIN_CONTAINER_SPEC.md 挂账项）：curation
	// skillIds 只覆盖员工自报技能——独立技能多数成了无人引用的储备。按员工产品词
	// ↔ 技能名/分类/描述的包含匹配补挂摘（封顶 12，显式声明优先已去重）。
	matched := c.matchSkills(cfg.ID, firstNonEmpty(ov.Name, cfg.Name), skillRefs)
	if len(matched) > 0 {
		skillRefs = append(skillRefs, matched...)
		c.rep.MatchedSkills += len(matched)
	}
	for _, r := range skillRefs {
		c.refSkills[r] = true
	}

	// MCP 关联面：tools 授予 + conf 片段（server key 统一前缀防撞既有 conf）。
	// curation tools: 非空 = 平台工具面授予替换员工自带 mcpServers（frag 仍产出）。
	var grants []grantYAML
	usePlatformTools := len(ov.Tools) > 0
	if usePlatformTools {
		grants = append(grants, ov.Tools...)
		c.rep.ToolsOverridden = append(c.rep.ToolsOverridden, cfg.ID)
	}
	if !ov.SkipMCP {
		var keys []string
		for k := range cfg.McpServers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			srv := cfg.McpServers[k]
			fragKey := cur.Defaults.ServerKeyPrefix + k
			if !usePlatformTools {
				grants = append(grants, grantYAML{Server: fragKey})
			}
			if err := frag.add(fragKey, srv, c.rep, cfg.ID); err != nil {
				return err
			}
		}
	}

	ag := agentYAML{
		Slug:           "imports/" + cfg.ID,
		Name:           firstNonEmpty(ov.Name, cfg.Name, cfg.ID),
		Layer:          "expert",
		Kind:           "llm",
		Temperature:    cur.Defaults.EmployeeTemperature,
		MaxIterations:  cur.Defaults.EmployeeMaxIterations,
		PromptFile:     "prompt.md",
		PromptIncludes: []string{"_shared/prompts/platform-matrix.md"},
		Skills:         skillRefs,
		Tools:          grants,
		DispatchAllow:  []string{},
		RoutePriority:  firstNonEmpty(ov.RoutePriority, cur.Defaults.EmployeeRoutePriority),
		RouteGroup:     firstNonEmpty(ov.RouteGroup, cur.RouteGroupMap[empCategory(e.ID, c.idx)], cur.Defaults.EmployeeRouteGroupFallback),
		Domain:         []string{employeeDomain(firstNonEmpty(ov.Name, cfg.Name, cfg.ID))},
		// 路由词增强（批次五十三续）：curation 词 + 员工名派生产品词（去重）——
		// 纯市场原始词（人均 ~3 个窄词）口语基本不可达，员工成死资产。
		RouteKeywords: dedupeStrings(append(ov.RouteKeywords, employeeAliases(firstNonEmpty(ov.Name, cfg.Name, cfg.ID))...)),
		Symptoms:      ov.Symptoms,
		RouteDesc:     foldText(cfg.Description),
	}
	c.emittedExperts = append(c.emittedExperts, ag.Slug)
	empDir := filepath.Join(c.packDir, sanitizeName(cfg.ID))
	if err := os.MkdirAll(empDir, 0o755); err != nil {
		return err
	}
	if err := writeYAML(filepath.Join(empDir, "agent.yaml"), ag); err != nil {
		return err
	}
	prompt := strings.TrimSpace(cfg.Prompt)
	if appendix != "" {
		prompt += "\n\n" + appendix
	}
	if err := os.WriteFile(filepath.Join(empDir, "prompt.md"), []byte(prompt+"\n"), 0o644); err != nil {
		return err
	}
	if readme != "" {
		_ = os.WriteFile(filepath.Join(empDir, "README.md"), []byte(readme), 0o644)
	}
	scanPhantom(prompt, "employee:"+cfg.ID, cur.PhantomToolWords, c.rep)
	c.rep.Employees++
	return nil
}

// ── 辅助 ──

func preparePackDir(packDir string, force bool) error {
	if _, err := os.Stat(packDir); err != nil {
		return os.MkdirAll(packDir, 0o755)
	}
	prov := filepath.Join(packDir, "provenance.json")
	if _, err := os.Stat(prov); err != nil && !force {
		return fmt.Errorf("%s 已存在且非本工具生成物（无 provenance.json）；确认可覆盖请加 -force", packDir)
	}
	return os.RemoveAll(packDir)
}

// existingSkillNames 收集现有领域包根下全部技能名（跨包唯一名空间的冲突检测集）。
// 键统一小写：生成物要同时活在大小写不敏感（macOS/Windows 检出）与敏感（Linux 运行）
// 文件系统上，技能唯一性按 casefold 判定才安全。
func existingSkillNames(expertsRoot string) (map[string]bool, error) {
	out := map[string]bool{}
	collect := func(dir string) {
		sub, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, d := range sub {
			if d.IsDir() {
				out[strings.ToLower(d.Name())] = true
			}
		}
	}
	packs, err := os.ReadDir(expertsRoot)
	if err != nil {
		return out, nil // experts 根不存在（fresh 环境）= 无既有冲突
	}
	for _, p := range packs {
		if !p.IsDir() {
			continue
		}
		collect(filepath.Join(expertsRoot, p.Name(), "skills"))
		collect(filepath.Join(expertsRoot, "_shared", "skills"))
	}
	return out, nil
}

func setOf(ss []string) map[string]bool {
	m := map[string]bool{}
	for _, s := range ss {
		m[s] = true
	}
	return m
}

func findSkip(list []string, id string) (int, bool) {
	for i, s := range list {
		if s == id {
			return i, true
		}
	}
	return -1, false
}

func uniqueName(want string, taken map[string]bool) string {
	if want != "" && !taken[strings.ToLower(want)] {
		return want
	}
	for i := 2; ; i++ {
		cand := want + "-oo" + fmt.Sprint(i)
		if !taken[strings.ToLower(cand)] {
			return cand
		}
	}
}

var ctrlRe = regexp.MustCompile(`[\t\r\n]+`)
var spaceRe = regexp.MustCompile(`\s{2,}`)

// foldText 折叠换行/制表为单空格（防 frontmatter 键注入，同平台 CreateSkill 既有规则）。
func foldText(s string) string {
	s = ctrlRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func firstNonEmpty(vals ...any) string {
	for _, v := range vals {
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				return strings.TrimSpace(t)
			}
		case nil:
		default:
			s := fmt.Sprint(t)
			if strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func fmVersion(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// appendPatch 若 curation/patches/<id>/body.append.md 存在则追加（内容级人工增强的机械入口）。
func appendPatch(body, id, curationPath string) string {
	p := filepath.Join(filepath.Dir(curationPath), "patches", id, "body.append.md")
	if raw, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		return strings.TrimRight(body, "\n") + "\n\n" + strings.TrimSpace(string(raw)) + "\n"
	}
	return body
}

func scanPhantom(text, tag string, words []string, rep *ConvertReport) {
	lower := strings.ToLower(text)
	for _, w := range words {
		if strings.Contains(lower, strings.ToLower(w)) {
			rep.PhantomTools = append(rep.PhantomTools, tag+" → "+w)
		}
	}
}

func empCategory(empID string, idx MirrorIndex) string {
	return "" // 员工列表 category 字段脏（spec §1），v1 一律走 fallback/人工 override
}

// matchEmbeddedNormalized 跨员工内嵌兜底：sid 对任意员工内嵌技能名做规范化匹配。
// 键形如 "emp:<cfgID>:<name>"，取末段名字段比较；候选键排序保证确定性（map 迭代无序，
// convert 产物要求字节级稳定）。
func matchEmbeddedNormalized(sid string, rename map[string]string) (string, bool) {
	want := normKey(sid)
	var cands []string
	for k, name := range rename {
		if !strings.HasPrefix(k, "emp:") {
			continue
		}
		if i := strings.LastIndex(k, ":"); i >= 0 && normKey(k[i+1:]) == want {
			cands = append(cands, k+"→"+name)
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	sort.Strings(cands)
	name := cands[0][strings.Index(cands[0], "→")+len("→"):]
	return name, true
}

// normKey 技能名规范化键：去分隔符 + 小写（OO skillIds kebab vs 内嵌 zip CamelCase 的桥）。
func normKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r != '-' && r != '_' && r != ' ' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matchNormalized 在 rename 前缀空间内按规范化键查找技能。
func matchNormalized(prefix, sid string, rename map[string]string) (string, bool) {
	want := normKey(sid)
	for k, name := range rename {
		if strings.HasPrefix(k, prefix) && normKey(strings.TrimPrefix(k, prefix)) == want {
			return name, true
		}
	}
	return "", false
}

// dedupeNormalized 技能引用列表按规范化键去重（保序）。
func dedupeNormalized(names []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		k := normKey(n)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
	}
	return out
}

func writeYAML(path string, v any) error {
	raw, err := yaml.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// fmString frontmatter map 值的字符串安全取值（any → string，非字符串原样空串）。
func fmString(v any) string {
	s, _ := v.(string)
	return s
}

// writeSkill 生成 SKILL.md：yaml.Marshal 保证 frontmatter 恒为合法 YAML。
func writeSkill(dir string, fm skillFm, body string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	fmRaw, err := yaml.Marshal(fm)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("---\n")
	b.Write(fmRaw)
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimLeft(body, "\n"))
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteString("\n")
	}
	return os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(b.String()), 0o644)
}
