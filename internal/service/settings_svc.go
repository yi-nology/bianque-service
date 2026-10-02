// SettingsSvc 设置页服务（spec 2026-09-20-console-settings-page）：LLM 服务配置的
// 读/写/探测 + 模型链热换装。
//
// 语义：文件配置（etc llm 段）为基座，DB 覆盖层（bq_setting）按字段覆盖——空值=回落
// 文件基座。API Key 特殊：环境变量（api_key_env 指向）优先，未设时回落 DB 密封值
// （credentials.MasterKey 密文，不落明文）。保存成功即重建模型链并原子换装（llm.ModelRouter.
// Replace），进行中的调用跑旧链、新调用即刻走新配置；重启同样生效（启动装配前合并）。
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"

	einoschema "github.com/cloudwego/eino/schema"

	agentkitllm "git.enjoye.top/enjoydream/agentkit/llm"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/netguard"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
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

// NewSettingsSvc 构造（run.go 启动期：db/cfg/credKey 就绪后、模型链装配前）。
func NewSettingsSvc(db *gorm.DB, cfg *conf.Config, key *credentials.MasterKey) *SettingsSvc {
	return &SettingsSvc{db: db, cfg: cfg, key: key}
}

// AttachRouter 注入启动装配好的模型路由器（保存后的热换装落到它身上）。
func (s *SettingsSvc) AttachRouter(r *llm.ModelRouter) { s.router = r }

// AttachIntentChain 挂意图链热跟随：模型换装时以新路由器重建意图 LLM 面
// （mock=回落确定性模式）。在模型链 Replace 之前调用——失败则整体报错不换装（原子序）。
func (s *SettingsSvc) AttachIntentChain(swap func(r *llm.ModelRouter) error) { s.intentSwap = swap }

// ModelProfile 多模型档案（角色分档的载体）：Name 即 ID（不可改名，删除档案即摘除其密封密钥）。
type ModelProfile struct {
	Name            string `json:"name"`
	BaseURL         string `json:"base_url"`
	APIKeyEnv       string `json:"api_key_env"`
	Model           string `json:"model"`
	FallbackModel   string `json:"fallback_model"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	ContextTokens   int    `json:"context_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
}

// LLMRoles 角色分配：三个角色各自指向一个档案名（空串=该角色回落缺省链）。
// fast=切片/快链（意图分诊/日常问答/聚合）；deep=深度思考（强链前缀 agent）；
// judge=结论合议裁决（workflow/verdict-judge）。
type LLMRoles struct {
	Fast  string `json:"fast"`
	Deep  string `json:"deep"`
	Judge string `json:"judge"`
}

// storedLLMProfiles bq_setting 落库形态（Key 不入库，另存密封行）。
type storedLLMProfiles struct {
	Profiles []ModelProfile `json:"profiles"`
	Roles    LLMRoles       `json:"roles"`
}

