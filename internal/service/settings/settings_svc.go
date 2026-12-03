// SettingsSvc 设置页服务（spec 2026-09-20-console-settings-page）：LLM 服务配置的
// 读/写/探测 + 模型链热换装。
//
// 语义：文件配置（etc llm 段）为基座，DB 覆盖层（bq_setting）按字段覆盖——空值=回落
// 文件基座。API Key 特殊：环境变量（api_key_env 指向）优先，未设时回落 DB 密封值
// （credentials.MasterKey 密文，不落明文）——env 已设置时提交新明文密钥会被写面拒绝
// （静默遮蔽根治，批次三百二十二 checkEnvKeyShadow），生效来源经视图 api_key_source
// 显性化。保存成功即重建模型链并原子换装（llm.ModelRouter.
// Replace），进行中的调用跑旧链、新调用即刻走新配置；重启同样生效（启动装配前合并）。
package settings

import (
	"context"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// bq_setting 键名。
const (
	settingKeyGovernance = "governance.overrides" // 治理/通知覆盖（JSON）
	settingKeyProfiles   = "llm.profiles"         // 多模型档案+角色分配（JSON）
	settingKeyPricing    = "llm.pricing"          // 定价覆盖（JSON map[模型名]单价）
	// settingKeyModelPolicy 角色模型策略（批次八十七）：role→允许档案集（JSON）——
	// 换装守门（UpdateLLM 入口拒绝越权分配），空集/缺省=该角色不限。
	settingKeyModelPolicy = "llm.model_policy"
	profileKeyPrefix      = "llm.profile_key." // 档案 API Key 密封行前缀（+档案名）
)

// LLMProbe 单次探测结论（不经 mock 桩，直打目标端点）。
type LLMProbe struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Reply     string `json:"reply,omitempty"`
	Error     string `json:"error,omitempty"`
	// KeySource 本次探测所用密钥来源（批次三百二十二）：submitted=请求显式带的
	// 输入框明文（未保存的新钥匙）；env/sealed/none=回落的当前生效钥匙——前端
	// 标注「测的是哪把」，消除测试面与生效面割裂。
	KeySource string `json:"key_source,omitempty"`
}

// SettingsSvc 设置页服务。
type SettingsSvc struct {
	db  *gorm.DB
	cfg *conf.Config
	key *credentials.MasterKey

	mu     sync.Mutex       // 串行化「保存→重建→换装」，防并发保存交错换装
	router *llm.ModelRouter // AttachRouter 启动期注入；nil 前只读不换装

	approvals  *approval.ApprovalSvc        // 治理组执行侧（AttachGovernance 注入）
	sched      ChainGovernanceApplier       // 诊断链/合议开关
	notifier   *common.Notifier             // IM 推送端点
	sessions   HumanConfirmApplier          // 审批分离·策略面钳制（AttachApprovalSeparation 注入；装配晚于治理主接线）
	intentSwap func(*llm.ModelRouter) error // 意图链热跟随（AttachIntentChain 注入；先建后换原子序）

	applyPricing  func(map[string]ModelPrice)       // 定价热更（run.go 闭包转 scheduler 类型）
	applyTimeouts func(session, step time.Duration) // 编排超时热更（run.go 闭包）
	applyRouting  func(GovSettings)                 // 语义路由/公开检索热更（AttachRoutingControls 注入；run.go 闭包转具体类型）

	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=留痕降级 no-op）。
	audit *audit.AuditSvc
}

// SetAudit 注入审计面（run.go 装配）。设置写面（治理/LLM/模型策略）此前零留痕，
// 是审计埋点第一大户。
func (s *SettingsSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// ModelPrice 单模型定价（USD / 1M tokens，键=模型名精确匹配）。
type ModelPrice struct {
	InputPerM  float64 `json:"input_per_m"`
	OutputPerM float64 `json:"output_per_m"`
}

// AttachRuntimeAppliers 注入定价/超时的执行侧转换闭包（run.go：service 中立类型 →
// scheduler 具体类型，避免 service→engine 依赖），并**立即重放**当前生效的 DB 覆盖层。
//
// # 为什么必须在这里重放（实弹缺陷，2026-10-20）
//
// DB 覆盖层（llm.pricing 定价 / 编排与环节超时）**落库不随进程重启消失**，而执行侧
// 在 boot 时只拿到**文件基座**（run.go 的 buildPricing(cfg) 与 scheduler.Deps）。此前：
//
//   - **定价覆盖**：只在「保存」那一刻热更一次（settings_llm.go 的 applyPricing），
//     **重启即静默回落文件基座** → 成本恒 0 且无任何痕迹（运维看到的是「成本是空的」，
//     而不是「定价没生效」）；
//   - **超时覆盖**：更隐蔽——boot 序里 ApplyGovernance 早于 AttachRuntimeAppliers 执行，
//     applyGov 推超时时闭包尚未装上 → 直接被跳过（同样只在保存时生效）。
//
// 两者同族：CHANGELOG「reload 治理覆盖回落（通用潜伏缺口）」修的是**执行侧重建**后的
// 重放，而**进程重启**这条路径上的重放从来就没有——覆盖面漏了一半。
//
// # 为什么把重放绑在「装闭包」而不是「推治理」上
//
// 重放绑在**装配点**，则**调用顺序不再重要**（先 ApplyGovernance 或先
// AttachRuntimeAppliers，结果一致）。这类「顺序一换就静默失效」的缺口不靠调用方
// 自觉——本次实弹正是 boot 序与直觉不一致导致的（先推后装=推了个空）。
func (s *SettingsSvc) AttachRuntimeAppliers(
	ctx context.Context,
	pricing func(map[string]ModelPrice),
	timeouts func(session, step time.Duration),
) {
	s.applyPricing, s.applyTimeouts = pricing, timeouts
	s.replayRuntimeOverrides(ctx)
}

// replayRuntimeOverrides 把 DB 覆盖层当前生效值推给执行侧（boot / reload 通用）。
//
// 软失败：覆盖层读不出来时沿用执行侧既有值（文件基座），**不阻断启动**——覆盖层
// 读失败与「没有覆盖」在效果上相同（都用基座），但前者要留痕。
func (s *SettingsSvc) replayRuntimeOverrides(ctx context.Context) {
	if s.applyPricing != nil {
		if pm, _, err := s.resolvePricing(ctx); err == nil {
			s.applyPricing(pm)
		}
	}
	if s.applyTimeouts != nil {
		if g, err := s.resolveGov(ctx); err == nil {
			s.applyTimeouts(g.sessionTimeout, g.stepTimeout)
		}
	}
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
