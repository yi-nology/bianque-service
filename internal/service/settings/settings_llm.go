// 设置页 LLM 配置域（自 settings_svc.go 拆出）：多模型档案+角色分配、Key 密封解析、
// 定价覆盖、模型链重建与热换装、连通探测。
package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	einoschema "github.com/cloudwego/eino/schema"

	agentkitllm "github.com/oagentkit/llm"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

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

// ProfileView 档案视图（密钥只出 set/掩码；生效来源显性化——批次三百二十二）。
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
	// APIKeyEnvSet=该档案的环境变量名非空且当前已设置（env 遮蔽态的判据）。
	APIKeyEnvSet bool `json:"api_key_env_set"`
	// APIKeySource 生效密钥来源：env（环境变量供钥）| sealed（平台密封值）| none（无密钥）。
	APIKeySource string `json:"api_key_source"`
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

// probeKeySource 探测所用密钥来源标注（批次三百二十二）：submitted=请求显式带了
// 输入框明文（测的是未保存的新钥匙）；回落生效值时区分 env/sealed/none——前端据此
// 标注「测的是哪把钥匙」，消除测试面与生效面割裂。
func probeKeySource(reqKey string, envSet bool, effKey string) string {
	if strings.TrimSpace(reqKey) != "" {
		return "submitted"
	}
	if envSet {
		return "env"
	}
	if effKey != "" {
		return "sealed"
	}
	return "none"
}

