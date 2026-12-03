// 敏感项环境变量覆盖（自 config.go 拆出）：优先级高于 yaml——etc/*.yaml 里的密钥值
// 只作为兜底，生产经环境变量注入真实值。
package conf

import (
	"os"
	"strconv"
	"strings"
	"time"
)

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
	// 注册面关闭闸（批次一百六十二）：互联网可达部署的 kill switch。
	if v := os.Getenv("BQ_AUTH_REGISTER_DISABLED"); v == "1" || strings.EqualFold(v, "true") {
		c.Auth.RegisterDisabled = true
	}
	// 记忆先读路由提示面总闸 env 侧闸（批次一百六十一追加；yaml intent.memory_hint.enabled
	// 的环境变量形态——容器部署免挂载配置即可开闸/沙盘 e2e 免另造配置文件）：仅支持
	// 显式开，不支持 env 关（yaml 显式 true+env 关的场景用配置文件表达）。
	if v := os.Getenv("BQ_INTENT_MEMORY_HINT"); v == "1" || strings.EqualFold(v, "true") {
		c.Intent.MemoryHint.Enabled = true
	}
	// /metrics 抓取令牌（批次一百六十二）：设置后匿名抓取 401。
	if v := os.Getenv("BQ_METRICS_TOKEN"); v != "" {
		c.Security.MetricsToken = v
	}
	// PII 价值面脱敏三态覆盖（批次二百七十八）：缺省开；容器部署可用 env 显式关
	//（0/false——关闭时启动 WARN 显性化）。与「仅支持显式开」的布尔族不同：本项
	// 缺省即开，env 的净语义是 kill-switch，故双向解析。
	if v := os.Getenv("BQ_PII_VALUE_MASK"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Security.PIIValueMask = &b
		}
	}
	// 入口准入档位（批次五百二十五）：容器部署免挂载配置即可把 observe/enforce 开起来。
	// 仅识别 observe/enforce；其余值一律 legacy（见 Config.IntakeMode）。
	if v := os.Getenv("BQ_INTAKE_MODE"); v != "" {
		c.Intake.Mode = v
	}
	// 审计 SIEM 外发三键（批次二百六十六）：容器部署免挂载配置即可接外发面。
	if v := os.Getenv("BQ_AUDIT_WEBHOOK_URL"); v != "" {
		c.Audit.Forward.WebhookURL = v
	}
	if v := os.Getenv("BQ_AUDIT_WEBHOOK_SECRET"); v != "" {
		c.Audit.Forward.WebhookSecret = v
	}
	if v := os.Getenv("BQ_AUDIT_SYSLOG_ADDR"); v != "" {
		c.Audit.Forward.SyslogAddr = v
	}
	// 主密钥 KMS 命令（批次二百七十六）：容器部署免挂配置即可对接 Vault/云 KMS。
	if v := os.Getenv("BQ_CREDENTIAL_KEY_COMMAND"); v != "" {
		c.Credentials.KeyCommand = v
	}
	// 示例密钥豁免（安全评测纪律）：鉴权开启时沿用仓库示例 alert token 会拒启动；
	// 容器部署免改配置文件即可显式放行（等值 security.allow_example_secrets: true）。
	if v := os.Getenv("BQ_ALLOW_EXAMPLE_SECRETS"); v != "" {
		c.Security.AllowExampleSecrets = v == "1" || strings.EqualFold(v, "true")
	}
	if v := os.Getenv("BQ_ANON_QUOTA"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			c.Auth.AnonQuota.DailyQuestions = &n
		}
	}
	// 蒸馏族辅助 LLM 调用每小时预算（批次二百八十三）：0=不限（kill-switch）。
	if v := os.Getenv("BQ_LLM_AUX_HOURLY_CALLS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			c.LLM.AuxHourlyCalls = &n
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
	// 决策模型段（System One 协议：Jev 托管 / Laya 自托管同端点语义）。
	// 密钥**不**走这里——密钥只经 api_key_env 指向的环境变量注入（与 llm 段同纪律）。
	if v := os.Getenv("BQ_DECISION_BASE_URL"); v != "" {
		c.Decision.BaseURL = v
	}
	if v := os.Getenv("BQ_DECISION_MODEL"); v != "" {
		c.Decision.Model = v
	}
	if v := os.Getenv("BQ_DECISION_MODE"); v != "" {
		c.Decision.Mode = v
	}
	if v := os.Getenv("BQ_DECISION_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.Decision.Timeout = Duration(d)
		}
	}
	if v := os.Getenv("BQ_DECISION_MIN_CONFIDENCE"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 1 {
			c.Decision.MinConfidence = f
		}
	}
	if v := os.Getenv("BQ_CHAIN_ALLOW_EXECUTE"); v == "1" || strings.EqualFold(v, "true") {
		c.Chain.AllowExecute = true // 链内 execute 节点总闸（缺省关；e2e 正路径用）
	}
	if v := os.Getenv("BQ_REQUEST_SNAPSHOT"); v == "1" || strings.EqualFold(v, "true") {
		c.Scheduler.RequestSnapshot = true // 模型可见请求存档（批次二百八十六，缺省关；评测/取证部署与 e2e 沙盘用）
	}
	if v := os.Getenv("BQ_CONTEXT_WINDOW_TOKENS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Scheduler.ContextWindowTokens = n // 请求压力计窗口口径（批次二百八十七；负=压力面关，e2e 沙盘调档用）
		}
	}
	if v := os.Getenv("BQ_DRAIN_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.Scheduler.DrainTimeout = Duration(d) // 轮次排水预算（批次二百九十四；负=关，e2e A107 调档用）
		}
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
	// OpenAI 兼容 chat 形态（批次二百八十二）：缺省硬关的显式开启面（mcpserver 同款）。
	if os.Getenv("BQ_OPENAI_COMPAT_ENABLED") == "1" || strings.EqualFold(os.Getenv("BQ_OPENAI_COMPAT_ENABLED"), "true") {
		c.OpenAICompat.Enabled = true
	}
	if v := os.Getenv("BQ_OPENAI_COMPAT_TOKEN"); v != "" {
		c.OpenAICompat.Token = v
	}
	if v := os.Getenv("BQ_OPENAI_COMPAT_ADDR"); v != "" {
		c.OpenAICompat.Addr = v
	}
	// 外部接入面（批次四百四十九）：缺省硬关的显式开启面（mcpserver/openai 同款）。
	if os.Getenv("BQ_EXT_API_ENABLED") == "1" || strings.EqualFold(os.Getenv("BQ_EXT_API_ENABLED"), "true") {
		c.ExtAPI.Enabled = true
	}
	if v := os.Getenv("BQ_EXT_API_TOKEN"); v != "" {
		c.ExtAPI.Token = v
	}
	if v := os.Getenv("BQ_EXT_API_ADDR"); v != "" {
		c.ExtAPI.Addr = v
	}
	if v := os.Getenv("BQ_EXT_API_ALLOWED_ORIGINS"); v != "" {
		c.ExtAPI.AllowedOrigins = splitOrigins(v)
	}
}

// splitOrigins 逗号分隔的来源列表（去空白、去空项）。
func splitOrigins(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
