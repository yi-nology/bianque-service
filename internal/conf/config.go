// Package conf 提供 bianque 配置加载：-env 选择 etc/config-<env>.yaml。
package conf

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/ekit/nacos"
	"gopkg.in/yaml.v3"
)

// Duration 支持 yaml 中 "30m"/"45s" 形式（yaml.v3 原生不解析 time.Duration）。
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("非法时长 %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Std() time.Duration { return time.Duration(d) }

// ModelPricing 单模型定价（USD / 1M tokens；yaml llm.pricing 键值对值）。
type ModelPricing struct {
	InputPerM  float64 `yaml:"input_per_m"`
	OutputPerM float64 `yaml:"output_per_m"`
}

// LLMConfig 大模型服务配置（OpenAI 兼容端点）：文件配置为基座，设置页经 DB 覆盖层
// 热更新（internal/service settings_svc 合并后重建模型链）。
type LLMConfig struct {
	BaseURL     string `yaml:"base_url"`     // OpenAI 兼容端点（百炼）
	APIKeyEnv   string `yaml:"api_key_env"`  // 从环境变量读 API Key，不落配置文件
	Model       string `yaml:"model"`        // 缺省链（快模型）：意图/聚合/stub
	StrongModel string `yaml:"strong_model"` // 强模型链：StrongPrefixes 前缀的 agent 走该模型
	// FallbackModel 备份模型（failover）：主模型 429/5xx/网络/超时且调用方未取消时
	// 整请求切备模型重放（ReAct 主路径与意图分类同享）。空或与 model 相同=不启用。
	FallbackModel string `yaml:"fallback_model"`
	// ContextTokens 模型上下文窗口（0=默认 128k）；MaxOutputTokens 单次输出上限
	// （0=由窗口派生，下限 4096）；Timeout 单次请求超时（0=默认 60s）。按部署模型
	// 实际参数配置，避免默认值与真实窗口失配。
	ContextTokens   int      `yaml:"context_tokens"`
	MaxOutputTokens int      `yaml:"max_output_tokens"`
	Timeout         Duration `yaml:"timeout"`
	// StrongPrefixes 强模型链前缀（agent slug 前缀匹配）。空=内置默认
	// [workflow/heal-plan, specialists/security-assistant]（治理敏感/生成类）。
	StrongPrefixes []string `yaml:"strong_prefixes"`
	// Breaker 主模型熔断（配 failover 使用）：连续 trip 次失败后开熔断，冷却期内
	// 主模型调用立即失败——包在 FailoverModel 主模型位时表现为「跳过注定失败的主
	// 模型直接切备」，故障期不再每环节先吃满一次主模型超时。冷却期满放行单个半开
	// 探测，成功闭合、失败重开。enable 缺省开；fallback 未配置时不装配（无备
	// 可切，fail-fast 只会让抖动更快变成硬失败）。
	Breaker struct {
		Enable   *bool    `yaml:"enable"`   // 三态：nil=缺省开
		Trip     int      `yaml:"trip"`     // 连续失败阈值（默认 3）
		Cooldown Duration `yaml:"cooldown"` // 冷却期（默认 2m）
	} `yaml:"breaker"`
	// Pricing 单模型定价（USD / 1M tokens，键=模型名精确匹配）：配了控制台才显示成本估算。
	// llm_usage 落库时计价并累加会话 cost_usd 列；未配价的调用成本记 0（不阻塞）。
	Pricing map[string]ModelPricing `yaml:"pricing"`
	// CallConcurrency 单模型在飞调用上限（批次四十四，对标 ZCode workflow-concurrency
	// -governor）：按模型名限并发——扇出（故障链 4 路并行/巡检多域/并行链分支）同时打
	// 同一端点时的 429 风暴治理。0=不限（缺省，保守默认）；排队等待计入调用耗时。
	CallConcurrency int `yaml:"call_concurrency"`
}

// Config 顶层配置（语义见 PHASE1_PLAN.md §2 决策 8 / §3）。
type Config struct {
	// Mode 运行模式：standalone（默认，SQLite 零依赖）| cluster（Phase③，契约先行）。
	Mode string `yaml:"mode"`

	Server struct {
		Host string `yaml:"host"`
		Port int    `yaml:"port"`
	} `yaml:"server"`

	Storage struct {
		Mode   string `yaml:"mode"` // sqlite | postgres
		SQLite struct {
			Path string `yaml:"path"`
		} `yaml:"sqlite"`
		Postgres struct {
			DSN string `yaml:"dsn"`
		} `yaml:"postgres"`
	} `yaml:"storage"`

	Redis struct {
		Addr string `yaml:"addr"` // cluster 模式：timertask RedisBackend / distlock（Phase③）
	} `yaml:"redis"`

	NATS struct {
		URL string `yaml:"url"` // 事件外发（可选；空=仅 PG+SSE）
	} `yaml:"nats"`

	Cluster struct {
		InstanceID string `yaml:"instance_id"` // 副本标识（默认 hostname）；选主 holder 与会话认领
		// RecoverStall 本副本/孤儿 running 会话的事件静默回收阈值（0=缺省 10m）。
		// 双进程杀主实测与慢链路环境可调短/调长。
		RecoverStall Duration `yaml:"recover_stall"`
		// RecoverDeadOwner 他副本死主回收阈值（0=缺省 30m）。杀主实测可调短。
		RecoverDeadOwner Duration `yaml:"recover_dead_owner"`
	} `yaml:"cluster"`

	// Automation 定时自动化（spec 2026-09-11-automation）：调度引擎按 mode 自动选
	// ekit timertask 后端（standalone=LocalBackend / cluster=RedisBackend），本节仅配额。
	Automation struct {
		MaxTotal int `yaml:"max_total"` // 规则总数上限（防失控；缺省 200）
	} `yaml:"automation"`

	Knowledge struct {
		Dir      string `yaml:"dir"`      // 本地知识库目录（rag.Local TF-IDF 检索；空=禁用）
		Flywheel *bool  `yaml:"flywheel"` // 知识飞轮：会话成功后归档进 cases/（缺省 true）
	} `yaml:"knowledge"`

	// Attachments 会话附件面（批次八十三，对标 CubePlex 聊天附件）：先传后绑，
	// 文本类内容按轮注入 LLM（路由面不污染），图片/二进制存盘可下载。
	Attachments struct {
		Enabled               *bool  `yaml:"enabled"`                 // 总闸（缺省 true；false=上传 403，存量语义零变化）
		MaxFileMB             int    `yaml:"max_file_mb"`             // 单文件上限（缺省 10）
		MaxFilesPerMessage    int    `yaml:"max_files_per_message"`   // 单条消息附件数上限（缺省 5）
		InjectMaxKB           int    `yaml:"inject_max_kb"`           // 单附件注入 LLM 的文本上限（缺省 48，超出截断标注）
		Dir                   string `yaml:"dir"`                     // 落盘根（缺省 data/attachments，相对工作目录）
		UnboundRetentionHours int    `yaml:"unbound_retention_hours"` // 未绑定文件留存（缺省 24h，启动清扫）
	} `yaml:"attachments"`

	// RAG 知识检索后端选择（2026-09-28 Milvus 解禁批）：backend=local（缺省，TF-IDF
	// 零依赖）| milvus（向量语义检索，需 embedding 面配齐）。milvus 配置不全时启动
	// 回退 local 并告警——检索面永不因向量面缺失而禁用。
	RAG struct {
		Backend string `yaml:"backend"` // local | milvus
		Milvus  struct {
			Address    string `yaml:"address"`    // host:port（compose 网络内 milvus:19530）
			Collection string `yaml:"collection"` // 缺省 agentkit_knowledge
		} `yaml:"milvus"`
		Embedding struct {
			BaseURL   string `yaml:"base_url"`    // OpenAI 兼容 /v1 根（不含 /embeddings）
			APIKeyEnv string `yaml:"api_key_env"` // key 的环境变量名
			Model     string `yaml:"model"`
			Dim       int    `yaml:"dim"` // 向量维度（需与模型输出一致）
		} `yaml:"embedding"`
	} `yaml:"rag"`

	// Experts 领域包根目录（平台化，spec §3）：专家定义外置唯一事实源；缺失或为空时
	// 首次启动从内嵌 seed 模板自动落盘（只补缺不覆盖）。默认 ./experts（相对工作目录）。
	Experts struct {
		Dir string `yaml:"dir"`
	} `yaml:"experts"`

	// Skills 技能上下文预算（批次五十三，对标 ZCode 渐进披露预算）：清单超限确定性
	// 降级、use_skill 全文截断。0=缺省（list 20000 / cap 100000）；负数=显式不限。
	Skills struct {
		ListBudget int `yaml:"list_budget_bytes"` // on_demand 清单注入预算（缺省 20000）
		ContentCap int `yaml:"content_cap_bytes"` // use_skill 全文上限（缺省 100000）
	} `yaml:"skills"`

	// WebSearch P5 概念类兜底的公开资料检索（SearXNG 自建实例）。base_url 空=关闭：
	// 概念类问题走引导话术如实降级（不派发环节、不产生 LLM 调用）。
	WebSearch struct {
		BaseURL string   `yaml:"base_url"` // SearXNG 实例（如 http://127.0.0.1:8888；实例需开启 format=json）
		TopK    int      `yaml:"top_k"`    // 每次检索条数（默认 5）
		Timeout Duration `yaml:"timeout"`  // 单次检索超时（默认 10s）
	} `yaml:"websearch"`

	// IM 入站通道（批次八十二，对标 Octop gateway「出站连接型」选型）：统一入站 →
	// 会话绑定（同锚点续会话）→ 串行+连发合并 → 诊断 → 终态回投（缓冲合并档）。
	// Loopback 回环通道供 e2e/本地演示（BQ_IM_LOOPBACK=1 强开）；Channels 批次
	// 九十三起为一次性 seed 源（首启落库 bq_im_channel 后以控制台为单源），
	// 缺省空+库空=不拉起——装包≠开洞（MCP 同哲学）。
	IM struct {
		Enabled  bool `yaml:"enabled"`  // 总闸（回环通道自证不依赖总闸）
		Loopback bool `yaml:"loopback"` // 回环通道：HTTP 注入 + 出站回执
		// LoopbackMember 第二回环实例（批次八十五，BQ_IM_LOOPBACK_MEMBER=1 强开）：
		// 通道 loopback-m，群路由 member 档——e2e 同实例双态验证用。
		LoopbackMember bool        `yaml:"loopback_member"`
		Channels       []IMChannel `yaml:"channels"`
	} `yaml:"im"`

	// Nacos 留空（ServiceName 为空）即不注册——standalone 零依赖的关键。
	Nacos nacos.Bootstrap `yaml:"nacos"`

	MCP struct {
		Servers map[string]MCPServer `yaml:"servers"`
		// Concurrency url 模式 server 全局并发档（批次五十六，对标 ZCode 注解→
		// concurrentSafe 映射）：serial=整 server 互斥（缺省，k8sgpt 类上游并发
		// 缺陷的保守档）；annotations=注解驱动（readOnly+idempotent 读读并行、
		// 其余互斥，依赖 agentkit v0.10.19 目录注解）。concurrent 全并发档仅在
		// per-server 提供（自担风险，不给全局缺省）。
		Concurrency string   `yaml:"concurrency"`
		ToolTimeout Duration `yaml:"tool_timeout"` // 单次 MCP 工具调用超时（覆盖 agent 采集面；调度器真执行路径暂为固定 120s），缺省 2m
		// OutputBudget 单次工具输出预算字节（A4，spec 2026-09-14-aiops-uplift-design §4）：
		// 超限头尾截断+全文落盘 spill_dir。0=缺省 64KB；负数=关闭。
		OutputBudget int `yaml:"output_budget_bytes"`
		// ConnectTimeout 连接+列工具缺省预算（批次五十六 B 超时分层：连接/列举与
		// 调用分离；per-server timeout 覆盖此值；0=agentkit 缺省 30s）。探活另有
		// 独立 5s 预算（agentkit DefaultProbeTimeout，不占本值）。
		ConnectTimeout Duration `yaml:"connect_timeout"`
		// SpillDir 预算溢出落盘根目录（实际路径 <spill_dir>/<session_id>/）；空=data/spills。
		SpillDir string `yaml:"spill_dir"`
		// MaskOutput 低敏感掩码回填（A3，spec §3）：工具输出 IPv4/会话主机 → «Tn» 进 LLM，
		// 报告面回填真名。默认关（打开前评估对真实模式命令建议质量的影响）。
		MaskOutput bool `yaml:"mask_output"`
		// IdleReap 连接闲置回收（agentkit mcp 租约面，v0.10.18 沉淀）：非零时启动
		// 后台协程，闲置超过该时长的池连接关闭（下次调用透明重建）。0=关闭（缺省，
		// 存量行为）。须显著大于 mcp.tool_timeout——在途工具调用不触碰闲置时钟。
		IdleReap Duration `yaml:"idle_reap"`

		// Dropped 启动期因环境变量展开为空被剔除的 enabled server 名单（expandMCPRefs
		// 填充；运行时诊断字段不落配置文件）——/health 据此把「工具面整体缺失」显形，
		// 而非只剩 db 检查项全绿的假象（2026-09-20 真 LLM 评测挂因）。
		Dropped []string `yaml:"-" json:"-"`
	} `yaml:"mcp"`

	// McpServer MCP Server 形态（批次九十六，G6；对标 k8sgpt serve --mcp/MaxKB 双向）：
	// 把平台能力（建会话/追问/状态/报告/记忆检索）暴露为 MCP server 供 IDE/IM/外部平台
	// 编排。**缺省硬关**（装包≠开洞同纪律）；enabled 时 token 必填（空 token 启动即失败
	// ——裸奔 MCP=任意内网进程可建会话烧 token）。env BQ_MCP_SERVER_ENABLED/TOKEN/ADDR。
	McpServer struct {
		Enabled bool   `yaml:"enabled"`
		Addr    string `yaml:"addr"`  // 缺省 127.0.0.1:8976（独立端口：Streamable HTTP，非主服务面）
		Token   string `yaml:"token"` // Bearer 凭据（常量时间比对）；空=enabled 拒启
	} `yaml:"mcp_server"`

	// Credentials 凭证平面（spec 2026-09-11-credential-plane-design §12）：目前仅主密钥来源。
	Credentials struct {
		MasterKeyEnv string `yaml:"master_key_env"` // 缺省 BQ_CREDENTIAL_KEY（internal/credentials DefaultKeyEnv）；未配置时自动生成 data/credentials.key
	} `yaml:"credentials"`

	// LLM 大模型服务：文件配置为基座，设置页保存的 DB 覆盖（settings_svc）在启动与
	// 热更新时合并于此。
	LLM LLMConfig `yaml:"llm"`

	Approval struct {
		Timeout Duration `yaml:"timeout"` // 审批超时（deny by default）；测试可配 30s
		Secret  string   `yaml:"secret"`  // 执行凭据 HMAC 密钥；cluster 必填（跨副本共享），standalone 空=启动随机
		// RequireSeparateApprover 审批人≠提审人强制分离（默认关）：开启后 approve 类决策的
		// operator 不得等于提审人（会话创建者），防止同一身份自提自批高危变更；reject 恒允许。
		// 提审人来自会话创建者（Creator 顺流 Approval.CreatedBy）；鉴权关闭期无身份不生效。
		RequireSeparateApprover bool `yaml:"require_separate_approver"`
		FastTrack               struct {
			Enabled bool     `yaml:"enabled"`  // 快速通道（WP-N2）：低风险短超时档；默认关（保持 Phase② 语义）
			Timeout Duration `yaml:"timeout"`  // 快速档超时（默认 5m）；超时仍 deny by default
			MaxRisk int      `yaml:"max_risk"` // 走快速档的最高风险等级（默认 1=仅 LOW）
		} `yaml:"fast_track"`
		// DefaultMode 会话缺省执行策略模式（请求未带 policy_mode 时；spec 2026-09-14-policy-modes-audit-gate-design）。
		DefaultMode string `yaml:"default_mode"`
		// LLMArbiter 灰区仲裁插件（可选）：例外规则 verdict=unknown 时才触发；默认关。
		LLMArbiter struct {
			Enabled bool   `yaml:"enabled"`
			Model   string `yaml:"model"` // 空=llm.model
		} `yaml:"llm_arbiter"`
		// CuratedOnly 编目强制门（批次九十四，默认关）：开启后执行类方案必须引用已装包
		// 的编目变更块（recommendation.change_ref）——自由 steps 处方被拒绝提审。
		CuratedOnly bool `yaml:"curated_only"`
	} `yaml:"approval"`

	// Patrol 巡检编排开关（A1 灰度门，spec 2026-09-14-aiops-uplift-design §1）：
	// analyzer_first=true 时裁剪域全声明检查器映射的巡检走确定性采集路径；
	// 默认关=存量全量路径（逐字节现状），开启前先确认包已带 analyzers.yaml。
	Patrol struct {
		AnalyzerFirst bool `yaml:"analyzer_first"`
	} `yaml:"patrol"`

	// VerdictJudge 结论合议层（spec 2026-09-15-verdict-judge-design）：见 VerdictJudgeConfig。
	VerdictJudge VerdictJudgeConfig `yaml:"verdict_judge"`

	// Alert 告警 webhook 接入（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）。
	Alert struct {
		// WebhookToken Bearer 鉴权令牌；空=端点整体 403（不裸奔，显式配置才启用）。
		WebhookToken string `yaml:"webhook_token"`
		// MergeWindow 风暴合并窗口：窗口内同源告警超过 MergeMax 条 → 注入最新告警会话而非新建。
		MergeWindow Duration `yaml:"merge_window"` // 缺省 5m
		MergeMax    int      `yaml:"merge_max"`    // 缺省 10
		// ChainRoutes 告警→诊断链路由规则（spec 2026-09-18-chain-v2-workflow §13.2）：
		// 有序表，首条命中生效；severity/source 空=任意档/任意源，labels 全部键值命中才算。
		// 规则指向的链不存在/停用 → 落回 severity 缺省映射，绝不吞告警。重启生效。
		ChainRoutes []AlertChainRoute `yaml:"chain_routes"`
		// CorrelateWindow 告警关联降噪窗口（批次九十一，G1b）：同拓扑键（host，回落
		// labels.cluster）窗口内首条建会话、余者挂组注入既有会话（跨指纹跨档；critical
		// 恒不关联）。0=关闭（缺省——关联语义改变会话拓扑，交由实例显式开启）。
		CorrelateWindow Duration `yaml:"correlate_window"`
		// ChangeSources 变更关联 webhook 事件源名单（批次九十一，robusta「告警关联最近
		// 变更」先例）：名单内源最近 30 分钟的 accepted 事件摘要附进告警会话输入（仅新建
		// 路径携带）。空=关闭（缺省）。
		ChangeSources []string `yaml:"change_sources"`
	} `yaml:"alert"`

	// Chain 链模板执行面（spec 2026-09-18-chain-v2-workflow §14）。
	Chain struct {
		// AllowExecute 链内 execute 节点总闸，缺省关：关闭时 execute 节点一律降级留痕
		// 不执行——平台不开闸，模板写了也不跑。开启后仍必经审批闸门/黑名单/safety 门。
		AllowExecute bool `yaml:"allow_execute"`
	} `yaml:"chain"`

	// Notify 审批 IM 推送（WP-N1）：url 空 = 不推送。channel 对应群机器人契约
	// （wecom|dingtalk|feishu|raw）；octopus 网关走 raw，模板渲染 Phase④ 接。
	Notify NotifyConfig `yaml:"notify"`

	Scheduler struct {
		MaxDepth int `yaml:"max_depth"` // 派发深度上限（对应 subagent_depth=5）
		// StepTimeout 单环节 LLM 运行上限（默认 15m；0 走默认）：ReAct 循环理论上限 =
		// MaxIterations×(LLM 超时+工具超时)，事件持续产生时恢复循环永不判死——环节级
		// 硬上限到点强制收敛为环节失败（降级占位），编排得以推进或收尾。
		StepTimeout Duration `yaml:"step_timeout"`
		// SessionTimeout 单次编排任务（HandleTask 一轮）的墙钟上限；0 = 关闭（缺省）。
		// 各层超时（intent 60s/环节 15m/工具 120s）有界但不封顶，最坏 = 环节数×15m；
		// 到点以 timed_out 终态强制收敛（FR-12 对自动化可见，deny-by-default 家族语义）。
		// 注意等待审批同样计入：生产建议 ≥ 审批 TTL（confirm 人工确认场景勿配过小值）。
		SessionTimeout Duration `yaml:"session_timeout"`
		// MaxAutoContinues 单会话自动续跑上限（P1-4 续跑预算）：排队续跑与目标续跑共用
		// 同一计数。nil=缺省 5；0=禁用自动续跑（排队输入在收尾即结算 discarded 并明示）；
		// 负数=不限（旧无界行为）。达限续跑改落 succeeded+needs_review 收敛并通知。
		MaxAutoContinues *int `yaml:"max_auto_continues"`
		// SessionTokenBudget 会话累计 token 预算（prompt+completion 汇总列；0=不限）。
		// 超限后不再自动续跑，与 MaxAutoContinues 同一 needs_review 收敛路径。
		SessionTokenBudget int64 `yaml:"session_token_budget"`
		// ContinuationWallClock 续跑墙钟模式：per_turn（缺省，每轮独立计时=旧行为）|
		// shared（首轮起算共享 deadline，自动续跑轮沿用同一锚点，超时统一 timed_out）。
		ContinuationWallClock string `yaml:"continuation_wall_clock"`
		// RetryQueuedOnFailure 失败路径排队自动重试（默认关）：编排失败且队列非空时
		// 是否自动以排队输入重开一轮（仍受 MaxAutoContinues 预算约束）。缺省关=保守
		// 取向（对齐 ZCode「中断后队列不自动续跑」），但失败收尾会明示结算排队并留痕。
		RetryQueuedOnFailure bool `yaml:"retry_queued_on_failure"`
		// CompactThresholdTokens 跨轮压缩压力阈值（批次三十六）：摘要+近轮结论估算
		// token 超过才起【历史压缩】环节折叠（0=缺省 2200；负=压缩面整体关闭，行为=现状）。
		// 估算口径为字符÷3、CJK×2（scheduler.EstimateTokens），非 provider 真值。
		CompactThresholdTokens int `yaml:"compact_threshold_tokens"`
		// FailoverSameDomain 同域改派次数全局旋钮（专家调度设计 2026-09-24 阶段一）：
		// 覆盖 agent.yaml 未显式声明的条目；nil=条目/表级/代码缺省（1）。
		FailoverSameDomain *int `yaml:"failover_same_domain"`
		// FailoverCrossDomain 瞬态错误跨域兜底全局旋钮：nil=条目/表级/代码缺省（false）。
		// 权限/审批类错误任何配置下都不跨域。
		FailoverCrossDomain *bool `yaml:"failover_cross_domain"`
		// SupervisorEnabled Supervisor-lite 总门（专家调度设计 2026-09-24 阶段二，缺省关）：
		// 仅开放型会话（目标驻留）每轮收尾由 LLM 调度员四选一（续当前/改派/升级合议/
		// 建议结束）；确定性链不受影响。决策失败 fail-open 按存量规则续跑。
		SupervisorEnabled bool `yaml:"supervisor_enabled"`
	} `yaml:"scheduler"`

	// IdentityGuard 工具身份守卫（spec 2026-09-15-tool-identity-otel-guard-design P2）：
	// use_skill 结果自证校验——「声明 A 实得 B」在执行边界即拒绝。违规分级响应：
	// name_mismatch 可自纠（fail_call：调用失败回灌，环节继续）；checksum_mismatch
	// 内容级污染不可自纠（abort_step：整环取消收敛 needs_review，默认）。
	IdentityGuard struct {
		// Enable yaml 三态（nil=缺省开，显式 false=关；GuardOn 取值）。
		Enable             *bool  `yaml:"enable"`
		OnNameMismatch     string `yaml:"on_name_mismatch"`     // fail_call（默认）| abort_step
		OnChecksumMismatch string `yaml:"on_checksum_mismatch"` // abort_step（默认）| fail_call
	} `yaml:"identity_guard"`

	// OTel OpenTelemetry 被动观测面（spec §P3）：session/step/tool_call span 经 OTLP 导出。
	// enable=false 或 endpoint 空 = 不装 SDK（零开销）；span 恒生成（noop tracer），属性词表是
	// 检测面与后端告警的契约（bq.call_id/bq.identity.verdict 等）。
	OTel OTelConfig `yaml:"otel"`

	Auth struct {
		// Enabled 鉴权总闸（指针三态；nil=缺省 true——2026-09-22 安全批起 secure by
		// default：无 auth 段的新部署强制登录。存量开发/e2e 配置须显式 enabled: false）。
		// env BQ_AUTH_ENABLED=0 可临时回到无鉴权模式。
		Enabled   *bool    `yaml:"enabled"`
		JWTSecret string   `yaml:"jwt_secret"` // HS256 签名密钥（enabled 时必填）
		TokenTTL  Duration `yaml:"token_ttl"`  // 默认 12h
		User      string   `yaml:"user"`       // mint 默认用户
		// Isolation 会话数据隔离开关（spec 2026-09-21-identity-isolation-accesslog）：
		// true（缺省）=会话按归属隔离（匿名按 client_id、登录按用户名、admin 全见、分享豁免）；
		// false=维持旧「全员全见」行为（e2e 主实例/不想隔离的存量部署兜底）。
		Isolation *bool `yaml:"isolation"`
		// AdminUser/AdminPassword admin 播种（首次启动用户表为空时建号；env 可覆盖）。
		// 双空缺省 admin/admin——登录响应带 default_password 标记引导改密。
		AdminUser     string `yaml:"admin_user"`
		AdminPassword string `yaml:"admin_password"`
		// Oidc OIDC 登录（批次九十二，G2a；authorization code + PKCE + RS256 JWKS 验签）。
		// 三要素（issuer/client_id/client_secret）任一空=整体关闭（零行为：端点 404、
		// 登录页无 SSO 入口，现网形态不变）。账号解析三级：sub 绑定 → 同名 auto_link →
		// 建号（role=user、无口令）。
		Oidc struct {
			Issuer        string   `yaml:"issuer"`          // 发现文档 <issuer>/.well-known/openid-configuration
			ClientID      string   `yaml:"client_id"`
			ClientSecret  string   `yaml:"client_secret"` // 机密客户端（token 端点 POST 凭据）
			Scopes        []string `yaml:"scopes"`        // 缺省 openid profile email
			UsernameClaim string   `yaml:"username_claim"` // 账号映射 claim（缺省 preferred_username，回落 email→sub）
			AutoLink      *bool    `yaml:"auto_link"`      // 同名本地账号自动绑定（缺省 true；false=冲突即拒）
			ConsoleRedirect string `yaml:"console_redirect"` // 回调落回前端地址（缺省 /console/）
		} `yaml:"oidc"`
		// AnonQuota 匿名提问限额（控 token 消耗；指针三态：nil=缺省，显式 0=该层关闭）：
		// DailyQuestions 按 client_id 每天提问数（缺省 5），IPDaily 按 IP 每天提问数
		//（缺省 30，防清身份重置薅羊毛）。
		AnonQuota struct {
			DailyQuestions *int `yaml:"daily_questions"`
			IPDaily        *int `yaml:"ip_daily"`
		} `yaml:"anon_quota"`
		// UserQuota 登录用户每日提问限额（nil/0=不限，缺省不限——邀请码已是闸门）。
		UserQuota struct {
			Daily *int `yaml:"daily"`
		} `yaml:"user_quota"`
		// UserTokenBudget 登录用户每日 token 预算（批次八十七；0=缺省不限）：按 creator
		// 当日 bq_session 用量汇总判定，超限 429——问答数之外的第二个成本杠杆。
		UserTokenBudget int `yaml:"user_token_budget"`
		// RegIPDaily 注册端点按 IP 每日尝试上限（缺省 5；显式 0=不限，防脚本批量注册）。
		RegIPDaily *int `yaml:"reg_ip_daily"`
		// AnonForceFast 匿名会话强制快档（缺省开；显式 false=关——e2e 主实例关，
		// reasoning/运行窗口类断言依赖深档节奏）。
		AnonForceFast *bool `yaml:"anon_force_fast"`
	} `yaml:"auth"`

	// AccessLog HTTP 访问行为日志面（spec §3/§6）：中间件落库 + admin 查询 + 保留期清扫。
	AccessLog struct {
		Enable        *bool `yaml:"enable"`         // 三态，nil=缺省开
		RetentionDays int   `yaml:"retention_days"` // 默认 30
	} `yaml:"access_log"`

	// Security 边界安全面（2026-09-22 安全批）：当前只承载 XFF 可信代理声明。
	Security struct {
		// TrustedProxies 可信反代地址（CIDR 或单 IP）。仅当 TCP 对端落在清单内时才
		// 采信 X-Forwarded-For（取最右一跳为真实客户端）；缺省空=一律不信任 XFF——
		// 直连场景伪造 XFF 可重置匿名 IP 配额。反代部署（如 openresty 前置）须把
		// 反代出口地址列入（并确保反代设置 X-Forwarded-For）。
		TrustedProxies []string `yaml:"trusted_proxies"`
	} `yaml:"security"`
}

// AuthEnabled 鉴权总闸（nil=缺省开，secure by default）。
func (c *Config) AuthEnabled() bool { return c.Auth.Enabled == nil || *c.Auth.Enabled }

// TrustedProxyNets 可信反代网段（解析失败的项跳过——配置错误不拦启动，只降级为不信任）。
func (c *Config) TrustedProxyNets() []*net.IPNet {
	var out []*net.IPNet
	for _, s := range c.Security.TrustedProxies {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			s += "/32"
		}
		if _, ipnet, err := net.ParseCIDR(s); err == nil {
			out = append(out, ipnet)
		}
	}
	return out
}

