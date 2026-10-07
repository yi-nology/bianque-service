// SettingsSvc 设置页服务（spec 2026-09-20-console-settings-page）：LLM 服务配置的
// 读/写/探测 + 模型链热换装。
//
// 语义：文件配置（etc llm 段）为基座，DB 覆盖层（bq_setting）按字段覆盖——空值=回落
// 文件基座。API Key 特殊：环境变量（api_key_env 指向）优先，未设时回落 DB 密封值
// （credentials.MasterKey 密文，不落明文）。保存成功即重建模型链并原子换装（llm.ModelRouter.
// Replace），进行中的调用跑旧链、新调用即刻走新配置；重启同样生效（启动装配前合并）。
package service

import (
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// bq_setting 键名。
const (
	settingKeyOverrides  = "llm.overrides"        // 文件配置覆盖（JSON，旧单模型通道；作档案缺失时的种子）
	settingKeyAPIKey     = "llm.api_key"          // API Key 密封密文（旧单模型通道）
	settingKeyGovernance = "governance.overrides" // 治理/通知覆盖（JSON）
	settingKeyProfiles   = "llm.profiles"         // 多模型档案+角色分配（JSON）
	settingKeyPricing    = "llm.pricing"          // 定价覆盖（JSON map[模型名]单价）
	// settingKeyModelPolicy 角色模型策略（批次八十七）：role→允许档案集（JSON）——
	// 换装守门（UpdateLLM 入口拒绝越权分配），空集/缺省=该角色不限。
	settingKeyModelPolicy = "llm.model_policy"
	profileKeyPrefix      = "llm.profile_key." // 档案 API Key 密封行前缀（+档案名）
)

// llmOverrides 覆盖层字段：指针三态——nil=未覆盖（用文件基座）；0 值语义由字段注释定。
type llmOverrides struct {
	BaseURL         *string `json:"base_url,omitempty"`
	APIKeyEnv       *string `json:"api_key_env,omitempty"`
	Model           *string `json:"model,omitempty"`
	StrongModel     *string `json:"strong_model,omitempty"`
	FallbackModel   *string `json:"fallback_model,omitempty"`
	TimeoutSeconds  *int    `json:"timeout_seconds,omitempty"`
	ContextTokens   *int    `json:"context_tokens,omitempty"`
	MaxOutputTokens *int    `json:"max_output_tokens,omitempty"`
}

// apply 把覆盖层合并到文件基座（nil 字段保持基座值；空串/0 覆盖=显式回落基座）。
func (o *llmOverrides) apply(base conf.LLMConfig) conf.LLMConfig {
	out := base
	if o.BaseURL != nil {
		out.BaseURL = *o.BaseURL
	}
	if o.APIKeyEnv != nil {
		out.APIKeyEnv = *o.APIKeyEnv
	}
	if o.Model != nil {
		out.Model = *o.Model
	}
	if o.StrongModel != nil {
		out.StrongModel = *o.StrongModel
	}
	if o.FallbackModel != nil {
		out.FallbackModel = *o.FallbackModel
	}
	if o.TimeoutSeconds != nil {
		out.Timeout = conf.Duration(time.Duration(*o.TimeoutSeconds) * time.Second)
	}
	if o.ContextTokens != nil {
		out.ContextTokens = *o.ContextTokens
	}
	if o.MaxOutputTokens != nil {
		out.MaxOutputTokens = *o.MaxOutputTokens
	}
	return out
}

// LLMProbe 单次探测结论（不经 mock 桩，直打目标端点）。
type LLMProbe struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Reply     string `json:"reply,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SettingsSvc 设置页服务。
type SettingsSvc struct {
	db  *gorm.DB
	cfg *conf.Config
	key *credentials.MasterKey

	mu     sync.Mutex       // 串行化「保存→重建→换装」，防并发保存交错换装
	router *llm.ModelRouter // AttachRouter 启动期注入；nil 前只读不换装

	approvals  *ApprovalSvc                 // 治理组执行侧（AttachGovernance 注入）
	sched      ChainGovernanceApplier       // 诊断链/合议开关
	notifier   *Notifier                    // IM 推送端点
	intentSwap func(*llm.ModelRouter) error // 意图链热跟随（AttachIntentChain 注入；先建后换原子序）

	applyPricing  func(map[string]ModelPrice)       // 定价热更（run.go 闭包转 scheduler 类型）
	applyTimeouts func(session, step time.Duration) // 编排超时热更（run.go 闭包）
	applyRouting  func(GovSettings)                 // 语义路由/公开检索热更（AttachRoutingControls 注入；run.go 闭包转具体类型）
}

// ModelPrice 单模型定价（USD / 1M tokens，键=模型名精确匹配）。
type ModelPrice struct {
	InputPerM  float64 `json:"input_per_m"`
	OutputPerM float64 `json:"output_per_m"`
}

// AttachRuntimeAppliers 注入定价/超时的执行侧转换闭包（run.go：service 中立类型 →
// scheduler 具体类型，避免 service→engine 依赖）。
func (s *SettingsSvc) AttachRuntimeAppliers(
	pricing func(map[string]ModelPrice),
	timeouts func(session, step time.Duration),
) {
	s.applyPricing, s.applyTimeouts = pricing, timeouts
}

// AttachRoutingControls 注入语义路由/公开检索的执行侧闭包（批次二百；run.go：service
// 中立类型 → scheduler/search 具体类型，避免 service→engine 依赖）。applyGov 每次全量
// 推送（含 boot 重放与 reload 重放）——语义面重建含批量向量化，成本可接受（低频管理动作）。
func (s *SettingsSvc) AttachRoutingControls(
	semantic func(enabled bool, minScore float64),
	websearch func(baseURL string, topK int),
) {
	s.applyRouting = func(g GovSettings) {
		if semantic != nil {
			semantic(g.SemanticEnabled, g.SemanticMinScore)
		}
		if websearch != nil {
			websearch(g.WebsearchBaseURL, g.WebsearchTopK)
		}
	}
}

// NewSettingsSvc 构造（run.go 启动期：db/cfg/credKey 就绪后、模型链装配前）。
func NewSettingsSvc(db *gorm.DB, cfg *conf.Config, key *credentials.MasterKey) *SettingsSvc {
	return &SettingsSvc{db: db, cfg: cfg, key: key}
}

// AttachRouter 注入启动装配好的模型路由器（保存后的热换装落到它身上）。
func (s *SettingsSvc) AttachRouter(r *llm.ModelRouter) { s.router = r }

// AttachIntentChain 挂意图链热跟随：模型换装时以新路由器重建意图 LLM 面
// （mock=回落确定性模式）。在模型链 Replace 之前调用——失败则整体报错不换装（原子序）。
func (s *SettingsSvc) AttachIntentChain(swap func(r *llm.ModelRouter) error) { s.intentSwap = swap }
