// Package conf 提供 bianque 配置加载：-env 选择 etc/config-<env>.yaml。
package conf

import (
	"flag"
	"fmt"
	"os"
	"strconv"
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

	// Experts 领域包根目录（平台化，spec §3）：专家定义外置唯一事实源；缺失或为空时
	// 首次启动从内嵌 seed 模板自动落盘（只补缺不覆盖）。默认 ./experts（相对工作目录）。
	Experts struct {
		Dir string `yaml:"dir"`
	} `yaml:"experts"`

	// WebSearch P5 概念类兜底的公开资料检索（SearXNG 自建实例）。base_url 空=关闭：
	// 概念类问题走引导话术如实降级（不派发环节、不产生 LLM 调用）。
	WebSearch struct {
		BaseURL string   `yaml:"base_url"` // SearXNG 实例（如 http://127.0.0.1:8888；实例需开启 format=json）
		TopK    int      `yaml:"top_k"`    // 每次检索条数（默认 5）
		Timeout Duration `yaml:"timeout"`  // 单次检索超时（默认 10s）
	} `yaml:"websearch"`

	// Nacos 留空（ServiceName 为空）即不注册——standalone 零依赖的关键。
	Nacos nacos.Bootstrap `yaml:"nacos"`

	MCP struct {
		Servers     map[string]MCPServer `yaml:"servers"`
		ToolTimeout Duration             `yaml:"tool_timeout"` // 单次 MCP 工具调用超时（覆盖 agent 采集面；调度器真执行路径暂为固定 120s），缺省 2m
	} `yaml:"mcp"`

	// Credentials 凭证平面（spec 2026-09-11-credential-plane-design §12）：目前仅主密钥来源。
	Credentials struct {
		MasterKeyEnv string `yaml:"master_key_env"` // 缺省 BQ_CREDENTIAL_KEY（internal/credentials DefaultKeyEnv）；未配置时自动生成 data/credentials.key
	} `yaml:"credentials"`

	LLM struct {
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
		// Pricing 单模型定价（USD / 1M tokens，键=模型名精确匹配）：配了控制台才显示成本估算。
		// llm_usage 落库时计价并累加会话 cost_usd 列；未配价的调用成本记 0（不阻塞）。
		Pricing map[string]ModelPricing `yaml:"pricing"`
	} `yaml:"llm"`

	Approval struct {
		Timeout   Duration `yaml:"timeout"` // 审批超时（deny by default）；测试可配 30s
		Secret    string   `yaml:"secret"`  // 执行凭据 HMAC 密钥；cluster 必填（跨副本共享），standalone 空=启动随机
		FastTrack struct {
			Enabled bool     `yaml:"enabled"`  // 快速通道（WP-N2）：低风险短超时档；默认关（保持 Phase② 语义）
			Timeout Duration `yaml:"timeout"`  // 快速档超时（默认 5m）；超时仍 deny by default
			MaxRisk int      `yaml:"max_risk"` // 走快速档的最高风险等级（默认 1=仅 LOW）
		} `yaml:"fast_track"`
	} `yaml:"approval"`

	// Notify 审批 IM 推送（WP-N1）：url 空 = 不推送。channel 对应群机器人契约
	// （wecom|dingtalk|feishu|raw）；octopus 网关走 raw，模板渲染 Phase④ 接。
	Notify struct {
		URL     string `yaml:"url"`
		Channel string `yaml:"channel"`
		BaseURL string `yaml:"base_url"` // 控制台外网前缀，决策回链（<base_url>/console#approval=<id>）
	} `yaml:"notify"`

	Scheduler struct {
		MaxDepth int `yaml:"max_depth"` // 派发深度上限（对应 subagent_depth=5）
		// StepTimeout 单环节 LLM 运行上限（默认 15m；0 走默认）：ReAct 循环理论上限 =
		// MaxIterations×(LLM 超时+工具超时)，事件持续产生时恢复循环永不判死——环节级
		// 硬上限到点强制收敛为环节失败（降级占位），编排得以推进或收尾。
		StepTimeout Duration `yaml:"step_timeout"`
	} `yaml:"scheduler"`

	Auth struct {
		Enabled   bool     `yaml:"enabled"`    // true=API 强制 Bearer JWT
		JWTSecret string   `yaml:"jwt_secret"` // HS256 签名密钥（enabled 时必填）
		TokenTTL  Duration `yaml:"token_ttl"`  // 默认 12h
		User      string   `yaml:"user"`       // mint 默认用户
	} `yaml:"auth"`
}

// MCPServer 对应 agentkit mcp.ServerConfig 的装配输入。
type MCPServer struct {
	Enabled *bool    `yaml:"enabled"` // 缺省 true；本机未部署该 server 时置 false
	Command []string `yaml:"command"`
	CWD     string   `yaml:"cwd"`
	Env     []string `yaml:"env"`     // 纯名=透传进程 env，KEY=VALUE=字面注入
	Timeout Duration `yaml:"timeout"` // 建连 + Initialize 超时（调用超时统一走 mcp.tool_timeout）
	// Credentials 凭证引用（凭证平面）：条目 "type:*"（该类型全部 enabled 实例）或 "type:name"；
	// 缺省=不注入任何凭证（安全默认）。boot 时由 Stager 物化（spec §7）。
	Credentials []string `yaml:"credentials"`
	// URL HTTP（streamable）传输端点；与 command 二选一，都配/都空启动即败。
	URL string `yaml:"url"`
	// Headers HTTP 请求头（如 Authorization: Bearer ...），仅 url 模式生效；
	// 值支持 $VAR / ${VAR} 环境变量展开（空展开=丢弃该头并告警，头值不落日志）。
	Headers map[string]string `yaml:"headers"`
}

// IsEnabled 缺省启用。
func (m MCPServer) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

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
	applyDefaults(cfg)
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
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
func applyEnvOverrides(c *Config) {
	if v := os.Getenv("BQ_APPROVAL_SECRET"); v != "" {
		c.Approval.Secret = v
	}
	if v := os.Getenv("BQ_PG_DSN"); v != "" {
		c.Storage.Postgres.DSN = v
	}
	if v := os.Getenv("BQ_JWT_SECRET"); v != "" {
		c.Auth.JWTSecret = v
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
	if c.Notify.Channel == "" {
		c.Notify.Channel = "wecom"
	}
	if c.Scheduler.MaxDepth == 0 {
		c.Scheduler.MaxDepth = 5
	}
	if c.Scheduler.StepTimeout == 0 {
		c.Scheduler.StepTimeout = Duration(15 * time.Minute)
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
}

func (c *Config) validate() error {
	switch c.Mode {
	case "standalone", "cluster":
	default:
		return fmt.Errorf("mode 非法: %q（standalone|cluster）", c.Mode)
	}
	if c.Auth.Enabled && c.Auth.JWTSecret == "" {
		return fmt.Errorf("auth.enabled=true 需要 auth.jwt_secret")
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