// IsolationEnabled 会话隔离开关（nil=缺省开）。
func (c *Config) IsolationEnabled() bool { return c.Auth.Isolation == nil || *c.Auth.Isolation }

// AccessLogOn 行为日志开关（nil=缺省开）。
func (c *Config) AccessLogOn() bool { return c.AccessLog.Enable == nil || *c.AccessLog.Enable }

// AnonDailyQuota 匿名单身份每日提问限额（nil=5）。
func (c *Config) AnonDailyQuota() int {
	if c.Auth.AnonQuota.DailyQuestions == nil {
		return 5
	}
	return *c.Auth.AnonQuota.DailyQuestions
}

// AnonIPQuota 匿名按 IP 每日提问限额（nil=30）。
func (c *Config) AnonIPQuota() int {
	if c.Auth.AnonQuota.IPDaily == nil {
		return 30
	}
	return *c.Auth.AnonQuota.IPDaily
}

// UserDailyQuota 登录用户每日提问限额（nil=0 不限）。
func (c *Config) UserDailyQuota() int {
	if c.Auth.UserQuota.Daily == nil {
		return 0
	}
	return *c.Auth.UserQuota.Daily
}

// AnonForceFastOn 匿名强制快档开关（nil=缺省开）。
func (c *Config) AnonForceFastOn() bool {
	return c.Auth.AnonForceFast == nil || *c.Auth.AnonForceFast
}

