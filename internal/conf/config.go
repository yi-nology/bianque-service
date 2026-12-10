// Package conf 提供 bianque 配置加载：-env 选择 etc/config-<env>.yaml。
package conf

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/registry/nacos"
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
		return ekiterrors.Wrapf(err, "非法时长 %q", s)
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
	// RPMLimit 单模型每分钟调用配额（批739c：43 实弹 sess-1201-jsqt7xau——dispatch_explore
	// 3 路并发+主环+spawn 专家打爆网关 per-model RPM，attempt_retried×23/49 调用 12 分钟）。
	// 按模型名令牌桶（rps=rpm/60，burst 缺省=整分钟配额容单分钟突刺），Wait 排队节奏化，
	// 与在飞闸正交（等待不计在飞额度）。0=不限（缺省，行为不变）。
	RPMLimit int `yaml:"rpm_limit"`
	// RPMBurst 令牌桶突发容量（可选；缺省=rpm 本身）。
	RPMBurst int `yaml:"rpm_burst"`
	// AuxHourlyCalls 蒸馏族辅助 LLM 调用每小时上限（批次二百八十三，octop-harness
	// 1.0.2 反面教训——推理档模型跑蒸馏辅助调用成本失控被迫紧急封顶）。按模型链
	// slug 独立滑窗，覆盖 platform/memory-distill、platform/memory-page、
	// platform/runbook-distill 三个辅助档案；打满即跳过本轮（fail-soft，蒸馏族
	// 本就 best-effort）。三态指针：nil=缺省 60；显式 0=不限（关闭时启动 WARN
	// 显性化）；>0 自定义。env BQ_LLM_AUX_HOURLY_CALLS。
	AuxHourlyCalls *int `yaml:"aux_hourly_calls"`
	// ThinkingExtraBody / FastExtraBody per-request 请求体扩展（批次二百五十八，经
	// agentkit v0.14.5 agentrun.ModelOptions→eino WithExtraFields 透传）：会话思考档
	// on/off 各自下发给供应商的 provider-specific 字段（如 DeepSeek 的
	// {"thinking":{"type":"enabled"}}、GLM 的 {"thinking":{"type":"enable"}}、部分端点
	// 的 {"enable_thinking":true}/{"reasoning_effort":"high"}）。map[string]any 原样
	// 并入 OpenAI 兼容请求体顶层。缺省空=零注入——思考档维持既有「换模型链」实现
	// （deep/fast 角色档切换），本字段是给「支持 thinking 参数直传而非仅换链」的端点
	// 的可选升级，二者可并用。auto 档不下发（两 map 任一都不适用）。judge 治理链恒不
	// 下发（合议质量不随会话档位漂移，同选模纪律）。
	ThinkingExtraBody map[string]any `yaml:"thinking_extra_body"`
	FastExtraBody     map[string]any `yaml:"fast_extra_body"`
}

