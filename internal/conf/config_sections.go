// 杂项配置区段类型（自 config.go 拆出）：IM 推送/OTel/结论合议/告警链路由/IM 通道。
package conf

import (
	"log"
	"os"
	"strings"
)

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
	Endpoint    string  `yaml:"endpoint"`     // protocol=grpc（缺省）：host:port 如 collector:4317；protocol=http：完整 URL（Langfuse 形态 https://<lf>/api/public/otel/v1/traces）
	SampleRatio float64 `yaml:"sample_ratio"` // 默认 1.0
	// Insecure 指针三态：nil=缺省明文（内网 collector）；显式 false=collector 走 TLS。
	// 曾是 bool 且 applyDefaults 无条件强写 true——用户配 insecure: false 被静默改回明文。
	Insecure *bool `yaml:"insecure"`
	// Protocol 导出协议（批次一百八十八 R6b 观测出口）：grpc（缺省，存量语义）| http
	//（OTLP/HTTP protobuf——Langfuse/SaaS 类后端的通用入口）。http 形态 headers 才生效
	//（Langfuse Basic Auth：Authorization: Basic ${BQ_LF_BASIC}）。
	Protocol string `yaml:"protocol"`
	// Headers http 形态的导出请求头；值支持 $VAR/${VAR} 环境引用（expandOTelHeaders
	// 启动展开，空展开=剔除该头——密钥不落配置文件纪律，同 mcp headers）。
	Headers map[string]string `yaml:"headers"`
}

// OTelInsecureOn 明文导出开关（nil=true）。
func (o OTelConfig) OTelInsecureOn() bool { return o.Insecure == nil || *o.Insecure }

// EvalAutoConfig 定期在线评测（批次一百八十八 R6c，golden 趋势自动化）：interval 到点
// 对 set_id 案例集发起一轮真实 LLM 评测运行（逐案回放+路由自动判分，运行留痕 bq_eval_run
// 带时间戳=趋势数据源；StartRun 内 TryLock 单飞，上轮未完自动跳过不重叠）。
type EvalAutoConfig struct {
	Enabled bool `yaml:"enabled"` // 缺省关；开启即消耗真实额度——boot WARN 显性化（warnEvalAuto）
	// Interval 触发间隔；enabled 时缺省 24h，显式非正值在 validate 拒载。
	Interval Duration `yaml:"interval"`
	SetID    uint64   `yaml:"set_id"` // 目标案例集 id（admin 面 /api/v1/evals 创建；enabled 时必填）
}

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

// expandOTelHeaders OTel http 形态导出头引用展开（批次一百八十八 R6b）：值支持
// $VAR/${VAR} 环境引用，空展开=剔除该头并告警（Langfuse Basic Auth 等密钥不落配置
// 文件纪律，同 expandMCPRefs）。仅 http 形态语义有效，grpc 形态头不导出（展开仍执行，
// 保持「配置即所见」一致性）。
func expandOTelHeaders(c *Config) {
	for k, v := range c.OTel.Headers {
		if !strings.Contains(v, "$") {
			continue
		}
		ex := os.ExpandEnv(v)
		if ex == "" {
			log.Printf("[WARN] otel.headers[%s] 环境变量展开为空（env 未设置？），该头已剔除", k)
			delete(c.OTel.Headers, k)
			continue
		}
		c.OTel.Headers[k] = ex
	}
}