// RegIPDailyQuota 注册端点按 IP 每日尝试上限（nil=5）。
func (c *Config) RegIPDailyQuota() int {
	if c.Auth.RegIPDaily == nil {
		return 5
	}
	return *c.Auth.RegIPDaily
}

// NotifyConfig IM webhook 推送配置（WP-N1；身份守卫告警与审批通知共用）。
type NotifyConfig struct {
	URL     string `yaml:"url"`
	Channel string `yaml:"channel"`
	BaseURL string `yaml:"base_url"` // 控制台外网前缀，决策回链（<base_url>/console#approval=<id>）
	// SessionReports 手工会话终态报告卡推送（闭环第一公里：告警/报障进来 → 诊断 →
	// 结论回推 IM）。三态 nil=缺省开；仅 URL 非空时实际发送。自动化会话仍走
	// AutomationOutcome（成功静默）不重复推；用户主动取消的会话不推（自己取消的自己知道）。
	SessionReports *bool `yaml:"session_reports"`
}

// SessionReportsOn 手工会话终态推送开关（nil=缺省开）。
func (n NotifyConfig) SessionReportsOn() bool { return n.SessionReports == nil || *n.SessionReports }

// OTelConfig OpenTelemetry 被动观测面（spec 2026-09-15-tool-identity-otel-guard-design P3）。
type OTelConfig struct {
	Enable      bool    `yaml:"enable"`       // 默认关（无 collector 部署不空转）
	Endpoint    string  `yaml:"endpoint"`     // OTLP gRPC，如 collector:4317
	SampleRatio float64 `yaml:"sample_ratio"` // 默认 1.0
	// Insecure 指针三态：nil=缺省明文（内网 collector）；显式 false=collector 走 TLS。
	// 曾是 bool 且 applyDefaults 无条件强写 true——用户配 insecure: false 被静默改回明文。
	Insecure *bool `yaml:"insecure"`
}