// Config 顶层配置（语义见 Phase① §2 决策 8 / §3）。
// 连接池缺省（2026-10-20）：database/sql 的缺省 MaxOpenConns=0（不限）——PG 的
// max_connections 默认 100 会被故障链并发打满 → 全站 too many clients（生产就
// 就绪阻塞项 Top10 #2，最可能的上线首日事故）。故给有界缺省。
//
// **单一事实源**：conf 的 applyDefaults 与 internal/repo 的装配兜底共用这三个
// 常量——两处各写一份字面量的话，改一处忘另一处就会出现「conf 说 10、DB 实
// 际是 0」的静默偏差。
const (
	// DefaultPoolMaxOpen 连接池上限缺省。分摊公式：副本数 × 本值 ≤ PG
	// max_connections 的 80%（8 副本 × 10 = 80 ≤ 100 的 80%），留余量给运维/
	// 监控连接。
	DefaultPoolMaxOpen = 10
	// DefaultPoolMaxIdle 空闲连接数缺省（须 < DefaultPoolMaxOpen，否则空闲
	// 连接白占数据库槽位，等于变相放宽上限）。
	DefaultPoolMaxIdle = 5
	// DefaultPoolConnMaxLifetime 连接最长存活时长缺省（避开 PG 服务端 idle
	// timeout 掐断客户端连接后拿到坏连接）。
	DefaultPoolConnMaxLifetime = 30 * time.Minute
)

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
		// Pool 连接池（双方言共用）。存在的原因是**缺省不限流就是事故源**：
		// database/sql 的缺省 MaxOpenConns=0（不限）→ PG 的 max_connections
		// 默认 100 会被打满 → 全站 "too many clients"。故缺省给有界值
		// （见 applyDefaults），并留显式配置入口给生产按副本数分摊。
		Pool struct {
			// MaxOpenConns 连接池上限。nil=未配置→缺省 10；**显式 0 拒载**
			//（0=不限，生产禁用）。分摊公式：副本数 × 本值 ≤ PG
			// max_connections 的 80%（8 副本 × 10 = 80 ≤ 100 的 80%）。
			MaxOpenConns *int `yaml:"max_open_conns"`
			// MaxIdleConns 空闲连接数。nil=未配置→缺省 5（须 < MaxOpenConns
			// ，否则空闲连接白占 PG 槽位）。
			MaxIdleConns *int `yaml:"max_idle_conns"`
			// ConnMaxLifetime 连接最长存活时长。nil=未配置→缺省 30m（避开
			// PG 服务端 idle timeout 掐断客户端连接）。
			ConnMaxLifetime Duration `yaml:"conn_max_lifetime"`
		} `yaml:"pool"`
	} `yaml:"storage"`

	// License 私有化授权（商业化前置，docs/PRODUCT_EVOLUTION_20261020.md §2.7）。
	// file=license 文件路径；空/未安装 = community edition（现状延续，不阻塞
	// 启动）。装了的 license 走 Ed25519 验签：验签失败/已过期 = 降级 community
	// + 明确原因（见 internal/license）。
	License struct {
		File string `yaml:"file"`
	} `yaml:"license"`

	Redis struct {
		Addr string `yaml:"addr"` // cluster 模式：timertask Redis 后端（自动化定时任务的跨副本预约）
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
		// LeaseTTL 实例心跳租约 TTL（批次一百三十三，0=缺省 60s；负=关闭心跳判定回落
		// 纯事件静默）。打点间隔 15s——调小须同步评估丢拍余量。心跳存活的他副本名下
		// running 会话免检（长步骤事件静默不再误收），租约过期名下会话快速回收。
		LeaseTTL Duration `yaml:"lease_ttl"`
		// RecoverBootGrace 启动孤儿对账宽限（批次二百八十四）：进程启动即收割「本副本
		// 名下+running+最后事件早于进程启动」的孤儿——不等 recover_stall 事件静默，
		// 消灭发版重启后「会话卡 running+输入排队死锁」窗口（sess-1010 在案）。0=判据
		// last_event < boot；正值=额外宽限（双进程重叠部署保护垫）；负=关闭启动对账。
		RecoverBootGrace Duration `yaml:"recover_boot_grace"`
		// ResumeInterrupted 中断自动续跑（批695，缺省关）：进程死亡/发版重启留下的
		// running 会话不按失败收敛，而是放回 created 并注入一条续跑说明，由派发面
		// 认领下一轮继续（本轮未收口的工具调用已在账本/副作用闸里，按结论续跑或对账）。
		//
		// ⚠ 这是**轮级**续跑（新一轮重新规划，不是字节级环节重放）；反复中断由自动
		// 续跑预算（scheduler.max_auto_continues / 会话 token 预算）兜底，达限回落
		// 失败收敛。缺省关=存量 deny-by-default 语义（该轮结束，用户追问才重开）。
		ResumeInterrupted bool `yaml:"resume_interrupted"`
	} `yaml:"cluster"`

	// Automation 定时自动化（spec 2026-09-11-automation）：调度引擎按 mode 自动选
	// ekit timertask 后端（standalone=LocalBackend / cluster=RedisBackend），本节仅配额。
	Automation struct {
		MaxTotal int `yaml:"max_total"` // 规则总数上限（防失控；缺省 200）
	} `yaml:"automation"`

	Knowledge struct {
		Dir      string `yaml:"dir"`      // 本地知识库目录（rag.Local TF-IDF 检索；空=禁用）
		Flywheel *bool  `yaml:"flywheel"` // 知识飞轮：会话成功后归档进 cases/（缺省 true）
		// FlywheelGroupCap 知识组饱和上限（批次二百二十七）：同用户输入（标题冒号后段，
		// 规范化见 internal/kbgroup）归档超限即跳过写盘——同输入反复诊断各归档一份，
		// 生产实测 4441 份仅 259 组、>94% 索引行是重复副本挤占 topK（评估文档
		// docs/RAG_ASSESSMENT_20261008.md）。nil=缺省 5；显式 0=关闭去重。存量压缩
		// 走 cmd/bq-kbclean --dedupe（键语义同源 internal/kbgroup）。
		FlywheelGroupCap *int `yaml:"flywheel_group_cap"`
		// ReviewExperts 知识审核流名单（M5-D）：命中的专家/链 slug 的飞轮归档
		// **不直写**，转入待审队列（bq_knowledge_review），人工批准后落盘+索引。
		ReviewExperts []string `yaml:"review_experts"`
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
			// MaxIndexFiles 向量面收录文件数上限（批次三百三十五：0/缺省=默认 500，
			// 负值同缺省）。超限按修改时间取最近 N 个，其余由 Local TF-IDF 词料路
			// 覆盖（hybrid 双路互补）。重扫已是增量形态（sha256 台账
			// .milvus-index-state.json，未变文件零 embedding 调用）——上限只约束
			// 首次建索引的一次性成本，大语料接入（如 redhat-docs 2385 篇）按
			// embedding 吞吐评估后放宽（生产环境 6000）。
			MaxIndexFiles int `yaml:"max_index_files"`
		} `yaml:"milvus"`
		Embedding struct {
			BaseURL   string `yaml:"base_url"`    // OpenAI 兼容 /v1 根（不含 /embeddings）
			APIKeyEnv string `yaml:"api_key_env"` // key 的环境变量名
			Model     string `yaml:"model"`
			Dim       int    `yaml:"dim"` // 向量维度（需与模型输出一致）
			// 双主人互指（AGENTS 纪律；批次一百九十五起实为三主）：本段同时供给 ①知识
			// 索引（rag.backend=milvus）②意图语义路由层（intent.semantic，config.go
			// intent 段注释单向指入的反向）③记忆语义检索（memory_svc embedder，R1）。
			// 配置齐即激活语义面——曾对调试假服务乱接管 golden 路由（2026-10-04，409315d）。
		} `yaml:"embedding"`
	} `yaml:"rag"`

	// Intent 意图路由面调优（批次一百一十八）：LLM 分类置信度门槛与 embedding 语义路由层。
	// 成本档位：意图分类模型链独立于诊断链（llm 模型表 intent 前缀，settings 页换装跟随），
	// 建议配低成本档；语义层启用后大部分请求在 embedding 层收口，LLM 分类调用量随之下降。
	Intent struct {
		// MinConfidence LLM 分类置信度门槛（0-1 开区间；0=缺省 0.6）。校准方法：
		// golden 路由集（internal/engine/scheduler/testdata/golden_routing.yaml）+
		// go run ./cmd/tool routecheck，在真实 LLM 档上扫阈值取召回/误派平衡点。
		MinConfidence float64 `yaml:"min_confidence"`
		// Semantic embedding 语义路由层：条目路由描述向量化后与输入近邻匹配，过线即
		// 路由（layer=semantic）——同义改写不再依赖手补词表，且命中时省一次 LLM 分类
		// 调用。embedding 端点复用 rag.embedding 配置；未配置/构建失败/调用失败=层
		// 静默旁路，确定性链路照常兜底（零行为退化）。
		Semantic struct {
			Enabled  *bool   `yaml:"enabled"`   // 总闸（缺省 true；embedding 未配=事实关闭）
			MinScore float64 `yaml:"min_score"` // cosine 近邻下限（0-1；0=缺省 0.5）
			// QueryInstruction 查询侧 instruction 前缀（批次二百二十九）：指令感知模型
			// （Qwen3-Embedding 类）官方用法=query 侧带任务指令、条目侧不带——只拼在
			// 用户输入向量化之前，条目向量化与词面/LLM 面零触碰。空=不加（bge 类非
			// 指令模型须保持空，前缀会稀释原始语义）。校准：cmd/tool routecheck -semantic
			// -semantic-instruction。
			QueryInstruction string `yaml:"query_instruction"`
			// Embedding 语义层独立 embedding 端点（批次二百二十九）：与 rag.embedding
			// 三主（知识索引/记忆检索共用）解耦——语义路由换指令感知模型侧车不必连动
			// 知识索引重索引。段配置不全时回落 rag.embedding（三主共用维持现状）。
			Embedding struct {
				BaseURL   string `yaml:"base_url"`
				APIKeyEnv string `yaml:"api_key_env"`
				Model     string `yaml:"model"`
				Dim       int    `yaml:"dim"`
			} `yaml:"embedding"`
		} `yaml:"semantic"`
		// MemoryHint 记忆先读路由提示面（批次一百六十一，对标 ZCode「先读记忆再动手」）：
		// 机器身份会话首轮全链分类落 self（无任何一路命中）时，沿用同主机近期 succeeded
		// 会话的专家绑定作为经验路由。增益件非正确性依赖件——显式开关缺省关，开启时启动
		// WARN；命中必过插拔闸，查询失败静默旁路。
		MemoryHint struct {
			Enabled     bool `yaml:"enabled"`      // 总闸（缺省 false）
			MinSessions int  `yaml:"min_sessions"` // 经验成立下限（0=缺省 2）
		} `yaml:"memory_hint"`
	} `yaml:"intent"`

	// Memory 分层记忆平面配置。SubjectPageAutoRefresh 患者画像 dirty 自动重生成
	//（批次二百二十）：缺省关（烧 LLM 钱的面显式开——配置齐即激活显性化纪律，
	// 开启时启动 WARN）；开启后后台 sweep 周期扫置脏画像行走真实生成链刷新，
	// 每轮限张数防 LLM 面风暴。
	Memory struct {
		SubjectPageAutoRefresh struct {
			Enabled         bool `yaml:"enabled"`          // 总闸（缺省 false）
			IntervalMinutes int  `yaml:"interval_minutes"` // 扫描周期（0=缺省 30）
			MaxPerRound     int  `yaml:"max_per_round"`    // 每轮重生成上限（0=缺省 3）
		} `yaml:"subject_page_auto_refresh"`
	} `yaml:"memory"`

	// Experts 领域包根目录（平台化，spec §3）：专家定义外置唯一事实源；缺失或为空时
	// 首次启动从内嵌 seed 模板自动落盘（只补缺不覆盖）。默认 ./experts（相对工作目录）。
	Experts struct {
		Dir string `yaml:"dir"`
	} `yaml:"experts"`

	// Plugin 插件市场运行时治理（批次四百三十八）：安装/升级/卸载产生的**历史版本**
	// 落在 experts/_trash/（设计上是「可回滚找回」），此前**无任何清理路径** ⇒
	// 每次升级留一份完整包（领域包可达数十 MB）⇒ 长期运行必然吃满磁盘。
	Plugin struct {
		// TrashRetentionDays 历史版本保留天数：0=缺省 7；负数=永保留（显式语义，
		// 非未配置）；>0 按天清扫（启动时清一次）。
		TrashRetentionDays int `yaml:"trash_retention_days"`
	} `yaml:"plugin"`

	// Market 插件市场源（批598 A 段）：市场页浏览（GET /api/v1/market/plugins）与
	// 按名安装（POST /api/v1/market/plugins/:name/install）取件的来源。取件面=
	// git URL（浅克隆）或本机目录（沙盘/e2e 用；resolveBundle 本地路径透传不 clone）。
	// 空值=缺省官方 hub——缺省常量单源在 internal/markettool.DefaultHubURL（conf 是
	// 配置形状层，不 import markettool；装配根 run.go 注入 PluginSvc 时补缺省）。
	Market struct {
		// HubURL hub 来源：git URL 或本地目录；空=官方 hub（markettool.DefaultHubURL）。
		HubURL string `yaml:"hub_url"`
		// Ref 可选 git 分支/标签；空=远端默认分支（本地目录来源忽略本项）。
		Ref string `yaml:"ref"`
		// CacheTTL hub bundle 取件缓存 TTL（批599 B）：>0 启用（缓存目录
		// <data>/market-cache/，命中期内直接复用、过期重取、源 clone 失败回落陈旧
		// 缓存并打日志——降级可见不伪装新鲜）；0=禁用（缺省，per-request clone，
		// 行为与批598 一致——「配置齐即激活须显性化」纪律：缓存是性能优化，启用=
		// 显式配置而非存在即接管）。
		CacheTTL Duration `yaml:"cache_ttl"`
	} `yaml:"market"`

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
	// Loopback 回环通道供 e2e/本地演示（BQ_IM_LOOPBACK=1 强开）。业务通道的 conf
	// seed 形态（im.channels，批次九十三）已于批次二百零三退役——控制台 IM 页为
	// 唯一管理面（bq_im_channel 单源）。
	IM struct {
		Enabled  bool `yaml:"enabled"`  // 总闸（回环通道自证不依赖总闸）
		Loopback bool `yaml:"loopback"` // 回环通道：HTTP 注入 + 出站回执
		// LoopbackMember 第二回环实例（批次八十五，BQ_IM_LOOPBACK_MEMBER=1 强开）：
		// 通道 loopback-m，群路由 member 档——e2e 同实例双态验证用。
		LoopbackMember bool `yaml:"loopback_member"`
	} `yaml:"im"`

	// Intake 入口准入面（批次五百二十五，方案 §3.2）：档位 + 三格。
	//
	// Mode 缺省 **legacy**（不判不记，与接线前逐字一致）——这是本仓「配置齐即激活」
	// 教训的正向形态：新机制必须显式开启，不许因为配置段存在就改变线上入口行为。
	// observe 只记台账不改行为（「如果放权会接哪些活」的数据集）；enforce 才收口。
	// env BQ_INTAKE_MODE。
	Intake struct {
		Mode string `yaml:"mode"` // legacy（缺省） | observe | enforce
		// Matrix 三格可配档位（空 = admission 缺省档）。列白名单 + 点名恒 explicit，
		// 不可配——那是最强的一格，能配小就等于能「配置化地否认人话」。
		Matrix struct {
			// ListedUnaddressed 在白名单但未点名（缺省 inferred，仅当作用域接收全部消息）。
			ListedUnaddressed string `yaml:"listed_unaddressed"` // 空=inferred | explicit | ignore
			// UnlistedAddressed 不在白名单但点名（缺省 ignore；explicit=谁点名都接）。
			UnlistedAddressed string `yaml:"unlisted_addressed"` // 空=ignore | explicit | inferred
			// UnlistedUnaddressed 不在白名单且未点名（缺省 ignore）。
			UnlistedUnaddressed string `yaml:"unlisted_unaddressed"` // 空=ignore | inferred | explicit
		} `yaml:"matrix"`
	} `yaml:"intake"`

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
		// WorkspaceArchiveDir 目标主机文件改动归档根目录（批次四百五十五，阶段六）：
		// Agent 在目标机上改写文件**之前**，terminalx 把**改前内容**落盘到
		// <dir>/<session_id>/，控制台据此算「改了什么」的差异。
		// ⭐ 旧内容**不进 LLM 上下文**（只落盘；tool result 逐字不变）——
		//   否则那份内容会占模型上下文、触发输出预算截断，而对模型无用。
		// ⭐ 缺省空=**该能力关闭**（不落盘、不报错）：与「配置齐即激活」相反——
		//   归档能力要有显式目录授权。
		// 装配面会把它转成绝对路径注入给 terminal-assistant 工具进程
		// （BQ_WORKSPACE_ARCHIVE_DIR）——工具进程的 cwd 可能与服务器不同。
		WorkspaceArchiveDir string `yaml:"workspace_archive_dir"`
		// SpillTTL 存档按龄清理（批三百零一，dsh「retention-period cleanup」对标）：
		// 非零时写侧顺手删除超过该龄的存档（32 份数护栏另管，量纲不同各管各）；0=不按龄
		// （存量行为，按数护栏即全部）。无后台任务纪律不变——清理只在写存档时顺手做。
		SpillTTL Duration `yaml:"spill_ttl"`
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

	// Sandbox per-run 沙箱（M3-B，spec §5.2/§5A.5）：缺省硬关；启用必须显式 image。
	// 关闭时执行面走既有路径（本机/远端 SSH），零行为变化。
	Sandbox SandboxConfig `yaml:"sandbox"`

	// McpServer MCP Server 形态（批次九十六，G6；对标 k8sgpt serve --mcp/MaxKB 双向）：
	// 把平台能力（建会话/追问/状态/报告/记忆检索）暴露为 MCP server 供 IDE/IM/外部平台
	// 编排。**缺省硬关**（装包≠开洞同纪律）；enabled 时 token 必填（空 token 启动即失败
	// ——裸奔 MCP=任意内网进程可建会话烧 token）。env BQ_MCP_SERVER_ENABLED/TOKEN/ADDR。
	McpServer struct {
		Enabled bool   `yaml:"enabled"`
		Addr    string `yaml:"addr"`  // 缺省 127.0.0.1:8976（独立端口：Streamable HTTP，非主服务面）
		Token   string `yaml:"token"` // Bearer 凭据（常量时间比对）；空=enabled 拒启
	} `yaml:"mcp_server"`

	// OpenAICompat OpenAI 兼容 chat/completions 形态（批次二百八十二，mcpserver 同
	// 治理口径）：把专家以 OpenAI chat 模型形态暴露给任意 OpenAI SDK/IDE。**缺省硬关**；
	// enabled 时 token 必填（空 token 启动即失败，同裸奔 MCP 拒启纪律）。请求
	// Authorization: Bearer <token> 常量时间比对（OpenAI SDK 天然兼容）。env
	// BQ_OPENAI_COMPAT_ENABLED/TOKEN/ADDR。
	OpenAICompat struct {
		Enabled bool   `yaml:"enabled"`
		Addr    string `yaml:"addr"`  // 缺省 127.0.0.1:8977（独立端口：SSE 流式，非主服务面）
		Token   string `yaml:"token"` // Bearer 凭据（常量时间比对）；空=enabled 拒启
	} `yaml:"openai_compat"`

	// ExtAPI 外部接入面（批次四百四十九）：把工作流以「**可嵌入聊天挂件 + REST**」
	// 暴露给别的程序——右下角小气泡 → 右侧对话面板 → 背后是工作流（链）运行与
	// 同工作流二次提问。**缺省硬关**（装包≠开洞同纪律）；enabled 时 token 必填
	// （空 token 启动即失败——裸奔=任意内网程序可建会话烧 token）。env
	// BQ_EXT_API_ENABLED/TOKEN/ADDR/ALLOWED_ORIGINS。
	ExtAPI struct {
		Enabled bool   `yaml:"enabled"`
		Addr    string `yaml:"addr"`  // 缺省 127.0.0.1:8990（独立端口：REST+SSE，非主服务面）
		Token   string `yaml:"token"` // Bearer 凭据（常量时间比对）；空=enabled 拒启
		// AllowedOrigins 跨源嵌入放行的来源（浏览器同源策略）。空=只同源可用
		// （挂件与 API 同源时零配置即可用）；"*"=全放行（慎用：等于把 token 的
		// 可达面扩到任意站点）。
		AllowedOrigins []string `yaml:"allowed_origins"`
	} `yaml:"ext_api"`

	// Credentials 凭证平面（spec 2026-09-11-credential-plane-design §12）：目前仅主密钥来源。
	Credentials struct {
		MasterKeyEnv string `yaml:"master_key_env"` // 缺省 BQ_CREDENTIAL_KEY；未配置时自动生成 data/credentials.key
		// KeyCommand KMS 对接命令（批次二百七十六 密钥治理；env BQ_CREDENTIAL_KEY_COMMAND）：
		// 执行取 stdout 的 32 字节 hex/base64 密钥（Vault/云 KMS CLI 直对接）。加载链
		// env → command → file → 生成；command 按空白切 argv 直 exec 不过 sh -c。
		KeyCommand string `yaml:"key_command"`
	} `yaml:"credentials"`

	// LLM 大模型服务：文件配置为基座，设置页保存的 DB 覆盖（settings_svc）在启动与
	// 热更新时合并于此。
	LLM LLMConfig `yaml:"llm"`

	// Decision 决策模型服务（System One 协议：Jev 托管 / Laya 自托管同协议）。
	// 决策模型不是 chat 模型——它只做 choice/score/noul 三原语判定，不接
	// eino 的 BaseChatModel 链，故独立成段。缺省 mode=off（不调用）。
	Decision DecisionConfig `yaml:"decision"`

	Approval struct {
		Timeout Duration `yaml:"timeout"` // 审批超时（deny by default）；测试可配 30s
		// AskUserTimeout ask_user 提问卡挂起窗口（批次二百五十一，缺省 5m）：轮内等待
		// 受单轮预算钳制，超窗专家按声明假设继续——与审批窗分开配置（超时仍 deny by
		// default 管道同一实现）。
		AskUserTimeout Duration `yaml:"ask_user_timeout"`
		Secret         string   `yaml:"secret"` // 执行凭据 HMAC 密钥；cluster 必填（跨副本共享），standalone 空=启动随机
		// RequireSeparateApprover 审批人≠提审人强制分离（默认关）：开启后 approve 类决策的
		// operator 不得等于提审人（会话创建者），防止同一身份自提自批高危变更；reject 恒允许。
		// 提审人来自会话创建者（Creator 顺流 Approval.CreatedBy）；鉴权关闭期无身份不生效。
		//
		// ⚠️ **开启前先确认部署里有第二个能批的人**（本项默认关不是疏忽，见下）：
		// 该闸有**两个执行面**，开启后同时生效——
		// ① 决策面：提审人本人 approve 被拒（approval.Decide）；
		// ② 策略面：人为创建的会话一律钳在 confirm（不能选 auto/full，auto 会由
		//    system_policy 代批直接执行 ⇒ 自提自批从决策面绕到策略面）。
		// 而「普通操作者仅可决策本人提审的审批单」是另一道**属主闸** ⇒ 两者互斥：
		// 非 admin 提审的审批单在普通操作者档位下**无人可批**（提审人被决策面拒、
		// 他人被属主闸拒）⇒ 会话卡到审批超时（deny by default）。
		// ⇒ 实际可用形态只有两种：① admin 提审 + 另一 admin 批；② 非 admin 提审 +
		// admin 批。**单一 admin 部署开启即等于人为会话全部无法收尾**——
		// 且这是**早失败**而非静默卡死：候选决策人集合为空时，Submit 阶段直接拒
		// （错误指向「补管理员或关闭本闸」），开机时也会 WARN 部署规模不足。
		// 判定口径单源：候选决策人 = admin 角色 ∧ 未停用 ∧ ≠ 提审人
		// （internal/service/approval 的 separationDeciders）。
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

	// Generalist 通用轨编排开关（批次二百零八 GE2 迭代勘探，spec
	// 2026-10-07-promotion-channel-generalexec-design.md §7）：iterative_explore=true 时
	// 综合环节可自判证据缺口（explore_gaps）发起受限续轮勘探——成员仍限只读三棱镜同集，
	// 每轮缺口 ≤3、续轮上限 max_explore_rounds（缺省 2，代码钳 ≤3=全程最多 3 轮 9 路）；
	// 缺省关=一次性三棱镜零漂移，golden 增补续轮用例后再定缺省开。
	Generalist struct {
		IterativeExplore bool `yaml:"iterative_explore"`
		MaxExploreRounds int  `yaml:"max_explore_rounds"`
		// MaxConcurrentSpawns 全局 spawn 并发容量上限（批次五百五十）：跨会话合计
		// 在跑的子任务数硬上限（dispatch_explore 每次调用起 3 路并行 + dispatch_agent
		// 单派 1 路，无此闸则总量随会话数**无界**——每个子任务是完整 LLM 会话，
		// 无界并发直接放大成无界模型并发与配额消耗）。
		// 0=缺省 8（与 dsh maxActiveSubagents 同款）；负值=不限（兼容旧行为，慎用）。
		// 语义=**准入不排队**：满即拒（报错文本自带成因与处置），不阻塞等待——
		// 排队会把「容量已满」变成「任务卡住」，用户无从分辨。
		MaxConcurrentSpawns int `yaml:"max_concurrent_spawns"`
		// SpawnQuotaGlobal spawn 并发配额是否**跨副本**（批次五百八十八，kernel
		// scheduling.QuotaStore 收编）：
		//   false（缺省）= 进程内计数（现状：多副本实际合计上限 = N × max_concurrent_spawns）；
		//   true        = 走 DB 账本（bq_quota_ledger/bq_quota_lease），多副本合计不超上限。
		// 依赖 DB；上限 0/负（不限档）时账本自动不启用。**缺省关=不改变既有行为**。
		SpawnQuotaGlobal bool `yaml:"spawn_quota_global"`
	} `yaml:"generalist"`

	// PTC 程序化工具编排三预算（批三百零五）：deadline/绑定调用次数/绑定输出累计字节
	// ——失控循环与内存的治理闸。
	PTC struct {
		Timeout        Duration `yaml:"timeout"`          // 墙钟预算（vm.Interrupt 中断）；0=缺省 30s
		MaxCalls       int      `yaml:"max_calls"`        // 绑定调用次数上限；0=缺省 50
		MaxOutputBytes int      `yaml:"max_output_bytes"` // 绑定输出累计字节上限；0=缺省 256KB
	} `yaml:"ptc"`

	// VerdictJudge 结论合议层（spec 2026-09-15-verdict-judge-design）：见 VerdictJudgeConfig。
	VerdictJudge VerdictJudgeConfig `yaml:"verdict_judge"`

	// Alert 告警 webhook 接入（A2 告警驱动面，spec 2026-09-14-aiops-uplift-design §2）。
	Alert struct {
		// WebhookToken Bearer 鉴权令牌；空=端点整体 403（不裸奔，显式配置才启用）。
		WebhookToken string `yaml:"webhook_token"`
		// MergeWindow 风暴合并窗口：窗口内同源告警超过 MergeMax 条 → 注入最新告警会话而非新建。
		MergeWindow Duration `yaml:"merge_window"` // 缺省 5m
		MergeMax    int      `yaml:"merge_max"`    // 缺省 10
		// ChainRoutes 告警→诊断链路由规则（批次二百零三退役）：conf seed 形态与
		// /chains/routes conf 只读视图一并撤除——bq_alert_route（事件源页管理）为
		// 唯一规则源，链触发匹配与触发器视图均读 DB。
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
		// MaxGraphNodes 图模型单次执行的节点预算（spec 2026-10-22 §5.6；0=缺省 64）。
		// 预算耗尽即终止并留痕——防「图写太多节点把一次会话拖死」。
		MaxGraphNodes int `yaml:"max_graph_nodes"`
		// MaxGraphDepth 图模型单次执行的层数预算（0=缺省 16）。层数=拓扑深度。
		MaxGraphDepth int `yaml:"max_graph_depth"`
		// WFEngine 只读巡检工作流的执行引擎路由（迁移 M1，PHASE2_PLAN §1A）：
		// ""（缺省）/off = 既有图执行器；readonly = 只读子集（agent/tool/condition，
		// 无审批/通知/副作用/子链）经 runtime Workflow 引擎执行；其余值按 off 并留日志。
		// 路由在链入口一次定死——运行中不回落（同任务禁双写）。
		WFEngine string `yaml:"wf_engine"`
		// WFStore 只读链 wf 路径的快照存储形态（迁移 M1 深水区）：
		// ""（缺省）/memory = 进程内（重启失快照，只读链可安全重跑）；
		// mysql = 宿主主库持久快照（bq_wf_snapshot，kernel StoreCAS 判据：
		// 条件更新 WHERE seq < ?，跨重启续跑）。所有权闸仍为进程内（多副本
		// 独占待 Board 面，M1 单副本假设）。未知值装配期按 memory 并留日志。
		WFStore string `yaml:"wf_store"`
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
		// StepTimeoutOverrides 按派发目标覆盖单环节上限（批次一百八十）：键=专家/链
		// slug（=意图决策的 dec.Target），未命中走 StepTimeout；conv_mode=deep 再 ×2。
		// 内置缺省见 scheduler builtinStepTimeoutOverrides（k8s-cluster-audit=30m）。
		StepTimeoutOverrides map[string]Duration `yaml:"step_timeout_overrides"`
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
		// TurnTokenBudget 单轮 token 预算（prompt+completion，单次 HandleTask 一轮内累计；0=不限）。
		// 与 SessionTokenBudget 互补：后者只闸「自动续跑」，而单轮内多环节/多次重试照样能
		// 烧掉数十万 token（2026-12-04 43 实弹：四项巡检的续跑轮 68 次调用、88.7 万 prompt
		// token）。本轮累计达预算即协作取消本轮（failed 收敛并明示已用/预算；已完成环节
		// 保留在历史可续跑），缺省 0=关（存量行为零变化）。
		TurnTokenBudget int64 `yaml:"turn_token_budget"`
		// TurnTokenBudgetByChain 按链覆盖单轮 token 预算（键=链 slug，**精确匹配**；
		// 值<=0 表示该项不生效、回落全局 TurnTokenBudget）。
		//
		// 为什么需要分档（2026-12-10 M2 实弹）：全局 400k 是防失控闸，但真实巡检链
		// 历史完成值达 ~638k（workflow/host-quick-audit，11-25 实弹）——一刀切会
		// 把「正常但长」的链一并拦死（引擎无关：legacy 与 wf 同闸）。按链覆盖让
		// 高预算只对显式声明的链生效，全局闸不削弱。
		TurnTokenBudgetByChain map[string]int64 `yaml:"turn_token_budget_by_chain"`
		// ContinuationWallClock 续跑墙钟模式：per_turn（缺省，每轮独立计时=旧行为）|
		// shared（首轮起算共享 deadline，自动续跑轮沿用同一锚点，超时统一 timed_out）。
		ContinuationWallClock string `yaml:"continuation_wall_clock"`
		// RetryQueuedOnFailure 失败路径排队自动重试（默认关）：编排失败且队列非空时
		// 是否自动以排队输入重开一轮（仍受 MaxAutoContinues 预算约束）。缺省关=保守
		// 取向（对齐 ZCode「中断后队列不自动续跑」），但失败收尾会明示结算排队并留痕。
		RetryQueuedOnFailure bool `yaml:"retry_queued_on_failure"`
		// CompactThresholdTokens 跨轮压缩压力阈值（批次三十六）：摘要+近轮结论估算
		// token 超过才起【历史压缩】环节折叠（0=缺省 2200；负=压缩面整体关闭，行为=现状）。
		// 估算口径为字符÷3、CJK×2（scheduler/compact.EstimateTokens），非 provider 真值。
		CompactThresholdTokens int `yaml:"compact_threshold_tokens"`
		// RequestSnapshot 模型可见请求存档（批次二百八十六，对标 deepseek-harness
		// 「model-visible means logged」）：true=每个 LLM 环节把实际发给模型的
		// system+query 全文落 bq_request_snapshot（每会话保留最新 16 份，写侧修剪）。
		// 缺省关=显式开关纪律（评测 replay 归因/诊断取证/审计重建部署开启；存储面
		// 单环节数十 KB 量级，常开须评估库容）。
		RequestSnapshot bool `yaml:"request_snapshot"`
		// ContextWindowTokens 上下文窗口口径（批次二百八十七，请求压力计基线，dsh
		// token-meter 对标）：0=缺省 128000；负=压力面整体关闭（构成条不带压力字段、
		// 高水位告警与压缩预折叠闸不触发，存量行为）。平台级单值口径——会话选模各
		// 模型窗口不同，v1 不按模型分档，按在用模型的最小窗口设保守值。
		ContextWindowTokens int `yaml:"context_window_tokens"`
		// DrainTimeout 轮次排水预算（批次二百九十四，差距审计 P0-2）：SIGTERM 优雅
		// 停机时等在途轮自然收敛的上限（0=缺省 60s；负=关闭排水=存量语义「停机即
		// 杀轮，留给启动对账收敛」）。turn ctx 与根 ctx 取消脱钩由本开关控制；部署侧
		// docker stop grace / k8s terminationGracePeriod 须 ≥ 本值+启动对账余量。
		DrainTimeout Duration `yaml:"drain_timeout"`
		// ArtifactsBudget 上游产物注入视图总预算（批次一百二十七，字节）：runner 组装把
		// artifacts 按分级摘要渲染进下游 prompt，超限从最旧报告起降级为单行（近的保全量）。
		// 0=缺省 120KB；负=不限（不做总量降级，保留字段级截断）。
		ArtifactsBudget int `yaml:"artifacts_budget"`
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
		// MaxInflight 单副本在飞编排上限（2026-10-03 会话平面审计）：dispatcher 认领量
		// 不超过空闲槽位，超出部分留 created 等下一拍——告警风暴/自动化批量触发不再
		// 无界并发烧 LLM/DB。0=缺省 8；负数=不限（旧行为）。
		MaxInflight int `yaml:"max_inflight"`
		// ControlPlaneLeader 控制面 leader 门（多副本下只让 leader 跑**全局**控制面
		// 作业：审批到期清扫 / 事件保留清扫 / 审计外发与清扫 / 定期在线评测 / 知识归档
		// 兜底扫描）。选主复用实例心跳表（确定性、无协调、无新增状态面），见
		// internal/leader 与 docs/CONTROL_PLANE_LEADER.md。
		// nil=缺省开；false=全副本都跑（存量语义——控制面作业幂等，多跑只是浪费，
		// 唯在线评测多跑会直接重复烧 LLM 配额）。
		//
		// ⚠️ 门控只针对**全局**作业：每副本作业（event-tail 的 SSE 补灌、知识归档的
		// 事件半边）**不过门**——它们服务本副本的连接与事件，套上 leader 门会让
		// 非 leader 副本的 SSE 收不到他副本事件、其编排的会话永不归档。
		ControlPlaneLeader *bool `yaml:"control_plane_leader"`
	} `yaml:"scheduler"`

	// Events 会话事件面（bq_event）治理：append-only 单调空间（SSE 游标/审计共源），
	// 无保留策略即无限膨胀——SSE 回放与审计查询随表龄线性变慢。
	Events struct {
		// RetentionDays 事件保留天数（按 created_at 批量清扫，只清过程留痕，会话行/
		// 报告/用量台账不动）：0=缺省 30；负数=永保留（旧行为）。
		RetentionDays int `yaml:"retention_days"`
	} `yaml:"events"`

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

	// EvalAuto 定期在线评测（批次一百八十八 R6c）：golden 趋势自动化——对配置案例集
	// 周期发起真实 LLM 评测运行。enabled 缺省关；开启即 boot WARN 显性化（额度消耗面）。
	EvalAuto EvalAutoConfig `yaml:"eval_auto"`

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
		// ForcePasswordChange 播种账号**强制改密**（批次四百四十三，企业级初始口令治理）。
		//
		// 语义：播种口令来自**日志或配置文件**（不是人选的）⇒ 开启后该账号除改密面外
		// 一律 403，直到改密。⚠️ **缺省 false**：开发/演示形态（admin/admin）会被这
		// 个闸整个挡住 ⇒ 属显式开关而非默认行为（与「新能力须显性化」同纪律）。
		// 生产部署建议开启（口令既已出现在日志/配置里 ⇒ 必须换掉）。
		ForcePasswordChange bool `yaml:"force_password_change"`
		// PasswordPolicy 口令策略（批次四百四十二，企业级账号治理；注册与改密**同源**）。
		PasswordPolicy struct {
			// MinLength 最小长度：0=缺省 8。
			MinLength int `yaml:"min_length"`
			// MaxLength 最大长度：0=缺省 64；**硬封顶 72 字节**——bcrypt 只校验口令
			// 前 72 字节，超出部分不参与校验 ⇒ 超长口令会让「两个不同口令等价」。
			MaxLength int `yaml:"max_length"`
		} `yaml:"password_policy"`
		// Oidc OIDC 登录（批次九十二，G2a；authorization code + PKCE + RS256 JWKS 验签）。
		// 三要素（issuer/client_id/client_secret）任一空=整体关闭（零行为：端点 404、
		// 登录页无 SSO 入口，现网形态不变）。账号解析三级：sub 绑定 → 同名 auto_link →
		// 建号（role=user、无口令）。
		Oidc struct {
			Issuer          string   `yaml:"issuer"` // 发现文档 <issuer>/.well-known/openid-configuration
			ClientID        string   `yaml:"client_id"`
			ClientSecret    string   `yaml:"client_secret"`    // 机密客户端（token 端点 POST 凭据）
			Scopes          []string `yaml:"scopes"`           // 缺省 openid profile email
			UsernameClaim   string   `yaml:"username_claim"`   // 账号映射 claim（缺省 preferred_username，回落 email→sub）
			AutoLink        *bool    `yaml:"auto_link"`        // 同名本地账号自动绑定（缺省 true；false=冲突即拒）
			ConsoleRedirect string   `yaml:"console_redirect"` // 回调落回前端地址（缺省 /console/）
			// TeamSync groups→team 自动同步（批次一百一十七）：登录 claims["groups"] 映射
			// 团队成员关系（登录即入队免拉人）。Enabled=false（缺省）零行为；GroupPrefix
			// 过滤（空=全部 groups 采纳）；AutoCreate=true 时团队不存在自动建（slug=group
			// 名 slug 化，CreatedBy=oidc-sync）；同步语义=只增不删（成员手工入队不受影响）。
			TeamSync struct {
				Enabled     *bool  `yaml:"enabled"`
				GroupPrefix string `yaml:"group_prefix"`
				AutoCreate  *bool  `yaml:"auto_create"`
				Prune       *bool  `yaml:"prune"` // 双向回收（批次二百四十五）：true=登录 groups 差集回收 oidc 来源成员（manual/owner 行恒豁免；缺省 false=只增不删）
			} `yaml:"team_sync"`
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
		// RegisterDisabled 注册面关闭闸（批次一百六十二攻击面收敛；缺省 false=现行
		// 邀请码注册面在线）。邀请码+IP 日限是注册面的既有门槛，本闸是部署级 kill
		// switch：收敛后注册端点一律 403，新成员走 admin 邀请码之外再无自助入口——
		// 互联网可达的部署建议关闭。env BQ_AUTH_REGISTER_DISABLED=1。
		RegisterDisabled bool `yaml:"register_disabled"`
	} `yaml:"auth"`

	// Teams 团队域配额（批次一百二十）：DailySessionQuota=每团队每日可挂团会话数上限
	//（0=不限；只闸人工挂团路径 SetSessionTeam——IM/工单/自动化机器 stamp 不受闸，
	// 防静默丢单；当日=本地时区零点起算）。多团队共享部署的资源公平性杠杆。
	Teams struct {
		DailySessionQuota int `yaml:"daily_session_quota"`
	} `yaml:"teams"`

	// AccessLog HTTP 访问行为日志面（spec §3/§6）：中间件落库 + admin 查询 + 保留期清扫。
	AccessLog struct {
		Enable        *bool `yaml:"enable"`         // 三态，nil=缺省开
		RetentionDays int   `yaml:"retention_days"` // 默认 30
	} `yaml:"access_log"`

	// Audit 管理操作审计面（批次二百六十六，企业级 P0；spec 2026-10-10 企业级 P0 设计
	// §①，设计档已归档 git 历史）：bq_audit_log
	// 防篡改哈希链（append-only）+ 长期保留 + SIEM 外发。与 access_log（HTTP 行为面，
	// 30 天）和 events（运行过程面，会被保留清扫）互补：本面只收管理动作（设置变更/
	// 审批决策/凭证操作/角色变更/插件与团队治理），是企业安全评审的审计单源。
	Audit struct {
		Enable *bool `yaml:"enable"` // 三态，nil=缺省开（AuditOn 取值）
		// RetentionDays 本地链保留天数：0=永保留（缺省，长期审计语义）；>0 按 ts 清扫
		// ——清扫会截断链头，链校验自动降级为「最早存活行起」（防截断对账靠外发面）。
		// 负数非法（validate 拦截）。
		RetentionDays int `yaml:"retention_days"`
		// Forward SIEM 外发（缺省全空=不外发，仅本地链）。游标存 bq_setting
		// （audit.forward.cursor），多副本共享、重启续传；发送失败不推进游标
		// （at-least-once，SIEM 侧按 id 去重）。
		Forward struct {
			PollSeconds int `yaml:"poll_seconds"` // 游标轮询周期秒，默认 10
			BatchSize   int `yaml:"batch_size"`   // 单轮取批上限，默认 200
			// WebhookURL JSON POST 外发端点（过 netguard SSRF 守卫）；配了
			// WebhookSecret 则带 HMAC-SHA256 签名头 X-Bianque-Signature: sha256=<hex>。
			// env BQ_AUDIT_WEBHOOK_URL / BQ_AUDIT_WEBHOOK_SECRET。
			WebhookURL    string `yaml:"webhook_url"`
			WebhookSecret string `yaml:"webhook_secret"`
			// SyslogAddr RFC5424 外发（host:port；msg=同构 JSON）。空=不发。
			// env BQ_AUDIT_SYSLOG_ADDR。
			SyslogAddr string `yaml:"syslog_addr"`
			// SyslogNetwork udp（缺省）| tcp。
			SyslogNetwork string `yaml:"syslog_network"`
		} `yaml:"forward"`
	} `yaml:"audit"`

	// Console 控制台扩展面（批次四百五十五：运维工作台）。
	Console struct {
		// Terminal 页面终端面：浏览器里操作一条**本机 PTY** 会话。
		//
		// ⚠️ **缺省硬关**（enabled 缺省 false）——这不是「配置齐即激活」的面：
		// 开启即等于把「服务端 shell」交给浏览器用户，判定权在管理员手里，
		// 不能靠「配置段存在」隐式激活。
		//
		// 另：即便 enabled，仍需 **admin 角色**（能力词 console.terminal）才能换票。
		Terminal struct {
			Enabled bool `yaml:"enabled"`
			// Shell 启动的 shell；空=从 $SHELL 推导，回落 /bin/bash。
			Shell string `yaml:"shell"`
			// IdleTimeout 会话空闲回收时限（分钟）；0=缺省 30 分钟。
			IdleTimeout Duration `yaml:"idle_timeout"`
			// MaxSessions 单进程并发会话上限；0=缺省 8。
			MaxSessions int `yaml:"max_sessions"`
		} `yaml:"terminal"`
	} `yaml:"console"`

	// Security 边界安全面（2026-09-22 安全批）：XFF 可信代理声明 + metrics 抓取令牌
	// + 匿名端点限流。
	Security struct {
		// TrustedProxies 可信反代地址（CIDR 或单 IP）。仅当 TCP 对端落在清单内时才
		// 采信 X-Forwarded-For（取最右一跳为真实客户端）；缺省空=一律不信任 XFF——
		// 直连场景伪造 XFF 可重置匿名 IP 配额。反代部署（如 openresty 前置）须把
		// 反代出口地址列入（并确保反代设置 X-Forwarded-For）。
		TrustedProxies []string `yaml:"trusted_proxies"`
		// MetricsToken /metrics 抓取令牌（批次一百六十二攻击面收敛；缺省空=匿名可抓
		// 现行不变）。设置后 Prometheus 侧配 bearer_token，匿名抓取一律 401——指标面
		// 含模型名/调用量/成本/熔断态等运营情报，公网可达部署建议启用。
		// env BQ_METRICS_TOKEN。
		MetricsToken string `yaml:"metrics_token"`
		// AnonIPRatePerMin 匿名端点预鉴权 per-IP 限流（批次一百六十四；指针三态：
		// nil=缺省 600 次/分，显式 0=关）。覆盖 auth（login/register/oidc）/hooks/
		// alerts webhook/shares resolve 四族——鉴权前就有 bcrypt/DB/验签成本的面。
		// 未声明 trusted_proxies 的反代部署全站共享反代桶；正常机器流量远低于阈值。
		AnonIPRatePerMin *int `yaml:"anon_ip_rate_per_min"`
		// PIIValueMask 个人信息价值面脱敏（批次二百七十八，对标 octop-harness
		// PIIMiddleware）：logredact 凭据类值模式之外，补大陆手机号/18 位居民
		// 身份证的价值检测（四重校验防误伤），覆盖审计链、事件面（bq_event/SSE）
		// 与工单/告警外发文案。三态：nil=缺省开；显式 false=关（启动 WARN 显性化
		// ——关闭仅豁免 PII 价值面，logredact 凭据模式与审计键名脱敏不受影响）。
		// env BQ_PII_VALUE_MASK。
		PIIValueMask *bool `yaml:"pii_value_mask"`
		// AllowExampleSecrets 允许沿用仓库内的示例密钥（2026-10-23 安全评测）。
		//
		// 缺省**拒启**（cluster 模式）：示例密钥公开 = 任何拿到仓库的人可自签 admin
		// token / 伪造告警，而角色对账对「查无此人」是 fail-open（角色照 JWT claim 走）
		// ⇒ 一旦密钥公开即完全接管。
		//
		// 只有本地联调/e2e 形态才需要它（standalone 模式本就只告警，不阻断）。
		// 显式开这个开关 = 明知故犯。
		// env BQ_ALLOW_EXAMPLE_SECRETS。
		AllowExampleSecrets bool `yaml:"allow_example_secrets"`
	} `yaml:"security"`
}

