// 领域包契约类型与平台 slug 单源（自 packs.go 拆出）：链步骤/清单/元数据结构与
// 平台治理链成员常量。校验规则见 chain_v2.go ValidateChainSteps。
package agents

// 包来源（批次五十三：手写核心包与市场导入包统一身份，市场运行时按此裁决可卸载性）。
const (
	PackSourceCore   = "core"   // 手写/种子包：随平台治理，不可卸载不可禁用
	PackSourceMarket = "market" // 市场导入包：可升级/卸载/包级启停（bq_plugin 面裁决）
)

// PackAPIVersion 当前平台领域包契约版本（agent.yaml/pack.yaml 的 api_version 门）。
const PackAPIVersion = 1

// DefaultMaxDepth 静态派发深度上限缺省（conf.Scheduler.MaxDepth 为 0 时同取此值；
// pack-lint 等离线校验器无 conf，用本缺省做最深链校验）。
const DefaultMaxDepth = 5

// HardRuleTarget 硬规则（处置/执行意图，intent.go 代码级治理铁律）固定引用的治理链入口
// ——引用闭包锁定的锚点之一（spec §2.1）。
const HardRuleTarget = "workflow/fault-diagnosis"

// JudgeWorkflowSlug 结论合议链 slug（spec 2026-09-15-verdict-judge-design）：包链顶装载期
// 自动授予的派发边目标。平台 slug 单源（批次五十三续：scheduler 消费本常量，不再自持副本
// ——engine 依赖 agents 是合法方向，反向才禁止）。
const JudgeWorkflowSlug = "workflow/verdict-judge"

// 平台治理/执行链成员 slug（批次五十三续：单源化，scheduler 编排代码一律引用常量）。
const (
	HealPlanSlug      = "workflow/heal-plan"        // 方案环节（失败即链断）
	HealExecuteSlug   = "workflow/heal-execute"     // 执行器（engine，代码直驱）
	ChangeControlSlug = "compliance/change-control" // 风险评估（只升不降）+ 审批/验证治理边 caller
	PostVerifySlug    = "compliance/post-verify"    // 处置验证（前后快照对比，fail-open 防线）
	AskOpsSlug        = "platform/ask-ops"          // 兜底自答 + 工具服务底座 + 采集扇出成员
)

// platformChainEssentials 平台执行/审批链必需成员（scheduler 代码硬编码直派，spec §2.1）：
// 禁用即断链（风险评估/方案/执行器）或执行无验证（post-verify fail-open）——治理铁律的
// 组成部分，不是可插拔专家。缺失=启动失败（执行链会运行时断）；未锁定=自动闭锁+警告。
var platformChainEssentials = []string{
	HardRuleTarget,    // 硬规则处置意图入口
	HealPlanSlug,      // 方案环节（失败即链断）
	HealExecuteSlug,   // 执行器（engine，代码直驱）
	ChangeControlSlug, // 风险评估（只升不降）+ 审批/验证治理边 caller
	PostVerifySlug,    // 处置验证（前后快照对比，fail-open 防线）
	AskOpsSlug,        // 兜底自答 + 工具服务底座 + 采集扇出成员
}

// packKnownChains 包内允许声明的 workflow/ 白名单：编排实现在 scheduler 硬编码，包声明
// 其它 workflow/ slug 会落通用直派语义错位——workflow/ 前缀保留命名空间，白名单制（spec §2.2）。
// - system-patrol：平台已知链入口（patrolFlow）；
// - perf-tuning：历史 P2 入口，叶子语义（无专属编排），slug 前缀为历史命名不迁移。
// fault-diagnosis 等其余链条成员属平台治理，固定在 _shared/。
var packKnownChains = map[string]bool{
	"workflow/system-patrol": true,
	"workflow/perf-tuning":   true,
}