// OTelInsecureOn 明文导出开关（nil=true）。
func (o OTelConfig) OTelInsecureOn() bool { return o.Insecure == nil || *o.Insecure }

// VerdictJudgeConfig 结论合议层配置（spec 2026-09-15-verdict-judge-design）：多专家结论由
// 合议 Agent 逐份裁决 + 校准置信度 + 综合总结。flows 键 ∈
// fault_chain|pack_chain|patrol|healthcheck；nil=缺省全开，显式空数组=全关；
// max_artifacts 单次合议最大裁决工件数（0=缺省 8，防超长上下文）。
// Enabled 指针承载 yaml 三态：nil=未配置（缺省开），显式 false=关——applyDefaults 不强写。
type VerdictJudgeConfig struct {
	Enabled      *bool    `yaml:"enabled"`
	Flows        []string `yaml:"flows"`         // nil=缺省全开；显式 []=全关
	MaxArtifacts int      `yaml:"max_artifacts"` // 0=缺省 8
}

// JudgeOn 合议层总开关（nil=缺省开；yaml 显式 false 才关——applyDefaults 不再强写）。
func (v VerdictJudgeConfig) JudgeOn() bool { return v.Enabled == nil || *v.Enabled }

// AlertChainRoute 告警→诊断链路由规则（spec 2026-09-18-chain-v2-workflow §13.2）：
// severity/source 空=任意档/任意源；labels 全部键值命中才算命中；首条命中的规则生效。
type AlertChainRoute struct {
	Severity string            `yaml:"severity"`
	Source   string            `yaml:"source"`
	Labels   map[string]string `yaml:"labels"`
	Chain    string            `yaml:"chain"` // 诊断链 slug（不存在/停用 → 落回 severity 缺省映射）
}