// ExampleSecretLeaks 检出配置里沿用的**仓库示例密钥**（公开在仓内 ⇒ 等于无密钥）。
//
// 返回人类可读的条目列表（空=干净）。检测口径与 run.go 的旧告警同源，收进配置包：
// 判定属于「配置事实」，不该散在装配层。
func (c *Config) ExampleSecretLeaks() []string {
	var out []string
	if c.Approval.Secret == "bianque-cluster-secret" {
		out = append(out, "approval.secret 使用仓库示例值（可伪造审批签名）")
	}
	if strings.HasPrefix(c.Auth.JWTSecret, "e2e-only-") {
		out = append(out, "auth.jwt_secret 使用仓库 e2e 示例值（可自签 admin token）")
	}
	if c.Alert.WebhookToken == "e2e-local-alert-token" {
		out = append(out, "alert.webhook_token 使用仓库示例值（可伪造告警触发诊断链）")
	}
	return out
}

// AuthEnabled 鉴权总闸（nil=缺省开，secure by default）。
// ApprovalMode 会话缺省执行策略模式（空 = confirm）。
//
// 单源：conf defaults 的就地填值也调本方法——缺省值只写一次。policyver 的授权
// 指纹与装配路径读同一处，避免「配置整形换一个授权版本」（方案 §9 红线）。
func (c *Config) ApprovalMode() string {
	if c.Approval.DefaultMode == "" {
		return "confirm"
	}
	return c.Approval.DefaultMode
}