// EffectiveLLM 单模型通道生效值（文件基座；Key=环境变量）。批次二百零三起仅文件基座
// ——llm.overrides/llm.api_key 旧 bq_setting 兼容读已退役（215 实测零行存量）。档案
// 存档缺失时的合成种子仍走它（新部署 conf llm 段引导语义保留，非遗留）。
func (s *SettingsSvc) EffectiveLLM(_ context.Context) (conf.LLMConfig, string, error) {
	merged := s.cfg.LLM
	return merged, os.Getenv(merged.APIKeyEnv), nil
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
// 回显共用，字段增删只改这里）。生效来源显性化（批次三百二十二）：env_set=档案
// 环境变量名非空且当前已设置；source=env|sealed|none——遮蔽态必须在读面可见。
func profileViews(profiles []ModelProfile, keys map[string]string) []ProfileView {
	out := make([]ProfileView, 0, len(profiles))
	for _, p := range profiles {
		k := keys[p.Name]
		envSet := p.APIKeyEnv != "" && os.Getenv(p.APIKeyEnv) != ""
		source := "none"
		if envSet {
			source = "env"
		} else if k != "" {
			source = "sealed"
		}
		out = append(out, ProfileView{
			Name: p.Name, BaseURL: p.BaseURL, APIKeyEnv: p.APIKeyEnv, Model: p.Model,
			FallbackModel: p.FallbackModel, TimeoutSeconds: p.TimeoutSeconds,
			ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
			APIKeySet: k != "", APIKeyMasked: maskKey(k),
			APIKeyEnvSet: envSet, APIKeySource: source,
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

// UpdateProfileReq 单档案提交（APIKey 写-only；空=保持该档案现有密封值；
// APIKeyEnv 指向已设置的环境变量时提交新明文会被拒绝——见 checkEnvKeyShadow）。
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
	// Operator/OperatorIP 审计归因（批次二百六十六；handler 从请求上下文填入）。
	Operator   string
	OperatorIP string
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

// profileNamedSpecs 全档案 → 路由器档案档位（批次二百五十二 会话级选模）：键已随
// resolve 侧解析，直接透传；缺 key/缺模型档案由路由器装配侧跳过——密钥被摘/档案
// 停用=悬空，Resolve 回落角色路由并以 model_fallback 事件显形。
func profileNamedSpecs(profiles []ModelProfile, keys map[string]string) []llm.NamedProfile {
	out := make([]llm.NamedProfile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, llm.NamedProfile{Name: p.Name, Spec: llm.RoleSpec{
			BaseURL: p.BaseURL, APIKey: keys[p.Name], Model: p.Model, FallbackModel: p.FallbackModel,
			ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
			Timeout: time.Duration(p.TimeoutSeconds) * time.Second,
		}})
	}
	return out
}

// ModelOption 用户面选模条目（批次二百五十二）：只出档案名+实际模型名——base_url/
// key/角色分配/定价策略不外露（ProfileView 是 admin 面，此为登录用户面精简形态）。
type ModelOption struct {
	Name  string `json:"name"`
	Model string `json:"model"`
}

// PublicModelOptions 可选模型清单（全量开放面，批次二百五十二）：以已装配档案链为
// 准（router 快照单源）——mock 形态/缺密钥档案天然不在列，选中即可用；空列表=本站
// 未配多档案，前端隐藏选择器零噪音。
func (s *SettingsSvc) PublicModelOptions() []ModelOption {
	if s.router == nil {
		return nil
	}
	names := s.router.ProfileNames()
	out := make([]ModelOption, 0, len(names))
	for _, n := range names {
		out = append(out, ModelOption{Name: n, Model: s.router.ProfileModel(n)})
	}
	return out
}

// UpdateLLM 保存档案/角色并热换装。流程：校验 → 内存先重建（端点/模型非法不落库）→
// 持久化档案+角色 → 密封新密钥/摘除删除档案的密钥行 → Replace。
func (s *SettingsSvc) UpdateLLM(ctx context.Context, req UpdateLLMReq) (*LLMSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	newProfiles, seen, err := normalizeLLMProfiles(req)
	if err != nil {
		return nil, err
	}
	// env 遮蔽显式拒绝（批次三百二十二，215 实弹在案）：先于一切写动作，保存请求
	// 整体报错不落库——半程生效比拒绝更糟（原子序同「先重建后落库」纪律）。
	if err := checkEnvKeyShadow(req.Profiles); err != nil {
		return nil, err
	}
	// 角色模型策略门（批次八十七）：存档策略非空的角色，分配必须落在允许集内——
	// 治理护栏对设置页 admin 同样生效（策略即管理员自己的成本约束工具）。
	policies, err := s.GetModelPolicies(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range []struct{ label, name string }{{"fast", req.Roles.Fast}, {"deep", req.Roles.Deep}, {"judge", req.Roles.Judge}} {
		if err := CheckRolePolicy(r.label, r.name, policies.For(r.label)); err != nil {
			return nil, err
		}
	}
	if req.Roles.Fast == "" {
		// 用户输入校验拒绝一律 *BizError(400)（批次四百七十四）：裸 error 被
		// mw.Fail 拍平 500，裁决文本丢失。infra 类错误（读写/密封/损坏）不在此列。
		return nil, ekiterrors.NewBadRequestError("必须为「快速模型（切片）」分配档案")
	}

	newKeys, keys, oldSt, err := s.resolveUpdateKeys(ctx, req, newProfiles)
	if err != nil {
		return nil, err
	}

	// 先重建后落库。
	fast, deep, judge := roleSpecs(newProfiles, req.Roles, keys)
	next, err := llm.BuildRoleModelRouter(ctx, s.cfg.LLM, fast, deep, judge, profileNamedSpecs(newProfiles, keys))
	if err != nil {
		return nil, err
	}

	if err := s.persistLLMProfiles(ctx, newProfiles, req, newKeys, seen, oldSt); err != nil {
		return nil, err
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
			// lock-callback: safe 组合根装配为「推 scheduler 定价覆盖」闭包（调度面独立
			// 锁）——不取 settings.mu。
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
		// lock-callback: safe 组合根装配为「按新路由器重建意图 LLM 面」闭包——不取
		// settings.mu（先建后换原子序，锁序与本服务其他写面一致）。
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
	// 审计留痕（批次二百六十六）：只记档案名/模型名/角色分配等结构面——API Key
	// 与端点 URL 一律不入链（密钥泄漏红线；模型端点归属可经档案名回查设置面）。
	actor := req.Operator
	if actor == "" {
		actor = "system"
	}
	names := make([]string, 0, len(newProfiles))
	for _, p := range newProfiles {
		names = append(names, p.Name+"="+p.Model)
	}
	s.audit.Record(audit.AuditEntry{
		Actor: actor, Role: "admin", Action: audit.AuditSettingsLLMUpdate,
		ResourceType: "setting", ResourceID: settingKeyProfiles, IP: req.OperatorIP,
		Detail: map[string]any{
			"profiles": names, "role_fast": req.Roles.Fast, "role_deep": req.Roles.Deep,
			"role_judge": req.Roles.Judge, "pricing_set": req.PricingSet,
		},
	})
	return out, nil
}

// checkEnvKeyShadow env 遮蔽提交拒绝（批次三百二十二）：档案 api_key_env 指向的环境
// 变量已设置时，生效 Key 优先级 env > 本次提交明文 > 密封旧值（resolveUpdateKeys/
// profileKey 同序）——控制台提交的新密钥会被静默遮蔽：保存成功、密封落库，但运行链/
// 掩码回显全用 env key；而「测试」按钮带输入框明文直打端点却能过，造成「测试过了
// 保存没生效」的割裂假象（215 生产实弹：LLM 订阅失效换 key 自救全程无效）。写面
// 拒绝不猜：报错给出双出路（清空档案环境变量名改走平台密封 / 更新服务器环境变量）。
func checkEnvKeyShadow(profiles []UpdateProfileReq) error {
	for _, p := range profiles {
		env := strings.TrimSpace(p.APIKeyEnv)
		if env != "" && os.Getenv(env) != "" && strings.TrimSpace(p.APIKey) != "" {
			return ekiterrors.NewBadRequestError(fmt.Sprintf("档案 %s：环境变量 %s 已设置，生效优先级高于本次提交的密钥，保存后新密钥不会生效（env 遮蔽）；请清空该档案的「Key 环境变量名」字段改用平台密封密钥，或直接更新服务器环境变量后重启容器",
				strings.TrimSpace(p.Name), env))
		}
	}
	return nil
}

// normalizeLLMProfiles 档案归一与基础校验（UpdateLLM 前段拆出）：至少一档、名非空
// 不重复、字段去空白；角色指向的档案必须存在。返回归一后档案与已见名单。
func normalizeLLMProfiles(req UpdateLLMReq) ([]ModelProfile, map[string]bool, error) {
	if len(req.Profiles) == 0 {
		return nil, nil, ekiterrors.NewBadRequestError("至少保留一个模型档案")
	}
	seen := map[string]bool{}
	newProfiles := make([]ModelProfile, 0, len(req.Profiles))
	for _, p := range req.Profiles {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			return nil, nil, ekiterrors.NewBadRequestError("模型档案名不能为空")
		}
		if seen[name] {
			return nil, nil, ekiterrors.NewBadRequestError("模型档案名重复: " + name)
		}
		seen[name] = true
		// 出站守卫前移（同 alert 回调/凭证探测纪律）：base_url 是平台代发 LLM 请求的
		// 目标——写面即校验，别等探测/调用才炸。(true,true)=内网自建网关合法，链路
		// 本地/云元数据段恒拒（netguard 包注释）。
		baseURL := strings.TrimSpace(p.BaseURL)
		if baseURL != "" {
			if err := egress.Probe.Check(baseURL); err != nil {
				return nil, nil, ekiterrors.WrapBizErrorWithStatus(400, 400,
					fmt.Sprintf("档案 %s base_url 出站守卫拒绝: %v", name, err), err)
			}
		}
		newProfiles = append(newProfiles, ModelProfile{
			Name: name, BaseURL: baseURL, APIKeyEnv: strings.TrimSpace(p.APIKeyEnv),
			Model: strings.TrimSpace(p.Model), FallbackModel: strings.TrimSpace(p.FallbackModel),
			TimeoutSeconds: p.TimeoutSeconds, ContextTokens: p.ContextTokens, MaxOutputTokens: p.MaxOutputTokens,
		})
	}
	for _, r := range []struct{ label, name string }{{"fast", req.Roles.Fast}, {"deep", req.Roles.Deep}, {"judge", req.Roles.Judge}} {
		if r.name != "" && !seen[r.name] {
			return nil, nil, ekiterrors.NewBadRequestError(fmt.Sprintf("角色 %s 指向不存在的档案: %s", r.label, r.name))
		}
	}
	return newProfiles, seen, nil
}

// resolveUpdateKeys 解析各档案生效 Key（UpdateLLM 中段拆出）：环境变量 → 本次新提交
// 明文 → 既有密封，三档回落；返回（新提交明文表，生效 Key 表）。
func (s *SettingsSvc) resolveUpdateKeys(ctx context.Context, req UpdateLLMReq,
	newProfiles []ModelProfile) (newKeys, keys map[string]string, oldSt storedLLMProfiles, err error) {
	newKeys = map[string]string{} // name → 本次新提交的明文 Key（空=保持既有）
	for _, p := range req.Profiles {
		newKeys[strings.TrimSpace(p.Name)] = strings.TrimSpace(p.APIKey)
	}
	oldSt, _, err = s.loadStoredLLM(ctx)
	if err != nil {
		return nil, nil, oldSt, err
	}
	keys = map[string]string{}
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
						return nil, nil, oldSt, err
					}
					break
				}
			}
		}
		keys[p.Name] = k
	}
	return newKeys, keys, oldSt, nil
}