// GuardOn 身份守卫开关（nil=缺省开；yaml 显式 false 才关——applyDefaults 不强写）。
func (c Config) GuardOn() bool { return c.IdentityGuard.Enable == nil || *c.IdentityGuard.Enable }

// IMChannel 入站通道配置（conf im.channels[]）——批次九十三起降级为**一次性幂等
// seed 源**：首启把通道落库（bq_im_channel，source=conf），此后以控制台 IM 页为单
// 源，conf 后续修改不再生效。凭证 env 引用（app_id_env/app_secret_env）在 seed 时
// 就地展开并密封进凭证平面（conf-<slug> 实例）；env 展不开则落库 disabled 待补。
// kind=lark 才入库；loopback 维持本配置直装配（调试件不入库）。Expert 钉住专家
// （空=自动路由）。
type IMChannel struct {
	ID           string `yaml:"id"`
	Kind         string `yaml:"kind"`
	Enabled      bool   `yaml:"enabled"`
	AppIDEnv     string `yaml:"app_id_env"`
	AppSecretEnv string `yaml:"app_secret_env"`
	Expert       string `yaml:"expert"`
	Entry        string `yaml:"entry"` // 缺省 incident
	Host         string `yaml:"host"`  // 缺省 localhost
	// GroupRouting 群聊路由二态（批次八十五）：shared（缺省）=群一个会话；
	// member=按成员各一会话（绑定键追加 sender）。仅影响 group 消息。
	GroupRouting string `yaml:"group_routing"`
}

// MCPServer 对应 agentkit mcp.ServerConfig 的装配输入。
type MCPServer struct {
	Enabled *bool    `yaml:"enabled"` // 缺省 true；本机未部署该 server 时置 false
	Command []string `yaml:"command"`
	CWD     string   `yaml:"cwd"`
	Env     []string `yaml:"env"`     // 纯名=透传进程 env，KEY=VALUE=字面注入
	Timeout Duration `yaml:"timeout"` // 建连 + Initialize 超时（调用超时统一走 mcp.tool_timeout）
	// Concurrency url 模式并发档覆盖（批次五十六）：default/空=跟 mcp.concurrency；
	// serial=整 server 互斥；annotations=注解驱动读读并行；concurrent=全并发
	// （自担风险，仅给自研已知并发安全的 server）。
	Concurrency string `yaml:"concurrency"`
	// OutputBudget per-server 输出预算覆盖（批次五十六 B 结果预算分级）：
	// 0=跟 mcp.output_budget_bytes 全局；负=该 server 关闭预算（自研已知小输出）。
	OutputBudget int `yaml:"output_budget_bytes"`
	// Auth OAuth2 授权配置（批次五十六 C，仅 url 模式生效；nil=不启用）。
	// 授权码+PKCE，浏览器环节由控制台承担（回调=平台固定端点）；client_secret
	// 支持 $ENV 引用（启动展开，空展开=拒载——密钥不落配置文件纪律）。
	Auth *MCPAuth `yaml:"auth"`
	// Credentials 凭证引用（凭证平面）：条目 "type:*"（该类型全部 enabled 实例）或 "type:name"；
	// 缺省=不注入任何凭证（安全默认）。boot 时由 Stager 物化（spec §7）。
	Credentials []string `yaml:"credentials"`
	// URL HTTP（streamable）传输端点；与 command 二选一，都配/都空启动即败。
	URL string `yaml:"url"`
	// Headers HTTP 请求头（如 Authorization: Bearer ...），仅 url 模式生效；
	// 值支持 $VAR / ${VAR} 环境变量展开（空展开=丢弃该头并告警，头值不落日志）。
	Headers map[string]string `yaml:"headers"`
	// Selfcheck 是否参与 /health 的 mcp-tools 自检（selfcheck_health 逐 server 跑
	// `<binary> selfcheck <server>`）。nil=缺省参与；第三方 MCP 二进制（如 k8sgpt
	// serve --mcp）没有该子命令——置 false 跳过，可用性降级为 tools/list 懒探测。
	Selfcheck *bool `yaml:"selfcheck"`
	// FromPack 声明来源包（批次五十三：包携带 MCP 定义经 EffectiveMCPServers 注入；
	// 运行时诊断字段不落配置文件）。空=conf 原生条目。禁用日志对包条目静默——
	// 装包未激活是常态而非告警。
	FromPack string `yaml:"-" json:"-"`
}