// IntakeMode 入口准入档位（归一：未知值 → legacy）。
//
// 归一放在**方法里**而不是 defaults 里：defaults 只在 Load 路径跑，而测试/工具
// 常直接构造 Config——两处各写一份归一，就会出现「同一个 yaml 在两条路径上是两档」。
func (c *Config) IntakeMode() string {
	switch c.Intake.Mode {
	case "observe", "enforce":
		return c.Intake.Mode
	}
	// 空与任何未知值都回 legacy：写错档位最安全的落点是「与接线前一致」，
	// 不是「收窄所有入口」（与 admission.validate 的 fail-closed 方向相反，理由见 intake.ParseMode）。
	return "legacy"
}

// FastTrackRiskCap 快速通道最高风险等级（0 = 缺省 1，即仅 LOW）。
//
// 与 ApprovalMode 同款单源考虑：defaults 填值与本方法共用这一处缺省。
func (c *Config) FastTrackRiskCap() int {
	if c.Approval.FastTrack.MaxRisk == 0 {
		return 1
	}
	return c.Approval.FastTrack.MaxRisk
}

func (c *Config) AuthEnabled() bool { return c.Auth.Enabled == nil || *c.Auth.Enabled }

// IsolationEnabled 会话隔离开关（nil=缺省开）。
func (c *Config) IsolationEnabled() bool { return c.Auth.Isolation == nil || *c.Auth.Isolation }