// ProfileView 档案视图（密钥只出 set/掩码）。
type ProfileView struct {
	Name            string `json:"name"`
	BaseURL         string `json:"base_url"`
	APIKeyEnv       string `json:"api_key_env"`
	Model           string `json:"model"`
	FallbackModel   string `json:"fallback_model"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	ContextTokens   int    `json:"context_tokens"`
	MaxOutputTokens int    `json:"max_output_tokens"`
	APIKeySet       bool   `json:"api_key_set"`
	APIKeyMasked    string `json:"api_key_masked"`
}

// LLMSettings 设置页 LLM 视图：多档案 + 角色分配。
type LLMSettings struct {
	Profiles   []ProfileView         `json:"profiles"`
	Roles      LLMRoles              `json:"roles"`
	Pricing    map[string]ModelPrice `json:"pricing"` // 生效定价=文件基座⊕覆盖
	Mock       bool                  `json:"mock"`
	Overridden bool                  `json:"overridden"`
}

// TestLLMReq 连通性探测请求（空字段回落 fast 角色当前生效值）。
type TestLLMReq struct {
	BaseURL        string
	Model          string
	APIKey         string
	TimeoutSeconds int
}

// EffectiveLLM 旧单模型通道生效值（llm.overrides ⊕ 文件基座；Key=环境变量→密封值回落）。
// 档案存档缺失时的合成种子与旧装配路径仍走它。
func (s *SettingsSvc) EffectiveLLM(ctx context.Context) (conf.LLMConfig, string, error) {
	merged := s.cfg.LLM
	raw, err := repo.GetSetting(ctx, s.db, settingKeyOverrides)
	if err != nil {
		return merged, "", fmt.Errorf("读设置覆盖层失败: %w", err)
	}
	if raw != "" {
		var o llmOverrides
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			return merged, "", fmt.Errorf("设置覆盖层损坏（%s）: %w", raw, err)
		}
		merged = o.apply(merged)
	}
	apiKey := os.Getenv(merged.APIKeyEnv)
	if apiKey == "" {
		sealed, err := repo.GetSetting(ctx, s.db, settingKeyAPIKey)
		if err != nil {
			return merged, "", fmt.Errorf("读 API Key 密封值失败: %w", err)
		}
		if sealed != "" && s.key != nil {
			plain, err := s.key.Open("llm", "api_key", sealed)
			if err != nil {
				return merged, "", fmt.Errorf("解封 API Key 失败（主密钥轮换？）: %w", err)
			}
			apiKey = string(plain)
		}
	}
	return merged, apiKey, nil
}

// loadStoredLLM 读档案存档；不存在返回 ok=false（调用方走旧单模型种子合成）。
func (s *SettingsSvc) loadStoredLLM(ctx context.Context) (storedLLMProfiles, bool, error) {
	var st storedLLMProfiles
	raw, err := repo.GetSetting(ctx, s.db, settingKeyProfiles)
	if err != nil {
		return st, false, fmt.Errorf("读模型档案失败: %w", err)
	}
	if raw == "" {
		return st, false, nil
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return st, false, fmt.Errorf("模型档案存档损坏: %w", err)
	}
	return st, true, nil
}

// profileKey 解析单档案生效 Key：环境变量优先，DB 密封值回落。
func (s *SettingsSvc) profileKey(ctx context.Context, p ModelProfile) (string, error) {
	if v := os.Getenv(p.APIKeyEnv); v != "" {
		return v, nil
	}
	sealed, err := repo.GetSetting(ctx, s.db, profileKeyPrefix+p.Name)
	if err != nil {
		return "", fmt.Errorf("读档案密钥失败（%s）: %w", p.Name, err)
	}
	if sealed != "" && s.key != nil {
		plain, err := s.key.Open("llm", "api_key", sealed)
		if err != nil {
			return "", fmt.Errorf("解封档案密钥失败（%s）: %w", p.Name, err)
		}
		return string(plain), nil
	}
	return "", nil
}

// resolveLLMProfiles 档案+角色的生效解析。无存档时由旧单模型通道（llm.overrides/
// llm.api_key ⊕ 文件基座）合成 default（±default-deep）档案，行为与旧装配完全一致。
func (s *SettingsSvc) resolveLLMProfiles(ctx context.Context) (st storedLLMProfiles, keys map[string]string, overridden bool, err error) {
	st, ok, err := s.loadStoredLLM(ctx)
	if err != nil {
		return st, nil, false, err
	}
	if ok {
		keys = map[string]string{}
		for _, p := range st.Profiles {
			k, err := s.profileKey(ctx, p)
			if err != nil {
				return st, nil, false, err
			}
			keys[p.Name] = k
		}
		return st, keys, true, nil
	}
	// 旧通道合成
	merged, apiKey, err := s.EffectiveLLM(ctx)
	if err != nil {
		return st, nil, false, err
	}
	base := ModelProfile{
		Name: "default", BaseURL: merged.BaseURL, APIKeyEnv: merged.APIKeyEnv,
		Model: merged.Model, FallbackModel: merged.FallbackModel,
		TimeoutSeconds: int(time.Duration(merged.Timeout) / time.Second),
		ContextTokens:  merged.ContextTokens, MaxOutputTokens: merged.MaxOutputTokens,
	}
	st.Profiles = []ModelProfile{base}
	st.Roles = LLMRoles{Fast: "default", Deep: "default", Judge: "default"}
	if merged.StrongModel != "" && merged.StrongModel != merged.Model {
		deep := base
		deep.Name, deep.Model, deep.FallbackModel = "default-deep", merged.StrongModel, ""
		st.Profiles = append(st.Profiles, deep)
		st.Roles.Deep = "default-deep"
	}
	keys = map[string]string{}
	for _, p := range st.Profiles {
		keys[p.Name] = apiKey
	}
	return st, keys, false, nil
}

// resolvePricing 定价生效值=文件基座⊕覆盖。
func (s *SettingsSvc) resolvePricing(ctx context.Context) (map[string]ModelPrice, bool, error) {
	base := map[string]ModelPrice{}
	for name, p := range s.cfg.LLM.Pricing {
		base[name] = ModelPrice{InputPerM: p.InputPerM, OutputPerM: p.OutputPerM}
	}
	raw, err := repo.GetSetting(ctx, s.db, settingKeyPricing)
	if err != nil {
		return base, false, fmt.Errorf("读定价覆盖失败: %w", err)
	}
	if raw == "" {
		return base, false, nil
	}
	var ov map[string]ModelPrice
	if err := json.Unmarshal([]byte(raw), &ov); err != nil {
		return base, false, fmt.Errorf("定价覆盖损坏: %w", err)
	}
	for name, p := range ov {
		base[name] = p
	}
	return base, true, nil
}

// profileViews 档案视图装配（掩码/密钥有无判定单源：GetLLM 与 UpdateLLM 的保存后
// 回显共用，字段增删只改这里）。
func profileViews(profiles []ModelProfile, keys map[string]string) []ProfileView {
	out := make([]ProfileView, 0, len(profiles))
	for _, p := range profiles {
		k := keys[p.Name]
		out = append(out, ProfileView{
			Name: p.Name, BaseURL: p.BaseURL, APIKeyEnv: p.APIKeyEnv, Model: p.Model,
			FallbackModel: p.FallbackModel, TimeoutSeconds: p.TimeoutSeconds,
			ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
			APIKeySet: k != "", APIKeyMasked: maskKey(k),
		})
	}
	return out
}

// mockFlag mock 生效判定：env 强制 / fast 档缺密钥 / fast 档缺模型；换装后以实际链为准。
func (s *SettingsSvc) mockFlag(fastKey, fastModel string) bool {
	if s.router != nil {
		return s.router.Mock()
	}
	return os.Getenv(llm.MockEnv) == "1" || fastKey == "" || fastModel == ""
}

// GetLLM 返回多档案+角色的生效视图。
func (s *SettingsSvc) GetLLM(ctx context.Context) (*LLMSettings, error) {
	st, keys, overridden, err := s.resolveLLMProfiles(ctx)
	if err != nil {
		return nil, err
	}
	pricing, _, perr := s.resolvePricing(ctx)
	if perr != nil {
		return nil, perr
	}
	fast := s.fastProfile(st)
	return &LLMSettings{
		Roles: st.Roles, Overridden: overridden, Pricing: pricing,
		Profiles: profileViews(st.Profiles, keys),
		Mock:     s.mockFlag(keys[st.Roles.Fast], fast.Model),
	}, nil
}

// fastProfile 取 fast 角色指向的档案（缺失回落首个）。
func (s *SettingsSvc) fastProfile(st storedLLMProfiles) ModelProfile {
	for _, p := range st.Profiles {
		if p.Name == st.Roles.Fast {
			return p
		}
	}
	if len(st.Profiles) > 0 {
		return st.Profiles[0]
	}
	return ModelProfile{}
}

// UpdateProfileReq 单档案提交（APIKey 写-only；空=保持该档案现有密封值）。
type UpdateProfileReq struct {
	Name            string
	BaseURL         string
	APIKeyEnv       string
	Model           string
	FallbackModel   string
	TimeoutSeconds  int
	ContextTokens   int
	MaxOutputTokens int
	APIKey          string
	RevokeKey       bool // 吊销该档案密封密钥（删密封行；env 通道仍在）
}

// UpdateLLMReq 多档案全量提交：不在列表中的既有档案=删除（连同其密封密钥）；
// PricingSet 区分「清空定价覆盖」与「未提交」。
type UpdateLLMReq struct {
	Profiles   []UpdateProfileReq
	Roles      LLMRoles
	Pricing    map[string]ModelPrice
	PricingSet bool
}

// roleSpecs 角色 → 路由器档位（空 name/缺档案=零值档，路由器侧回落）。
func roleSpecs(profiles []ModelProfile, roles LLMRoles, keys map[string]string) (fast, deep, judge llm.RoleSpec) {
	m := map[string]ModelProfile{}
	for _, p := range profiles {
		m[p.Name] = p
	}
	spec := func(name string) llm.RoleSpec {
		p, ok := m[name]
		if !ok {
			return llm.RoleSpec{}
		}
		return llm.RoleSpec{
			BaseURL: p.BaseURL, APIKey: keys[p.Name], Model: p.Model, FallbackModel: p.FallbackModel,
			ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
			Timeout: time.Duration(p.TimeoutSeconds) * time.Second,
		}
	}
	return spec(roles.Fast), spec(roles.Deep), spec(roles.Judge)
}

// UpdateLLM 保存档案/角色并热换装。流程：校验 → 内存先重建（端点/模型非法不落库）→
// 持久化档案+角色 → 密封新密钥/摘除删除档案的密钥行 → Replace。
func (s *SettingsSvc) UpdateLLM(ctx context.Context, req UpdateLLMReq) (*LLMSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(req.Profiles) == 0 {
		return nil, fmt.Errorf("至少保留一个模型档案")
	}
	seen := map[string]bool{}
	newProfiles := make([]ModelProfile, 0, len(req.Profiles))
	for _, p := range req.Profiles {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, fmt.Errorf("模型档案名不能为空")
		}
		if seen[name] {
			return nil, fmt.Errorf("模型档案名重复: %s", name)
		}
		seen[name] = true
		newProfiles = append(newProfiles, ModelProfile{
			Name: name, BaseURL: strings.TrimSpace(p.BaseURL), APIKeyEnv: strings.TrimSpace(p.APIKeyEnv),
			Model: strings.TrimSpace(p.Model), FallbackModel: strings.TrimSpace(p.FallbackModel),
			TimeoutSeconds: p.TimeoutSeconds, ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
		})
	}
	for _, r := range []struct{ label, name string }{{"fast", req.Roles.Fast}, {"deep", req.Roles.Deep}, {"judge", req.Roles.Judge}} {
		if r.name != "" && !seen[r.name] {
			return nil, fmt.Errorf("角色 %s 指向不存在的档案: %s", r.label, r.name)
		}
	}
	// 角色模型策略门（批次八十七）：存档策略非空的角色，分配必须落在允许集内——
	// 治理护栏对设置页 admin 同样生效（策略即管理员自己的成本约束工具）。
	policies, err := s.GetModelPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range []struct{ label, name string }{{"fast", req.Roles.Fast}, {"deep", req.Roles.Deep}, {"judge", req.Roles.Judge}} {
		if err := checkRolePolicy(r.label, r.name, policies.For(r.label)); err != nil {
			return nil, err
		}
	}
	if req.Roles.Fast == "" {
		return nil, fmt.Errorf("必须为「快速模型（切片）」分配档案")
	}

	// 解析各档案生效 Key（环境变量 → 本次新提交 → 既有密封）。
	newKeys := map[string]string{} // name → 本次新提交的明文 Key（空=保持既有）
	for _, p := range req.Profiles {
		newKeys[strings.TrimSpace(p.Name)] = strings.TrimSpace(p.APIKey)
	}
	oldSt, _, err := s.loadStoredLLM(ctx)
	if err != nil {
		return nil, err
	}
	keys := map[string]string{}
	for _, p := range newProfiles {
		k := os.Getenv(p.APIKeyEnv)
		if k == "" {
			k = newKeys[p.Name]
		}
		if k == "" {
			for _, old := range oldSt.Profiles {
				if old.Name == p.Name {
					k, err = s.profileKey(ctx, old)
					if err != nil {
						return nil, err
					}
					break
				}
			}
		}
		keys[p.Name] = k
	}

	// 先重建后落库。
	fast, deep, judge := roleSpecs(newProfiles, req.Roles, keys)
	next, err := llm.BuildRoleModelRouter(ctx, s.cfg.LLM, fast, deep, judge)
	if err != nil {
		return nil, err
	}

	// 持久化档案+角色；密封新密钥；摘除被删档案的密钥行。
	buf, err := json.Marshal(storedLLMProfiles{Profiles: newProfiles, Roles: req.Roles})
	if err != nil {
		return nil, err
	}
	if err := repo.PutSetting(ctx, s.db, settingKeyProfiles, string(buf)); err != nil {
		return nil, fmt.Errorf("写模型档案失败: %w", err)
	}
	for _, p := range newProfiles {
		plain := newKeys[p.Name]
		if plain == "" || s.key == nil {
			continue
		}
		sealed, err := s.key.Seal("llm", "api_key", []byte(plain))
		if err != nil {
			return nil, fmt.Errorf("密封档案密钥失败（%s）: %w", p.Name, err)
		}
		if err := repo.PutSetting(ctx, s.db, profileKeyPrefix+p.Name, sealed); err != nil {
			return nil, fmt.Errorf("写档案密钥失败（%s）: %w", p.Name, err)
		}
	}
	for _, old := range oldSt.Profiles {
		if !seen[old.Name] {
			if err := repo.DeleteSetting(ctx, s.db, profileKeyPrefix+old.Name); err != nil {
				return nil, fmt.Errorf("摘除档案密钥失败（%s）: %w", old.Name, err)
			}
		}
	}

	// 定价覆盖（PricingSet 区分「清空」与「未提交」）：落库+热更（usage 计价逐次读 d()）。
	if req.PricingSet {
		buf, err := json.Marshal(req.Pricing)
		if err != nil {
			return nil, err
		}
		if err := repo.PutSetting(ctx, s.db, settingKeyPricing, string(buf)); err != nil {
			return nil, fmt.Errorf("写定价覆盖失败: %w", err)
		}
		if s.applyPricing != nil {
			s.applyPricing(req.Pricing)
		}
	}

	// 吊销密钥：删密封行（env 通道仍在）；生效 Key 收敛为 env。
	for _, p := range req.Profiles {
		if !p.RevokeKey {
			continue
		}
		if err := repo.DeleteSetting(ctx, s.db, profileKeyPrefix+p.Name); err != nil {
			return nil, fmt.Errorf("吊销档案密钥失败（%s）: %w", p.Name, err)
		}
		if k := os.Getenv(p.APIKeyEnv); k != "" {
			keys[p.Name] = k
		} else {
			keys[p.Name] = ""
		}
	}

	// 意图链跟随重建（先于 Replace：失败则整体报错，模型链保持旧装）。
	if s.intentSwap != nil {
		if err := s.intentSwap(next); err != nil {
			return nil, err
		}
	}
	// 热换装。
	if s.router != nil {
		s.router.Replace(next)
	}

	out := &LLMSettings{Roles: req.Roles, Overridden: true}
	if req.PricingSet {
		out.Pricing = req.Pricing
	} else if pv, _, err := s.resolvePricing(ctx); err == nil {
		out.Pricing = pv
	}
	out.Profiles = profileViews(newProfiles, keys)
	out.Mock = s.mockFlag(keys[req.Roles.Fast], fast.Model)
	return out, nil
}

// BuildRouter 启动期模型链装配：有档案存档走多角色装配；否则回落旧单模型装配
// （保留 strong/fallback 文件语义）。
func (s *SettingsSvc) BuildRouter(ctx context.Context) (*llm.ModelRouter, error) {
	st, ok, err := s.loadStoredLLM(ctx)
	if err != nil {
		return nil, err
	}
	if ok {
		_, keys, _, err := s.resolveLLMProfiles(ctx)
		if err != nil {
			return nil, err
		}
		fast, deep, judge := roleSpecs(st.Profiles, st.Roles, keys)
		return llm.BuildRoleModelRouter(ctx, s.cfg.LLM, fast, deep, judge)
	}
	merged, key, err := s.EffectiveLLM(ctx)
	if err != nil {
		return nil, err
	}
	return llm.BuildModelRouter(ctx, merged, key)
}

// TestLLM 直打目标端点做一次最小补全（不经 mock 桩——探测目的就是验真实连通）。
// 未提供的字段回落 fast 角色当前生效值。
func (s *SettingsSvc) TestLLM(ctx context.Context, req TestLLMReq) (*LLMProbe, error) {
	st, keys, _, err := s.resolveLLMProfiles(ctx)
	if err != nil {
		return nil, err
	}
	fallback := s.fastProfile(st)
	fallbackKey := keys[fallback.Name]

	baseURL := req.BaseURL
	if baseURL == "" {
		baseURL = fallback.BaseURL
	}
	modelName := req.Model
	if modelName == "" {
		modelName = fallback.Model
	}
	apiKey := req.APIKey
	if apiKey == "" {
		apiKey = fallbackKey
	}
	timeout := req.TimeoutSeconds
	if timeout <= 0 {
		timeout = fallback.TimeoutSeconds
	}
	if timeout <= 0 {
		timeout = 30
	}
	if apiKey == "" || modelName == "" {
		return &LLMProbe{OK: false, Error: "API Key 或模型名未配置"}, nil
	}

	p, err := agentkitllm.NewOpenAIProvider(ctx, agentkitllm.OpenAIProviderConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   modelName,
		Timeout: time.Duration(timeout) * time.Second,
	})
	if err != nil {
		return &LLMProbe{OK: false, Error: err.Error()}, nil
	}
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	resp, err := p.Model().Generate(runCtx, []*einoschema.Message{einoschema.UserMessage("连通性测试：只回复两个字「正常」")})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &LLMProbe{OK: false, LatencyMS: latency, Error: err.Error()}, nil
	}
	return &LLMProbe{OK: true, LatencyMS: latency, Reply: respContent(resp)}, nil
}

// respContent 提取回复文本（空安全）。
func respContent(resp *einoschema.Message) string {
	if resp == nil {
		return ""
	}
	return resp.Content
}

// maskKey 掩码展示：只露尾 4 位（过短全掩）。
func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "••••"
	}
	return "••••••••" + key[len(key)-4:]
}

// ── 治理与通知组（审批治理 / 诊断链与合议 / IM 推送；同一覆盖层模式）──
// 消费点全部逐次读取（审批逐单、编排逐 run、推送逐次），保存即经各 setter 热生效。

// ChainGovernanceApplier 诊断链/合议开关的执行侧接缝（scheduler 实现；接口定义在
// 消费侧本包以避免 engine→service 依赖方向问题）。
type ChainGovernanceApplier interface {
	SetGovernance(chainAllowExecute, judgeEnabled bool)
}

// govOverrides 覆盖层字段：指针三态——nil=未覆盖（回落文件基座）。
type govOverrides struct {
	ApprovalTimeoutMinutes  *int    `json:"approval_timeout_minutes,omitempty"`
	RequireSeparateApprover *bool   `json:"require_separate_approver,omitempty"`
	FastTrackEnabled        *bool   `json:"fast_track_enabled,omitempty"`
	FastTrackTimeoutMinutes *int    `json:"fast_track_timeout_minutes,omitempty"`
	FastTrackMaxRisk        *int    `json:"fast_track_max_risk,omitempty"`
	ChainAllowExecute       *bool   `json:"chain_allow_execute,omitempty"`
	JudgeEnabled            *bool   `json:"judge_enabled,omitempty"`
	NotifyURL               *string `json:"notify_url,omitempty"`
	NotifyChannel           *string `json:"notify_channel,omitempty"`
	NotifyBaseURL           *string `json:"notify_base_url,omitempty"`
	SessionReports          *bool   `json:"session_reports,omitempty"`
	SessionTimeoutMinutes   *int    `json:"session_timeout_minutes,omitempty"` // 编排墙钟上限（0=关闭）
	StepTimeoutSeconds      *int    `json:"step_timeout_seconds,omitempty"`    // 单环节 LLM 上限（0=不限）
}

// GovSettings 治理与通知组的生效视图。
type GovSettings struct {
	ApprovalTimeoutMinutes  int    `json:"approval_timeout_minutes"`
	RequireSeparateApprover bool   `json:"require_separate_approver"`
	FastTrackEnabled        bool   `json:"fast_track_enabled"`
	FastTrackTimeoutMinutes int    `json:"fast_track_timeout_minutes"`
	FastTrackMaxRisk        int    `json:"fast_track_max_risk"`
	ChainAllowExecute       bool   `json:"chain_allow_execute"`
	JudgeEnabled            bool   `json:"judge_enabled"`
	NotifyURL               string `json:"notify_url"`
	NotifyChannel           string `json:"notify_channel"`
	NotifyBaseURL           string `json:"notify_base_url"`
	SessionReports          bool   `json:"session_reports"`
	SessionTimeoutMinutes   int    `json:"session_timeout_minutes"` // 0=关闭会话墙钟
	StepTimeoutSeconds      int    `json:"step_timeout_seconds"`    // 0=不限单环节
	Overridden              bool   `json:"overridden"`
}

// UpdateGovReq 全量表单（字符串清空=回落基座；数值 0=回落基座默认）。
type UpdateGovReq struct {
	ApprovalTimeoutMinutes  int
	RequireSeparateApprover bool
	FastTrackEnabled        bool
	FastTrackTimeoutMinutes int
	FastTrackMaxRisk        int
	ChainAllowExecute       bool
	JudgeEnabled            bool
	NotifyURL               string
	NotifyChannel           string
	NotifyBaseURL           string
	SessionReports          bool
	SessionTimeoutMinutes   int
	StepTimeoutSeconds      int
}

// AttachGovernance 注入治理开关的三个执行侧（run.go 装配完成后一次性）。
func (s *SettingsSvc) AttachGovernance(approvals *ApprovalSvc, sched ChainGovernanceApplier, notifier *Notifier) {
	s.approvals, s.sched, s.notifier = approvals, sched, notifier
}

// govBase 文件基座的治理生效值。
func (s *SettingsSvc) govBase() GovSettings {
	out := GovSettings{
		ApprovalTimeoutMinutes:  int(time.Duration(s.cfg.Approval.Timeout) / time.Minute),
		RequireSeparateApprover: s.cfg.Approval.RequireSeparateApprover,
		FastTrackEnabled:        s.cfg.Approval.FastTrack.Enabled,
		FastTrackTimeoutMinutes: int(time.Duration(s.cfg.Approval.FastTrack.Timeout) / time.Minute),
		FastTrackMaxRisk:        s.cfg.Approval.FastTrack.MaxRisk,
		ChainAllowExecute:       s.cfg.Chain.AllowExecute,
		JudgeEnabled:            s.cfg.VerdictJudge.JudgeOn(),
		NotifyURL:               s.cfg.Notify.URL,
		NotifyChannel:           s.cfg.Notify.Channel,
		NotifyBaseURL:           s.cfg.Notify.BaseURL,
		SessionReports:          s.cfg.Notify.SessionReportsOn(),
	}
	if out.FastTrackTimeoutMinutes <= 0 {
		out.FastTrackTimeoutMinutes = 5
	}
	if out.FastTrackMaxRisk <= 0 {
		out.FastTrackMaxRisk = 1
	}
	if out.NotifyChannel == "" {
		out.NotifyChannel = "wecom"
	}
	out.SessionTimeoutMinutes = int(time.Duration(s.cfg.Scheduler.SessionTimeout) / time.Minute)
	out.StepTimeoutSeconds = int(time.Duration(s.cfg.Scheduler.StepTimeout) / time.Second)
	return out
}

// loadGovOverrides 读覆盖层（无覆盖=零值结构，指针全 nil）；exists=DB 存在覆盖行
// （区别于「行存在但全空」——Overridden 以行为准）。
func (s *SettingsSvc) loadGovOverrides(ctx context.Context) (o govOverrides, exists bool, err error) {
	raw, err := repo.GetSetting(ctx, s.db, settingKeyGovernance)
	if err != nil {
		return o, false, fmt.Errorf("读治理覆盖层失败: %w", err)
	}
	if raw == "" {
		return o, false, nil
	}
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return o, true, fmt.Errorf("治理覆盖层损坏: %w", err)
	}
	return o, true, nil
}

// resolveGov 基座 ⊕ 覆盖 → 生效视图。
func (s *SettingsSvc) resolveGov(ctx context.Context) (GovSettings, error) {
	g := s.govBase()
	o, overridden, err := s.loadGovOverrides(ctx)
	if err != nil {
		return g, err
	}
	g.Overridden = overridden
	if o.ApprovalTimeoutMinutes != nil {
		g.ApprovalTimeoutMinutes = *o.ApprovalTimeoutMinutes
	}
	if o.RequireSeparateApprover != nil {
		g.RequireSeparateApprover = *o.RequireSeparateApprover
	}
	if o.FastTrackEnabled != nil {
		g.FastTrackEnabled = *o.FastTrackEnabled
	}
	if o.FastTrackTimeoutMinutes != nil {
		g.FastTrackTimeoutMinutes = *o.FastTrackTimeoutMinutes
	}
	if o.FastTrackMaxRisk != nil {
		g.FastTrackMaxRisk = *o.FastTrackMaxRisk
	}
	if o.ChainAllowExecute != nil {
		g.ChainAllowExecute = *o.ChainAllowExecute
	}
	if o.JudgeEnabled != nil {
		g.JudgeEnabled = *o.JudgeEnabled
	}
	if o.NotifyURL != nil {
		g.NotifyURL = *o.NotifyURL
	}
	if o.NotifyChannel != nil {
		g.NotifyChannel = *o.NotifyChannel
	}
	if o.NotifyBaseURL != nil {
		g.NotifyBaseURL = *o.NotifyBaseURL
	}
	if o.SessionReports != nil {
		g.SessionReports = *o.SessionReports
	}
	if o.SessionTimeoutMinutes != nil {
		g.SessionTimeoutMinutes = *o.SessionTimeoutMinutes
	}
	if o.StepTimeoutSeconds != nil {
		g.StepTimeoutSeconds = *o.StepTimeoutSeconds
	}
	return g, nil
}

// GetGovernance 返回治理与通知组生效视图。
func (s *SettingsSvc) GetGovernance(ctx context.Context) (*GovSettings, error) {
	g, err := s.resolveGov(ctx)
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// UpdateGovernance 保存覆盖层并热生效（先落库后 apply；apply 失败仅记日志——开关类
// 写入无失败面，与 LLM 链重建的先建后换不同）。
func (s *SettingsSvc) UpdateGovernance(ctx context.Context, req UpdateGovReq) (*GovSettings, error) {
	// IM 推送端点出站守卫（SSRF）：治理设置热更新可改 notify_url——无校验时可把平台
	// 变成向任意地址 POST 卡片内容的代理。私网放行（内网 IM 网关合法）。
	if req.NotifyURL != "" {
		if err := netguard.CheckURL(req.NotifyURL, true, false); err != nil {
			return nil, fmt.Errorf("notify_url 被出站守卫拒绝: %w", err)
		}
	}
	overrides := govOverrides{
		ApprovalTimeoutMinutes:  &req.ApprovalTimeoutMinutes,
		RequireSeparateApprover: &req.RequireSeparateApprover,
		FastTrackEnabled:        &req.FastTrackEnabled,
		FastTrackTimeoutMinutes: &req.FastTrackTimeoutMinutes,
		FastTrackMaxRisk:        &req.FastTrackMaxRisk,
		ChainAllowExecute:       &req.ChainAllowExecute,
		JudgeEnabled:            &req.JudgeEnabled,
		NotifyURL:               &req.NotifyURL,
		NotifyChannel:           &req.NotifyChannel,
		NotifyBaseURL:           &req.NotifyBaseURL,
		SessionReports:          &req.SessionReports,
		SessionTimeoutMinutes:   &req.SessionTimeoutMinutes,
		StepTimeoutSeconds:      &req.StepTimeoutSeconds,
	}
	buf, err := json.Marshal(overrides)
	if err != nil {
		return nil, err
	}
	if err := repo.PutSetting(ctx, s.db, settingKeyGovernance, string(buf)); err != nil {
		return nil, fmt.Errorf("写治理覆盖层失败: %w", err)
	}
	g, err := s.resolveGov(ctx)
	if err != nil {
		return nil, err
	}
	s.applyGov(g)
	return &g, nil
}

// ApplyGovernance 启动期把「基座⊕DB 覆盖」推到执行侧（重启保持语义的落点）。
func (s *SettingsSvc) ApplyGovernance(ctx context.Context) {
	g, err := s.resolveGov(ctx)
	if err != nil {
		return
	}
	s.applyGov(g)
}

// applyGov 把生效值推到三个执行侧。
func (s *SettingsSvc) applyGov(g GovSettings) {
	if s.approvals != nil {
		if g.ApprovalTimeoutMinutes > 0 {
			s.approvals.SetTimeout(time.Duration(g.ApprovalTimeoutMinutes) * time.Minute)
		}
		s.approvals.SetRequireSeparateApprover(g.RequireSeparateApprover)
		s.approvals.SetFastTrack(g.FastTrackEnabled,
			time.Duration(g.FastTrackTimeoutMinutes)*time.Minute, g.FastTrackMaxRisk)
	}
	if s.sched != nil {
		s.sched.SetGovernance(g.ChainAllowExecute, g.JudgeEnabled)
	}
	if s.notifier != nil {
		s.notifier.UpdateEndpoint(g.NotifyURL, g.NotifyChannel, g.NotifyBaseURL)
		s.notifier.SetSessionReports(g.SessionReports)
	}
	if s.applyTimeouts != nil {
		s.applyTimeouts(
			time.Duration(g.SessionTimeoutMinutes)*time.Minute,
			time.Duration(g.StepTimeoutSeconds)*time.Second,
		)
	}
}

// ── 角色模型策略（批次八十七，spec COMPETENCE_UPLIFT_SPEC §6）──

// ModelPolicySet 角色→允许档案集（空数组/缺省=该角色不限）。
type ModelPolicySet struct {
	Fast  []string `json:"fast"`
	Deep  []string `json:"deep"`
	Judge []string `json:"judge"`
}

// For 取角色允许集（label ∈ fast|deep|judge）。
func (p ModelPolicySet) For(label string) []string {
	switch label {
	case "fast":
		return p.Fast
	case "deep":
		return p.Deep
	case "judge":
		return p.Judge
	}
	return nil
}

// checkRolePolicy 纯判定：允许集空=不限；非空时分配（空分配按不限——角色回落
// 缺省链本就是合法态）必须在集内。违规 400 带指引。
func checkRolePolicy(label, profile string, allowed []string) error {
	if len(allowed) == 0 || profile == "" {
		return nil
	}
	for _, a := range allowed {
		if a == profile {
			return nil
		}
	}
	return ekiterrors.NewBadRequestError(fmt.Sprintf(
		"角色 %s 指向档案 %q 不在策略允许集 [%s] 内（可在「模型策略」调整允许集）",
		label, profile, strings.Join(allowed, ", ")))
}

// GetModelPolicies 读策略存档（无存档=全不限零值）。
func (s *SettingsSvc) GetModelPolicies(ctx context.Context) (ModelPolicySet, error) {
	var set ModelPolicySet
	raw, err := repo.GetSetting(ctx, s.db, settingKeyModelPolicy)
	if err != nil {
		return set, err
	}
	if raw == "" {
		return ModelPolicySet{}, nil
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return set, fmt.Errorf("模型策略存档损坏: %w", err)
	}
	return set, nil
}

// UpdateModelPolicies 整对象替换策略；允许集里的档案名必须真实存在（当前存档
// 档案名核对），防策略先行指向幽灵档案把换装锁死。
func (s *SettingsSvc) UpdateModelPolicies(ctx context.Context, set ModelPolicySet) (ModelPolicySet, error) {
	st, _, _, err := s.resolveLLMProfiles(ctx)
	if err != nil {
		return set, err
	}
	known := map[string]bool{}
	for _, p := range st.Profiles {
		known[p.Name] = true
	}
	for _, r := range []struct {
		label string
		list  []string
	}{{"fast", set.Fast}, {"deep", set.Deep}, {"judge", set.Judge}} {
		for _, name := range r.list {
			if !known[name] {
				return set, ekiterrors.NewBadRequestError(
					fmt.Sprintf("角色 %s 允许集含不存在的档案: %s", r.label, name))
			}
		}
	}
	buf, err := json.Marshal(set)
	if err != nil {
		return set, err
	}
	if err := repo.PutSetting(ctx, s.db, settingKeyModelPolicy, string(buf)); err != nil {
		return set, err
	}
	return set, nil
}