// persistLLMProfiles 持久化档案+角色（UpdateLLM 后段拆出）：密封新密钥、摘除被删
// 档案的密钥行。
func (s *SettingsSvc) persistLLMProfiles(ctx context.Context, newProfiles []ModelProfile,
	req UpdateLLMReq, newKeys map[string]string, seen map[string]bool, oldSt storedLLMProfiles) error {
	buf, err := json.Marshal(storedLLMProfiles{Profiles: newProfiles, Roles: req.Roles})
	if err != nil {
		return err
	}
	if err := repo.PutSetting(ctx, s.db, settingKeyProfiles, string(buf)); err != nil {
		return fmt.Errorf("写模型档案失败: %w", err)
	}
	for _, p := range newProfiles {
		plain := newKeys[p.Name]
		if plain == "" || s.key == nil {
			continue
		}
		sealed, err := s.key.Seal("llm", "api_key", []byte(plain))
		if err != nil {
			return fmt.Errorf("密封档案密钥失败（%s）: %w", p.Name, err)
		}
		if err := repo.PutSetting(ctx, s.db, profileKeyPrefix+p.Name, sealed); err != nil {
			return fmt.Errorf("写档案密钥失败（%s）: %w", p.Name, err)
		}
	}
	for _, old := range oldSt.Profiles {
		if !seen[old.Name] {
			if err := repo.DeleteSetting(ctx, s.db, profileKeyPrefix+old.Name); err != nil {
				return fmt.Errorf("摘除档案密钥失败（%s）: %w", old.Name, err)
			}
		}
	}
	return nil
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
		return llm.BuildRoleModelRouter(ctx, s.cfg.LLM, fast, deep, judge, profileNamedSpecs(st.Profiles, keys))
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
	fallbackEnvSet := fallback.APIKeyEnv != "" && os.Getenv(fallback.APIKeyEnv) != ""
	keySource := probeKeySource(req.APIKey, fallbackEnvSet, fallbackKey)

	baseURL := req.BaseURL
	if baseURL == "" {
		baseURL = fallback.BaseURL
	}
	// 出站守卫（同 UpdateLLM 写面前移）：探测是平台代发 HTTP，目标过闸后才出网。
	if err := egress.Probe.Check(baseURL); err != nil {
		return nil, err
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
		return &LLMProbe{OK: false, Error: "API Key 或模型名未配置", KeySource: keySource}, nil
	}

	p, err := agentkitllm.NewOpenAIProvider(ctx, agentkitllm.OpenAIProviderConfig{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Model:   modelName,
		Timeout: time.Duration(timeout) * time.Second,
	})
	if err != nil {
		return &LLMProbe{OK: false, Error: err.Error(), KeySource: keySource}, nil
	}
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	resp, err := p.Model().Generate(runCtx, []*einoschema.Message{einoschema.UserMessage("连通性测试：只回复两个字「正常」")})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &LLMProbe{OK: false, LatencyMS: latency, Error: err.Error(), KeySource: keySource}, nil
	}
	return &LLMProbe{OK: true, LatencyMS: latency, Reply: respContent(resp), KeySource: keySource}, nil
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