// AccessLogOn 行为日志开关（nil=缺省开）。
func (c *Config) AccessLogOn() bool { return c.AccessLog.Enable == nil || *c.AccessLog.Enable }

// AuditOn 管理操作审计开关（nil=缺省开；关闭仅豁免本地落库与外发，埋点调用本身
// nil-safe 零开销）。
func (c *Config) AuditOn() bool { return c.Audit.Enable == nil || *c.Audit.Enable }

// PIIValueMaskOn PII 价值面脱敏开关（nil=缺省开，secure by default）。
func (c *Config) PIIValueMaskOn() bool {
	return c.Security.PIIValueMask == nil || *c.Security.PIIValueMask
}

// LLMCallConcurrencyUnlimited 单模型并发闸是否处于「不限」态。
//
// 为什么要一个**有名字的概念**而不只是到处写 `== 0`：这条判定会被
// 启动显性化（WARN）、配置预检、文档与运维手册四处引用——
// 判定散在多处时，改一处忘另一处，文档与实际就会对不上
// （本仓已吃过「文档声称 vs 实现实际」的亏，见台账 §3.2）。
//
// 语义：`llm.call_concurrency` 未配（缺省 0）或显式设 0 ⇒ **不限**。
// 限流档本身是运维决策（取决于上游配额与本机扇出量），故**不擅自给缺省值**；
// 本函数只回答「是不是不限」，由调用方决定怎么显性化。
func (c *Config) LLMCallConcurrencyUnlimited() bool {
	return c.LLM.CallConcurrency <= 0
}