// DoSelfcheck 缺省参与自检（三态 nil=是）。
func (m MCPServer) DoSelfcheck() bool { return m.Selfcheck == nil || *m.Selfcheck }

// IsEnabled 缺省启用。
func (m MCPServer) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

// mcpServerKeys MCPServer 合法配置键白名单（FromPack 是运行时诊断字段不落配置，不入列）。
var mcpServerKeys = map[string]struct{}{
	"enabled": {}, "command": {}, "cwd": {}, "env": {}, "timeout": {},
	"concurrency": {}, "output_budget_bytes": {}, "auth": {}, "credentials": {},
	"url": {}, "headers": {}, "selfcheck": {},
}

// MCPAuth OAuth2 授权配置（批次五十六 C；仅 url 模式）。
type MCPAuth struct {
	Type         string   `yaml:"type"`          // 恒 "oauth2"（其他值拒载——授权码+PKCE 单形态）
	ClientID     string   `yaml:"client_id"`     // 空=依赖 IdP DCR（动态注册）
	ClientSecret string   `yaml:"client_secret"` // 支持 $ENV 引用；DCR+公开客户端可空
	Scopes       []string `yaml:"scopes"`
	MetadataURL  string   `yaml:"metadata_url"` // 空=从 base URL .well-known 发现
}

// mcpAuthKeys MCPAuth 合法键白名单。
var mcpAuthKeys = map[string]struct{}{
	"type": {}, "client_id": {}, "client_secret": {}, "scopes": {}, "metadata_url": {},
}

// UnmarshalYAML 严格校验（与 MCPServer 同纪律）。
func (a *MCPAuth) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			key := value.Content[i].Value
			if _, ok := mcpAuthKeys[key]; !ok {
				return fmt.Errorf("mcp.servers.auth: 未知配置键 %q（合法键: type/client_id/client_secret/scopes/metadata_url）", key)
			}
		}
	}
	type plain MCPAuth
	if err := value.Decode((*plain)(a)); err != nil {
		return err
	}
	if a.Type != "oauth2" {
		return fmt.Errorf("mcp.servers.auth: type 仅支持 oauth2（授权码+PKCE），得 %q", a.Type)
	}
	return nil
}

// UnmarshalYAML 严格校验（批次五十六，对标 ZCode 严格 schema 未知键拒载）：拼错的
// 键静默忽略会以「看似生效实则缺省」的形态潜伏（如 concurrency 拼错永远串行），
// 未知键启动即拒。并发档非法值同处拒载。
func (m *MCPServer) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(value.Content); i += 2 {
			key := value.Content[i].Value
			if _, ok := mcpServerKeys[key]; !ok {
				return fmt.Errorf("mcp.servers: 未知配置键 %q（合法键: enabled/command/cwd/env/timeout/concurrency/output_budget_bytes/credentials/url/headers/selfcheck）", key)
			}
		}
	}
	type plain MCPServer
	if err := value.Decode((*plain)(m)); err != nil {
		return err
	}
	switch m.Concurrency {
	case "", "default", "serial", "annotations", "concurrent":
	default:
		return fmt.Errorf("mcp.servers: 非法 concurrency %q（合法值: default/serial/annotations/concurrent）", m.Concurrency)
	}
	return nil
}

// EffectiveMCPConcurrency 解析 url server 生效并发档：per-server 覆盖全局，
// 缺省 serial（批次五十三语义——k8sgpt 类上游并发缺陷保守档）。
func EffectiveMCPConcurrency(servers map[string]MCPServer, global, server string) string {
	if s, ok := servers[server]; ok && s.Concurrency != "" && s.Concurrency != "default" {
		return s.Concurrency
	}
	if global == "" {
		return "serial"
	}
	return global
}

// Load 解析 -env（flag）并加载配置。
func Load() (*Config, error) {
	env := flag.String("env", "local", "运行环境：读取 etc/config-<env>.yaml")
	flag.Parse()
	return LoadFrom(*env)
}

// LoadFrom 按环境名加载 etc/config-<env>.yaml。
func LoadFrom(env string) (*Config, error) {
	path := fmt.Sprintf("etc/config-%s.yaml", env)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %s 失败: %w", path, err)
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s 失败: %w", path, err)
	}
	applyEnvOverrides(cfg)
	expandMCPRefs(cfg)
	applyDefaults(cfg)
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// expandMCPRefs MCP 装配引用展开（config 可移植化）：mcp.servers 的 command argv 与
// env 的 VALUE 支持 $VAR / ${VAR} 环境引用——机器特定路径（如工具面二进制位置）不再
// 入库，BQ_TOOLS_BIN 一处声明、etc 里只写引用。展开发生在 env 覆盖之后（BQ_* 注入
// 先落地再解析引用）；仅处理 enabled 的 server（站点可选集成的 disabled 项保留原样，
// 不产生未设变量的告警噪音）。展开为空且原值含 "$" 的 argv 元素 → 该 server 整体
// 剔除并告警（不阻断启动：本机未装工具面时演示仍可起，缺失在 /health 与首次诊断显形）；
// env 条目展开为空 → 剔除该条目（子进程用自身缺省）。纯名 env 条目（白名单透传）不展开。
func expandMCPRefs(c *Config) {
	var dropped []string
	for name, sc := range c.MCP.Servers {
		if !sc.IsEnabled() {
			continue
		}
		changed := false
		if len(sc.Command) > 0 {
			cmd := make([]string, 0, len(sc.Command))
			drop := false
			for _, a := range sc.Command {
				ex := os.ExpandEnv(a)
				if ex == "" && strings.Contains(a, "$") {
					log.Printf("[WARN] MCP server %s: command %q 环境变量展开为空（env 未设置？），该 server 已剔除", name, a)
					dropped = append(dropped, name)
					drop = true
					break
				}
				cmd = append(cmd, ex)
			}
			if drop {
				delete(c.MCP.Servers, name)
				continue
			}
			sc.Command = cmd
			changed = true
		}
		if len(sc.Env) > 0 {
			env := make([]string, 0, len(sc.Env))
			for _, e := range sc.Env {
				k, v, hasEq := strings.Cut(e, "=")
				if !hasEq {
					env = append(env, e)
					continue
				}
				ex := os.ExpandEnv(v)
				if ex == "" && strings.Contains(v, "$") {
					log.Printf("[WARN] MCP server %s: env %s 展开为空，条目剔除", name, k)
					continue
				}
				env = append(env, k+"="+ex)
			}
			sc.Env = env
			changed = true
		}
		if changed {
			c.MCP.Servers[name] = sc
		}
	}
	if len(dropped) > 0 {
		c.MCP.Dropped = dropped
		log.Printf("[ERROR] MCP 工具面装配不完整：%d 个 enabled server 因环境变量展开为空被剔除（%s）——专家将无采集工具可用，诊断报告会显性标注缺失。修复：export BQ_TOOLS_BIN=<bianque-tools 可执行文件>（或对应 server 的引用变量）后重启",
			len(dropped), strings.Join(dropped, "、"))
	}
}