// ChainStep 链步骤（v2：节点六类 agent|tool|condition|approval|notify|execute；type 缺省 agent
// 即 v1 线性只读链，老 chain.yaml 零改动可跑）。校验规则见 chain_v2.go ValidateChainSteps。
type ChainStep struct {
	Type        string `yaml:"type"`        // agent(缺省)|tool|condition|approval|notify|execute|parallel
	Agent       string `yaml:"agent"`       // agent 节点：叶子专家 slug（禁 engine 与 workflow/ 前缀）
	Instruction string `yaml:"instruction"` // agent 节点：委派指令模板，{{input}} 占位用户输入
	// Skill agent 节点专用可选（链钉技能，spec 2026-09-30-chain-skill-pin）：钉扎技能=
	// 该步强制 static 注入技能全文执行（不靠 LLM 自觉 use_skill）；instruction 可留空
	//（技能即指令）。YAML 兼容裸串与 {name,version} 双形态（SkillRef）。技能库联动
	// 校验（存在性/版本=error、未挂专家=warning）在装载/保存两调用点，不在本结构体。
	Skill    *SkillRef      `yaml:"skill,omitempty"`
	Tool     string         `yaml:"tool"`     // tool 节点：MCP 工具真名（只读面）
	Args     map[string]any `yaml:"args"`     // tool 节点：参数模板（值支持 {{input}}/{{host}}）
	When     *ChainWhen     `yaml:"when"`     // condition 节点：判定条件
	Then     []ChainStep    `yaml:"then"`     // condition 节点：命中分支（可嵌套 condition，spec §15.2）
	Else     []ChainStep    `yaml:"else"`     // condition 节点：未命中分支（可省）
	Prompt   string         `yaml:"prompt"`   // approval 节点：闸门问语（批准=继续跑链，不是命令执行）
	Message  string         `yaml:"message"`  // notify 节点：通知文案模板
	Reason   string         `yaml:"reason"`   // execute 节点：处置理由（审批卡/审计人读）
	Steps    []string       `yaml:"steps"`    // execute 节点：预置命令（必过黑名单/审批闸门，spec §14）
	Rollback string         `yaml:"rollback"` // execute 节点：回退说明（可选）
	Branches []ChainBranch  `yaml:"branches"` // parallel 节点：并发分支（仅 agent/tool，spec §15.1）
}

// ChainBranch 并行分支（spec 2026-09-18-chain-v2-workflow §15.1）：线性 agent/tool 节点，
// goroutine+WaitGroup 并发执行（照 faultChain 扇出模式）；治理与判定节点必须串行。
type ChainBranch struct {
	Name  string      `yaml:"name"`
	Steps []ChainStep `yaml:"steps"`
}

// ChainWhen 条件判定域（spec 2026-09-18-chain-v2-workflow §3）：判定对象=最近一份产出
// 报告的节点；判定是确定性代码不是 LLM（engine 侧 evalChainWhen）。
type ChainWhen struct {
	Field string `yaml:"field"` // confidence|has_exec_advice|keyword|report|变量路径
	Op    string `yaml:"op"`    // eq|ne|in|contains
	Value any    `yaml:"value"` // 字符串 / []string / bool
	// Pointer JSON Pointer（RFC 6901，如 /severity、/recommendation/action）：
	// 非空时先按 Field 取值（图模型变量路径或 v2 report），再走指针下钻，
	// 最后用 Op 比较目标值。空=直接比较 Field 的值（兼容存量）。
	// 图模型习惯写法 field=n1.output.json，把上游报告整包作为判定对象。
	Pointer string `yaml:"pointer,omitempty"`
}

// ChainDef 领域包声明的诊断链（chain.yaml；spec 编排链数据化 v1）。
// 语义：链=诊断流水线（线性只读步骤 + 聚合报告）；wantPlan 或聚合建议执行时，
// 平台自动衔接治理闭环（planAndApprove：方案→风险评估→审批→执行→验证）——治理不归包管。
type ChainDef struct {
	Slug          string      `yaml:"slug"` // workflow/ 前缀（chain.yaml 声明即白名单）
	Name          string      `yaml:"name"`
	RoutePriority string      `yaml:"route_priority"` // 必填（链入口须可路由）；禁 P0（红线是专家域）
	RouteGroup    string      `yaml:"route_group"`
	RouteKeywords []string    `yaml:"route_keywords"`
	Symptoms      []string    `yaml:"symptoms"`
	RouteDesc     string      `yaml:"route_desc"`
	Steps         []ChainStep `yaml:"steps"`
	Dir           string      `yaml:"-"`
	pack          string      `yaml:"-"`

	// Version spec 版本号：0/缺省=v2 树模型；≥3=图模型（spec 2026-10-22 §5.1）。
	Version int `yaml:"version"`
	// Graph 图模型（version≥3 时由解析层填入；v2 树模型恒 nil）。
	//
	// 为什么图模型不直接顶替 Steps：路由条目合成、链顶 def 合成、Registry 注册等
	// 下游消费方只认 ChainDef 的扁平字段——把图塞进 Steps 会让「图的边」在
	// 「步骤数组」里失去类型表达的余地。改成挂指针，v2 路径零改动。
	Graph *GraphDef `yaml:"-"`
}

// IsGraph 图模型链（version≥3 且图已解析）。
func (c *ChainDef) IsGraph() bool { return c != nil && c.Graph != nil }

// Pack 来源包名（消费方禁读私有字段；custom 链为 "custom"）。
func (c *ChainDef) Pack() string { return c.pack }

// PackMCPDep 包级 MCP 环境前提（Phase D depends_on.mcp）。
type PackMCPDep struct {
	Name       string `yaml:"name"`
	MinVersion string `yaml:"min_version"`
}

// PackDepends 包声明的环境前提（Phase D）：装这个包需要什么。与专家实例装配
// （agent.yaml skills/tools）职责不同，不注入、不替代——二者都校验，漂移靠血缘可见。
type PackDepends struct {
	Skills []SkillRef   `yaml:"skills"` // 裸串或 {name,version}（SkillRef 兼容；optional 无意义忽略）
	MCP    []PackMCPDep `yaml:"mcp"`
}