// LLMAuxHourlyCalls 蒸馏族辅助 LLM 调用每小时预算（nil=缺省 60；显式 0=不限，
// llm.NewAuxBudget 对 <=0 返回 nil 预算闸）。
func (c *Config) LLMAuxHourlyCalls() int {
	if c.LLM.AuxHourlyCalls == nil {
		return 60
	}
	return *c.LLM.AuxHourlyCalls
}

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
		return nil, ekiterrors.Wrapf(err, "读取配置 %s 失败", path)
	}

	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, ekiterrors.Wrapf(err, "解析配置 %s 失败", path)
	}
	applyEnvOverrides(cfg)
	expandMCPRefs(cfg)
	expandOTelHeaders(cfg)
	applyDefaults(cfg)
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	switch c.Mode {
	case "standalone", "cluster":
	default:
		return ekiterrors.Newf("mode 非法: %q（standalone|cluster）", c.Mode)
	}
	// 强制鉴权下的密钥要求：cluster 副本必须共享同一 jwt_secret（重启/漂移会话态
	// 一致性），缺了拒绝启动；standalone 缺密钥时 run.go 自动生成进程内随机密钥
	//（不可伪造方向，代价仅重启后登录态失效），不拦启动。
	if c.AuthEnabled() && c.Auth.JWTSecret == "" && c.Mode == "cluster" {
		return ekiterrors.New("cluster 模式下 auth.enabled=true 需要 auth.jwt_secret（全副本共享）")
	}
	switch c.Approval.DefaultMode {
	case "", "confirm", "auto", "plan", "full": // 空=confirm 缺省（applyDefaults 会补齐；手工构造配置直调 validate 也合法）
	default:
		return ekiterrors.Newf("approval.default_mode 非法: %q（confirm|auto|plan|full）", c.Approval.DefaultMode)
	}
	// 决策模型段（System One 协议）：模式非法 / 门槛越界 / 开了却没端点 ⇒ 拒启动。
	// 理由同「配置齐即激活须显性化」：mode=active 却没有 base_url 时若放行，
	// 运行期表现为「配了决策模型但路由一点没变」——静默假生效最难排。
	switch strings.ToLower(strings.TrimSpace(c.Decision.Mode)) {
	case "", DecisionModeOff, DecisionModeShadow, DecisionModeActive:
	default:
		return ekiterrors.Newf("decision.mode 非法: %q（off|shadow|active）", c.Decision.Mode)
	}
	if c.Decision.MinConfidence < 0 || c.Decision.MinConfidence > 1 {
		return ekiterrors.Newf("decision.min_confidence 非法: %v（0-1 闭区间）", c.Decision.MinConfidence)
	}
	if c.Decision.DecisionOn() && !c.Decision.DecisionConfigured() {
		return ekiterrors.Newf("decision.mode=%s 需要 decision.base_url（System One 端点，如 Laya 自托管 http://127.0.0.1:8000）", c.Decision.DecisionMode())
	}
	// 审计面（批次二百六十六）：负保留天数无意义（0=永保留是显式语义）；syslog
	// 网络词表锁死，配错拒启动而非运行期静默不发。
	if c.Audit.RetentionDays < 0 {
		return ekiterrors.Newf("audit.retention_days 非法: %d（0=永保留，>0=按天清扫）", c.Audit.RetentionDays)
	}
	switch c.Audit.Forward.SyslogNetwork {
	case "", "udp", "tcp":
	default:
		return ekiterrors.Newf("audit.forward.syslog_network 非法: %q（udp|tcp）", c.Audit.Forward.SyslogNetwork)
	}
	if c.Mode == "cluster" {
		if c.Storage.Mode != "postgres" {
			return ekiterrors.New("cluster 模式要求 storage.mode=postgres")
		}
		if c.Redis.Addr == "" {
			return ekiterrors.New("cluster 模式要求 redis.addr（timertask Redis 后端）")
		}
		if c.Approval.Secret == "" {
			return ekiterrors.New("cluster 模式要求 approval.secret（HMAC 跨副本共享）")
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
			return ekiterrors.Newf("cluster 模式要求显式注入 %s（凭证主密钥，全副本必须一致）", keyEnv)
		}
	}
	switch c.Storage.Mode {
	case "sqlite":
	case "postgres":
		if c.Storage.Postgres.DSN == "" {
			return ekiterrors.New("storage.mode=postgres 需要 storage.postgres.dsn")
		}
	default:
		return ekiterrors.Newf("storage.mode 非法: %q（sqlite|postgres）", c.Storage.Mode)
	}
	// 连接池校验（2026-10-20）：0=不限，生产禁用——缺省不限就是「打满 PG
	// max_connections → 全站 too many clients」的首日事故源。负值是书写错误。
	// 另：空闲连接数不得 ≥ 上限（否则空闲连接白占 PG 槽位，等于变相放宽）。
	if c.Storage.Pool.MaxOpenConns != nil && *c.Storage.Pool.MaxOpenConns <= 0 {
		return ekiterrors.Newf("storage.pool.max_open_conns 非法: %d（须 > 0；0=不限连接数，生产禁用——会打满 PG max_connections）",
			*c.Storage.Pool.MaxOpenConns)
	}
	if c.Storage.Pool.MaxIdleConns != nil && *c.Storage.Pool.MaxIdleConns < 0 {
		return ekiterrors.Newf("storage.pool.max_idle_conns 非法: %d（须 ≥ 0）", *c.Storage.Pool.MaxIdleConns)
	}
	if c.Storage.Pool.MaxIdleConns != nil && c.Storage.Pool.MaxOpenConns != nil &&
		*c.Storage.Pool.MaxIdleConns > *c.Storage.Pool.MaxOpenConns {
		return ekiterrors.Newf("storage.pool.max_idle_conns(%d) 不得 > max_open_conns(%d)（空闲连接白占数据库槽位）",
			*c.Storage.Pool.MaxIdleConns, *c.Storage.Pool.MaxOpenConns)
	}
	if c.Storage.Pool.ConnMaxLifetime < 0 {
		return ekiterrors.Newf("storage.pool.conn_max_lifetime 非法: %v（须 > 0）", c.Storage.Pool.ConnMaxLifetime)
	}
	// 定期评测（批次一百八十八 R6c）：enabled 时目标案例集必填、间隔须为正（applyDefaults
	// 已补 24h 缺省——显式配 0/负是书写错误，拒载不静默）。
	if c.EvalAuto.Enabled {
		if c.EvalAuto.SetID == 0 {
			return ekiterrors.New("eval_auto.enabled=true 需要 eval_auto.set_id（目标案例集 id）")
		}
		if c.EvalAuto.Interval <= 0 {
			return ekiterrors.Newf("eval_auto.interval 非法: %v（须为正时长）", c.EvalAuto.Interval)
		}
	}
	switch c.OTel.Protocol {
	case "", "grpc", "http":
	default:
		return ekiterrors.Newf("otel.protocol 非法: %q（grpc|http）", c.OTel.Protocol)
	}
	return nil
}

// IsFlywheel 知识飞轮缺省启用（config Knowledge.Flywheel 未显式 false 时）。
func (c *Config) IsFlywheel() bool { return c.Knowledge.Flywheel == nil || *c.Knowledge.Flywheel }

// KnowledgeReviewRequired 该专家/链 slug 的飞轮归档是否必须走审核流（M5-D）。
func (c *Config) KnowledgeReviewRequired(slug string) bool {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return false
	}
	for _, x := range c.Knowledge.ReviewExperts {
		if strings.TrimSpace(x) == slug {
			return true
		}
	}
	return false
}

// AttachmentsOn 附件面总闸（批次八十三；nil=缺省开）。
func (c *Config) AttachmentsOn() bool { return c.Attachments.Enabled == nil || *c.Attachments.Enabled }