// applyEnvOverrides 敏感项环境变量覆盖（优先级高于 yaml）：etc/*.yaml 里的密钥值只作为
// 本机联调缺省，生产一律经环境注入，避免真实密钥跟着配置文件入库。
//   - BQ_APPROVAL_SECRET → approval.secret（审批 HMAC 跨副本密钥）
//   - BQ_PG_DSN          → storage.postgres.dsn（PG 连接串，含口令）
//   - BQ_JWT_SECRET      → auth.jwt_secret
//   - BQ_NATS_URL        → nats.url
//   - BQ_SERVER_PORT     → server.port（e2e/并行实例避开端口冲突）
//   - BQ_SQLITE_PATH     → storage.sqlite.path（e2e 与本机实例数据目录隔离——此前共用 data/
//     致两个 e2e 或 e2e×用户实例互踩：脚本 pkill/清库会波及对方）
//   - BQ_EXPERTS_DIR     → experts.dir（e2e 全沙盘化：文件级夹具改动不落用户 experts/，
//     与 BQ_SQLITE_PATH 同族的隔离件——K2 检索污染/P10 直改文件互踩的根因）
//   - BQ_KNOWLEDGE_DIR   → knowledge.dir（同上：e2e 归档不进用户知识库，用户库存量
//     也不把 e2e 探针文档挤出命中）
func applyEnvOverrides(c *Config) {
	if v := os.Getenv("BQ_APPROVAL_SECRET"); v != "" {
		c.Approval.Secret = v
	}
	if v := os.Getenv("BQ_IM_ENABLED"); v != "" {
		c.IM.Enabled = v != "0" && !strings.EqualFold(v, "false")
	}
	if v := os.Getenv("BQ_IM_LOOPBACK"); v != "" {
		c.IM.Loopback = v != "0" && !strings.EqualFold(v, "false")
	}
	if v := os.Getenv("BQ_IM_LOOPBACK_MEMBER"); v != "" {
		c.IM.LoopbackMember = v != "0" && !strings.EqualFold(v, "false")
		if c.IM.LoopbackMember {
			c.IM.Loopback = true // member 回环的注入 API 依赖基础回环面，隐式同开
		}
	}
	if v := os.Getenv("BQ_PG_DSN"); v != "" {
		c.Storage.Postgres.DSN = v
	}
	if v := os.Getenv("BQ_JWT_SECRET"); v != "" {
		c.Auth.JWTSecret = v
	}
	if v := os.Getenv("BQ_AUTH_ENABLED"); v != "" {
		on := v != "0" && !strings.EqualFold(v, "false")
		c.Auth.Enabled = &on
	}
	if v := os.Getenv("BQ_ADMIN_USER"); v != "" {
		c.Auth.AdminUser = v
	}
	if v := os.Getenv("BQ_ADMIN_PASSWORD"); v != "" {
		c.Auth.AdminPassword = v
	}
	if v := os.Getenv("BQ_ANON_FAST"); v != "" {
		on := v != "0" && !strings.EqualFold(v, "false")
		c.Auth.AnonForceFast = &on
	}
	if v := os.Getenv("BQ_AUTH_ISOLATION"); v != "" {
		on := v != "0" && !strings.EqualFold(v, "false")
		c.Auth.Isolation = &on
	}
	if v := os.Getenv("BQ_ANON_QUOTA"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			c.Auth.AnonQuota.DailyQuestions = &n
		}
	}
	if v := os.Getenv("BQ_ANON_IP_QUOTA"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			c.Auth.AnonQuota.IPDaily = &n
		}
	}
	if v := os.Getenv("BQ_NATS_URL"); v != "" {
		c.NATS.URL = v
	}
	if v := os.Getenv("BQ_SERVER_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 {
			c.Server.Port = p
		}
	}
	if v := os.Getenv("BQ_SQLITE_PATH"); v != "" {
		c.Storage.SQLite.Path = v
	}
	if v := os.Getenv("BQ_EXPERTS_DIR"); v != "" {
		c.Experts.Dir = v
	}
	if v := os.Getenv("BQ_KNOWLEDGE_DIR"); v != "" {
		c.Knowledge.Dir = v
	}
	if v := os.Getenv("BQ_RAG_BACKEND"); v != "" {
		c.RAG.Backend = v // e2e 沙盘强制 local：不把测试文档灌进共享 Milvus 集合
	}
	if v := os.Getenv("BQ_CHAIN_ALLOW_EXECUTE"); v == "1" || strings.EqualFold(v, "true") {
		c.Chain.AllowExecute = true // 链内 execute 节点总闸（缺省关；e2e 正路径用）
	}
	if v := os.Getenv("BQ_ALERT_CORRELATE_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			c.Alert.CorrelateWindow = Duration(d) // 关联降噪窗口（批次九十一；e2e A87 沙盘用）
		}
	}
	if v := os.Getenv("BQ_ALERT_CHANGE_SOURCES"); v != "" {
		c.Alert.ChangeSources = strings.Split(v, ",") // 变更关联事件源名单（逗号分隔）
	}
	// OIDC 三要素 env 覆盖（批次九十二；e2e 沙盘 + secret 不落 yaml 的卫生路径）。
	if v := os.Getenv("BQ_AUTH_OIDC_ISSUER"); v != "" {
		c.Auth.Oidc.Issuer = v
	}
	if v := os.Getenv("BQ_AUTH_OIDC_CLIENT_ID"); v != "" {
		c.Auth.Oidc.ClientID = v
	}
	if v := os.Getenv("BQ_AUTH_OIDC_CLIENT_SECRET"); v != "" {
		c.Auth.Oidc.ClientSecret = v
	}
	// MCP Server 形态（批次九十六）：缺省硬关的显式开启面。
	if os.Getenv("BQ_MCP_SERVER_ENABLED") == "1" || strings.EqualFold(os.Getenv("BQ_MCP_SERVER_ENABLED"), "true") {
		c.McpServer.Enabled = true
	}
	if v := os.Getenv("BQ_MCP_SERVER_TOKEN"); v != "" {
		c.McpServer.Token = v
	}
	if v := os.Getenv("BQ_MCP_SERVER_ADDR"); v != "" {
		c.McpServer.Addr = v
	}
}