// PackProvides 包声明的能力产出（Phase D）：仅索引/展示，无自动选型消费者（决策锁死）。
type PackProvides struct {
	Skills  []string `yaml:"skills"`
	Experts []string `yaml:"experts"`
}

// PackManifest 包清单（pack.yaml）。
type PackManifest struct {
	APIVersion  int           `yaml:"api_version"`
	Name        string        `yaml:"name"`
	Version     string        `yaml:"version"`
	Description string        `yaml:"description"`
	DependsOn   *PackDepends  `yaml:"depends_on"` // 可选；nil=无环境前提
	Provides    *PackProvides `yaml:"provides"`   // 可选
	Changelog   string        `yaml:"changelog"`  // 可选；包内相对路径（展示字段）
	// RequiresCredentials 包声明的凭证类型前提（凭证平面 P2，spec §16）：声明本包专家
	// 采集需要哪类凭证（如 [ssh]）。警告级——实例是运行数据，缺失只提示不阻塞 reload。
	RequiresCredentials []string `yaml:"requires_credentials"`
	// UserConfig 包级用户配置项声明（批598E，spec plugin-market-phase2 §6）：可选项，
	// 逐项法度校验在装载期 fail-fast（validatePackUserConfig）。
	UserConfig []PackUserConfigOption `yaml:"user_config,omitempty"`
}

// PackUserConfigOption 包级用户配置项声明（批598E）：pack.yaml `user_config:` 列表的
// 一项。这是**声明面**（包作者写死在包里）；用户的实际值落盘在 data/plugins/<pack>/
// config.yaml（服务层 userconfig.go），运行时消费（${cfg:key} 注入）挂账——触发条件
// 见 spec §6（出现首个真包声明且需要运行时取值）。
//
// 字段语义：Key 键名（法度 ^[a-z][a-z0-9_]{0,63}$，包内唯一）；Label 展示名（管理页
// 表单用）；Type 值类型（string|bool|number，封闭词表）；Required 必填（缺=诊断
// config_incomplete，SetUserConfig 拒绝写缺）；Sensitive 敏感值（回显打码、审计只记
// 键名）；Default 缺省值（可选，类型须与 Type 匹配——装载期校验）。
type PackUserConfigOption struct {
	Key       string `yaml:"key" json:"key"`
	Label     string `yaml:"label" json:"label"`
	Type      string `yaml:"type" json:"type"` // string|bool|number
	Required  bool   `yaml:"required" json:"required"`
	Sensitive bool   `yaml:"sensitive" json:"sensitive"`
	Default   any    `yaml:"default,omitempty" json:"default,omitempty"`
}

// PackMeta 包元数据（名册 API 与 reload 反馈用）。
type PackMeta struct {
	Name        string   `json:"name"`
	Dir         string   `json:"dir"`
	Description string   `json:"description,omitempty"`
	Version     string   `json:"version,omitempty"`
	APIVersion  int      `json:"api_version"`
	Source      string   `json:"source"`           // core|market（批次五十三：包身份）
	Origin      string   `json:"origin,omitempty"` // 市场来源（provenance.json base_url 域名）
	Experts     []string `json:"experts"`
	// Skills 包内技能名（<pack>/skills/*/SKILL.md 的目录名，装载期扫描；批次六百二十六）：
	// 用户作用域"关包 ⇒ 包内技能一并不可用"的归属推导源（技能库本身不带包归属）。
	Skills              []string            `json:"skills,omitempty"`
	DependsOn           *PackDepends        `json:"depends_on,omitempty"` // Phase D：环境前提（service 层校验用 + 展示）
	Provides            *PackProvides       `json:"provides,omitempty"`
	RequiresCredentials []string            `json:"requires_credentials,omitempty"` // 凭证类型前提（警告级）
	Changelog           string              `json:"changelog,omitempty"`
	AnalyzerMap         map[string][]string `json:"analyzers,omitempty"`        // A1 确定性巡检：域 slug → 检查器组（analyzers.yaml）
	AnalyzerSources     map[string]string   `json:"analyzer_sources,omitempty"` // A7：域 slug → 检查源（缺省 sysprobe；k8sgpt）
	KnowledgeDocs       int                 `json:"knowledge_docs,omitempty"`   // 包内知识文档数（knowledge/）
	RenderRules         int                 `json:"render_rules,omitempty"`     // 包内图表规则数（render/charts.yaml）
	WriteTools          []string            `json:"write_tools,omitempty"`      // 包声明写工具（治理展示）
	// UserConfig 包级用户配置项声明（批598E）：schema 面透给管理视图
	// （PluginAdminView.UserConfigSchema）；用户实际值在服务层 userconfig.go 落盘面。
	UserConfig []PackUserConfigOption `json:"user_config,omitempty"`
}
