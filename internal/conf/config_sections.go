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

// defaultOTelContentMaxChars trace 正文缺省上限（rune）。
//
// 4000 的取舍：一次 ReAct 轮次的 system+history 常远超此值，但 trace 的用途是
// 「看清这一轮问了什么/答了什么」而不是完整回放（完整回放看事件面/bq_event）。
// 截断点必须留痕（截断事实可见），并可用 otel.content_max_chars 调大。
const defaultOTelContentMaxChars = 4000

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
	// Metrics 是否导出 OTLP Metrics（含 Go runtime 指标）——**缺省关**。
	//
	// ⭐ 缺省关的理由（批次四百六十二实弹）：OTel collector 只为**配了管线的 signal**
	// 注册 gRPC service；collector 只配了 traces 管线时，它对 MetricsService 回
	// `Unimplemented: unknown service ...MetricsService`，而周期读取器**每 15s 推一次**
	// ⇒ 表现为「服务一切正常，但日志每 15s 一条导出失败」。且此时这些指标**本来就无处
	// 可去**（collector 会丢弃）⇒ 推送是纯空转。
	//
	// ⇒ 开启的前提是**运维已在 collector 配好 metrics 管线**（打开权在管理员，
	// 同 console.terminal.enabled 的「缺省硬关」纪律）。
	//
	// ⚠️ 仅作用于 protocol=grpc（缺省）分支：本仓的 http 分支只装 trace 导出器，
	// 从来不导出 metrics ⇒ 该键在 http 形态下无效果。
	Metrics bool `yaml:"metrics"`
	// CaptureContent 是否把 LLM prompt/completion 与工具参数/结果正文写进 trace
	// （批次五百九十三 Langfuse 接入）——**指针三态，缺省 false（只记元数据）**。
	//
	// ⭐ 缺省关的理由：trace store（Langfuse/collector）是**新增的永久留存面**，
	// 与事件面/审计链同级；本仓对永久留存面的纪律是「先显式开启再采集」
	// （同 console.terminal.enabled / plugin mcp 缺省硬关）。开启后正文先过
	// logredact（值模式）→ pii（PII 面）再截断（otel.content_max_chars），
	// 且启动期 WARN 显性化（「配置齐即激活须显性化」）。
	//
	// 关时仍写 *_len（rune 计数）与全部元数据（模型/token/耗时/finish_reason）——
	// 「关」是**不写正文**，不是不观测。
	CaptureContent *bool `yaml:"capture_content"`
	// ContentMaxChars 单条正文抓取上限（rune；缺省 4000，≤0 按缺省）。
	// 超限截断并在尾部留痕（…[truncated N chars]）——截断事实必须可见，不静默丢尾。
	ContentMaxChars int `yaml:"content_max_chars"`
}

// OTelInsecureOn 明文导出开关（nil=true）。
func (o OTelConfig) OTelInsecureOn() bool { return o.Insecure == nil || *o.Insecure }

// CaptureContentOn 正文采集开关（nil=缺省关；显式 true 才采集）。
//
// 缺省关的完整理由见字段注释：trace store 是新增永久留存面，显式开启才采集。
func (o OTelConfig) CaptureContentOn() bool { return o.CaptureContent != nil && *o.CaptureContent }

// ContentCapChars 单条正文上限（≤0 回落缺省 4000）。
func (o OTelConfig) ContentCapChars() int {
	if o.ContentMaxChars <= 0 {
		return defaultOTelContentMaxChars
	}
	return o.ContentMaxChars
}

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

// 决策面生效模式（三态，缺省 off）。
const (
	// DecisionModeOff 不调用决策模型（缺省）。决策面是**行为面变更**（意图路由），
	// 缺省不动既有链路——「配置齐即激活」纪律在这里表现为显式模式开关。
	DecisionModeOff = "off"
	// DecisionModeShadow 影子模式：照常调用决策模型，但**只记不采**（结果进指标与
	// 留痕，不参与路由）。用于上线前测一致率与延迟——行为面零变更。
	DecisionModeShadow = "shadow"
	// DecisionModeActive 生效模式：决策模型达门槛即采纳，未达门槛/不可用一律回落
	// 原有 LLM 面（fail-open：决策模型不得阻断主链）。
	DecisionModeActive = "active"
)