func applyDefaults(c *Config) {
	if c.Mode == "" {
		c.Mode = "standalone"
	}
	if c.Server.Host == "" {
		c.Server.Host = "0.0.0.0"
	}
	if c.Server.Port == 0 {
		c.Server.Port = 8900
	}
	if c.Storage.Mode == "" {
		c.Storage.Mode = "sqlite"
	}
	if c.Storage.SQLite.Path == "" {
		c.Storage.SQLite.Path = "data/bianque.db"
	}
	if c.Experts.Dir == "" {
		c.Experts.Dir = "./experts"
	}
	if c.Credentials.MasterKeyEnv == "" {
		c.Credentials.MasterKeyEnv = "BQ_CREDENTIAL_KEY" // 与 internal/credentials.DefaultKeyEnv 一致（conf 不反向 import 保持轻依赖）
	}
	if c.LLM.APIKeyEnv == "" {
		c.LLM.APIKeyEnv = "BAILIAN_API_KEY"
	}
	if c.Approval.Timeout == 0 {
		c.Approval.Timeout = Duration(30 * time.Minute)
	}
	if c.Approval.FastTrack.Timeout == 0 {
		c.Approval.FastTrack.Timeout = Duration(5 * time.Minute)
	}
	if c.Approval.FastTrack.MaxRisk == 0 {
		c.Approval.FastTrack.MaxRisk = 1
	}
	if c.Approval.DefaultMode == "" {
		c.Approval.DefaultMode = "confirm"
	}
	if c.AccessLog.RetentionDays == 0 {
		c.AccessLog.RetentionDays = 30
	}
	if c.MCP.OutputBudget == 0 {
		c.MCP.OutputBudget = 64 * 1024
	}
	if c.MCP.SpillDir == "" {
		c.MCP.SpillDir = "data/spills"
	}
	if c.Alert.MergeWindow == 0 {
		c.Alert.MergeWindow = Duration(5 * time.Minute)
	}
	if c.Alert.MergeMax == 0 {
		c.Alert.MergeMax = 10
	}
	if c.Notify.Channel == "" {
		c.Notify.Channel = "wecom"
	}
	if c.Scheduler.MaxDepth == 0 {
		c.Scheduler.MaxDepth = 5
	}
	if c.Scheduler.MaxAutoContinues == nil {
		five := 5
		c.Scheduler.MaxAutoContinues = &five
	}
	if c.Scheduler.ContinuationWallClock == "" {
		c.Scheduler.ContinuationWallClock = "per_turn"
	}
	if c.Scheduler.StepTimeout == 0 {
		c.Scheduler.StepTimeout = Duration(15 * time.Minute)
	}
	if c.LLM.Breaker.Trip == 0 {
		c.LLM.Breaker.Trip = 3
	}
	if c.LLM.Breaker.Cooldown == 0 {
		c.LLM.Breaker.Cooldown = Duration(2 * time.Minute)
	}
	if c.Knowledge.Dir == "" {
		c.Knowledge.Dir = "knowledge"
	}
	if c.WebSearch.TopK == 0 {
		c.WebSearch.TopK = 5
	}
	if c.WebSearch.Timeout == 0 {
		c.WebSearch.Timeout = Duration(10 * time.Second)
	}
	if c.Auth.TokenTTL == 0 {
		c.Auth.TokenTTL = Duration(12 * time.Hour)
	}
	if c.Auth.User == "" {
		c.Auth.User = "operator"
	}
	if c.Knowledge.Flywheel == nil {
		t := true
		c.Knowledge.Flywheel = &t
	}
	// 附件面缺省（批次八十三）：总闸缺省开（指针三态同 Flywheel——nil=开，显式 false 保持关）。
	if c.Attachments.Enabled == nil {
		t := true
		c.Attachments.Enabled = &t
	}
	if c.Attachments.MaxFileMB == 0 {
		c.Attachments.MaxFileMB = 10
	}
	if c.Attachments.MaxFilesPerMessage == 0 {
		c.Attachments.MaxFilesPerMessage = 5
	}
	if c.Attachments.InjectMaxKB == 0 {
		c.Attachments.InjectMaxKB = 48
	}
	if c.Attachments.Dir == "" {
		c.Attachments.Dir = "data/attachments"
	}
	if c.Attachments.UnboundRetentionHours == 0 {
		c.Attachments.UnboundRetentionHours = 24
	}
	// 合议层缺省：四链全量（spec 2026-09-15-verdict-judge-design 拍板记录）。
	// Enabled 为指针三态：nil=缺省开（JudgeOn 兜底），yaml 显式 false 保持关闭——
	// 此处不强写，避免覆盖用户显式关闭（e2e A61 回归）。
	// flows 显式空数组=全关（nil 与 [] 的区分靠 yaml 反序列化天然成立）。
	if c.VerdictJudge.Flows == nil {
		c.VerdictJudge.Flows = []string{"fault_chain", "pack_chain", "patrol", "healthcheck"}
	}
	if c.VerdictJudge.MaxArtifacts == 0 {
		c.VerdictJudge.MaxArtifacts = 8
	}
	// 身份守卫缺省（spec 2026-09-15-tool-identity-otel-guard-design 拍板）：
	// 守卫缺省开（Enable 三态，applyDefaults 不强写）；name 错配可自纠→fail_call，
	// checksum 错配内容已污染→abort_step。违规动作词表校验在消费侧（scheduler/runner）。
	if c.IdentityGuard.OnNameMismatch == "" {
		c.IdentityGuard.OnNameMismatch = "fail_call"
	}
	if c.IdentityGuard.OnChecksumMismatch == "" {
		c.IdentityGuard.OnChecksumMismatch = "abort_step"
	}
	if c.OTel.SampleRatio == 0 {
		c.OTel.SampleRatio = 1.0
	}
	// OTel.Insecure 指针三态：nil 视为 true（内网明文缺省），显式 false 不再被强写回
	//（此前无条件 c.OTel.Insecure = true，yaml 的 insecure 字段是死的）。
}

func (c *Config) validate() error {
	switch c.Mode {
	case "standalone", "cluster":
	default:
		return fmt.Errorf("mode 非法: %q（standalone|cluster）", c.Mode)
	}
	// 强制鉴权下的密钥要求：cluster 副本必须共享同一 jwt_secret（重启/漂移会话态
	// 一致性），缺了拒绝启动；standalone 缺密钥时 run.go 自动生成进程内随机密钥
	//（不可伪造方向，代价仅重启后登录态失效），不拦启动。
	if c.AuthEnabled() && c.Auth.JWTSecret == "" && c.Mode == "cluster" {
		return fmt.Errorf("cluster 模式下 auth.enabled=true 需要 auth.jwt_secret（全副本共享）")
	}
	switch c.Approval.DefaultMode {
	case "", "confirm", "auto", "plan", "full": // 空=confirm 缺省（applyDefaults 会补齐；手工构造配置直调 validate 也合法）
	default:
		return fmt.Errorf("approval.default_mode 非法: %q（confirm|auto|plan|full）", c.Approval.DefaultMode)
	}
	if c.Mode == "cluster" {
		if c.Storage.Mode != "postgres" {
			return fmt.Errorf("cluster 模式要求 storage.mode=postgres")
		}
		if c.Redis.Addr == "" {
			return fmt.Errorf("cluster 模式要求 redis.addr（timertask/distlock）")
		}
		if c.Approval.Secret == "" {
			return fmt.Errorf("cluster 模式要求 approval.secret（HMAC 跨副本共享）")
		}
		// 凭证主密钥必须显式注入且全副本一致：cluster 下 bq_credential 全副本共享，
		// 而主密钥缺省从（PG 模式不使用的）sqlite 路径目录派生为各主机本地文件——
		// 各副本首启各自生成随机钥匙，A 录入的凭证在 B 全部「解密失败」被 staging
		// 跳过。与其静默分叉，不如拒绝启动（各副本注入同一主密钥后即成立）。
		keyEnv := c.Credentials.MasterKeyEnv
		if keyEnv == "" {
			keyEnv = "BQ_CREDENTIAL_KEY" // 与 normalize 缺省一致（validate 可能见于未 normalize 的手工构造配置）
		}
		if os.Getenv(keyEnv) == "" {
			return fmt.Errorf("cluster 模式要求显式注入 %s（凭证主密钥，全副本必须一致）", keyEnv)
		}
	}
	switch c.Storage.Mode {
	case "sqlite":
	case "postgres":
		if c.Storage.Postgres.DSN == "" {
			return fmt.Errorf("storage.mode=postgres 需要 storage.postgres.dsn")
		}
	default:
		return fmt.Errorf("storage.mode 非法: %q（sqlite|postgres）", c.Storage.Mode)
	}
	return nil
}

// IsFlywheel 知识飞轮缺省启用（config Knowledge.Flywheel 未显式 false 时）。
func (c *Config) IsFlywheel() bool { return c.Knowledge.Flywheel == nil || *c.Knowledge.Flywheel }

// AttachmentsOn 附件面总闸（批次八十三；nil=缺省开）。
func (c *Config) AttachmentsOn() bool { return c.Attachments.Enabled == nil || *c.Attachments.Enabled }