// DecisionConfig 决策模型配置（System One 协议）。
//
// 协议单源：TypeSafe 托管的 Jev 与自托管的 Laya（pip install "laya[serve]"，
// 默认 :8000）**同协议同载荷**——Laya 官方明言「answer payload is already
// schema-identical to what Jev returns」。故本段只配端点，换端点即换模型：
//
//	Jev 托管     base_url=https://<host>          api_key_env=BQ_DECISION_API_KEY
//	Laya 自托管  base_url=http://127.0.0.1:8000   api_key_env=（可空，未开 key 时）
//
// 密钥不落配置文件（与 llm 段同纪律）：api_key_env 写**环境变量名**，值经环境注入。
type DecisionConfig struct {
	// BaseURL 端点根地址（不含 /v1/systemone）。空=决策面未配置。
	BaseURL string `yaml:"base_url"`
	// APIKeyEnv 密钥所在环境变量名（空=无密钥；Laya 自托管未开 LAYA_API_KEY 时合法）。
	APIKeyEnv string `yaml:"api_key_env"`
	// Model 默认模型/检查点名（空=服务端自选；Laya 侧可给 english/multilingual/typed-decisions）。
	Model string `yaml:"model"`
	// Timeout 单次请求超时（0=默认 10s）。
	Timeout Duration `yaml:"timeout"`
	// MinConfidence 采纳门槛（0-1 闭区间）。低于门槛不采纳该次决策结果。
	// **0=未配置**（装配时用缺省 0.5，勿当「门槛为零」）。
	//
	// 口径说明（**不是 p_top**）：门槛比的是 Jev 口径的「分布集中度」——选择题按
	// (N·p_top−1)/(N−1) 折算，**候选数 N 越多，同一 p_top 折出的置信度越低**
	// （意图路由面 N≈数十个专家 ⇒ 0.6 门槛约需 p_top≈0.66）。调门槛前先看这个。
	MinConfidence float64 `yaml:"min_confidence"`
	// Mode 生效模式：off（缺省）| shadow | active。
	Mode string `yaml:"mode"`
}

// DecisionMode 归一后的生效模式（未配/非法 ⇒ off；**非法值不静默放行**——
// 拼错的模式名等同"配了但不生效"，落 off 并由 boot WARN 显性化）。
func (d DecisionConfig) DecisionMode() string {
	switch strings.ToLower(strings.TrimSpace(d.Mode)) {
	case DecisionModeShadow:
		return DecisionModeShadow
	case DecisionModeActive:
		return DecisionModeActive
	default:
		return DecisionModeOff
	}
}

// DecisionOn 是否会发起决策模型调用（off=false ⇒ 链路上完全不碰决策面）。
func (d DecisionConfig) DecisionOn() bool { return d.DecisionMode() != DecisionModeOff }

// DecisionShadow 是否影子模式（调用但不采纳）。
func (d DecisionConfig) DecisionShadow() bool { return d.DecisionMode() == DecisionModeShadow }

// DecisionConfigured 端点是否已配（未配时即便 mode=active 也无对象可调——
// 装配面据此 WARN，不静默假装生效）。
func (d DecisionConfig) DecisionConfigured() bool { return strings.TrimSpace(d.BaseURL) != "" }

// DecisionAPIKeyEnv 密钥环境变量名（缺省 BQ_DECISION_API_KEY）。
func (d DecisionConfig) DecisionAPIKeyEnv() string {
	if v := strings.TrimSpace(d.APIKeyEnv); v != "" {
		return v
	}
	return "BQ_DECISION_API_KEY"
}

// GuardOn 身份守卫开关（nil=缺省开；yaml 显式 false 才关——applyDefaults 不强写）。
func (c Config) GuardOn() bool { return c.IdentityGuard.Enable == nil || *c.IdentityGuard.Enable }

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
