// 设置页治理域（自 settings_svc.go 拆出）：治理/通知覆盖（govOverrides）、执行侧热应用
// （applyGov）、角色模型策略门（ModelPolicySet，批次八十七）。
package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/yi-nology/agent-harness/netguard"
)

// ChainGovernanceApplier 诊断链/合议开关的执行侧接缝（scheduler 实现；接口定义在
// 消费侧本包以避免 engine→service 依赖方向问题）。
type ChainGovernanceApplier interface {
	SetGovernance(chainAllowExecute, judgeEnabled bool)
}

// govOverrides 覆盖层字段：指针三态——nil=未覆盖（回落文件基座）。
type govOverrides struct {
	ApprovalTimeoutMinutes  *int     `json:"approval_timeout_minutes,omitempty"`
	RequireSeparateApprover *bool    `json:"require_separate_approver,omitempty"`
	FastTrackEnabled        *bool    `json:"fast_track_enabled,omitempty"`
	FastTrackTimeoutMinutes *int     `json:"fast_track_timeout_minutes,omitempty"`
	FastTrackMaxRisk        *int     `json:"fast_track_max_risk,omitempty"`
	ChainAllowExecute       *bool    `json:"chain_allow_execute,omitempty"`
	JudgeEnabled            *bool    `json:"judge_enabled,omitempty"`
	NotifyURL               *string  `json:"notify_url,omitempty"`
	NotifyChannel           *string  `json:"notify_channel,omitempty"`
	NotifyBaseURL           *string  `json:"notify_base_url,omitempty"`
	SessionReports          *bool    `json:"session_reports,omitempty"`
	SessionTimeoutMinutes   *int     `json:"session_timeout_minutes,omitempty"` // 编排墙钟上限（0=关闭）
	StepTimeoutSeconds      *int     `json:"step_timeout_seconds,omitempty"`    // 单环节 LLM 上限（0=不限）
	SemanticEnabled         *bool    `json:"semantic_enabled,omitempty"`        // 语义路由层总闸（批次二百）
	SemanticMinScore        *float64 `json:"semantic_min_score,omitempty"`      // cosine 命中下限（0=缺省 0.5）
	WebsearchBaseURL        *string  `json:"websearch_base_url,omitempty"`      // SearXNG 实例地址（空=关闭）
	WebsearchTopK           *int     `json:"websearch_top_k,omitempty"`         // 检索条数（0=缺省 5）
}

// GovSettings 治理与通知组的生效视图。
type GovSettings struct {
	ApprovalTimeoutMinutes  int     `json:"approval_timeout_minutes"`
	RequireSeparateApprover bool    `json:"require_separate_approver"`
	FastTrackEnabled        bool    `json:"fast_track_enabled"`
	FastTrackTimeoutMinutes int     `json:"fast_track_timeout_minutes"`
	FastTrackMaxRisk        int     `json:"fast_track_max_risk"`
	ChainAllowExecute       bool    `json:"chain_allow_execute"`
	JudgeEnabled            bool    `json:"judge_enabled"`
	NotifyURL               string  `json:"notify_url"`
	NotifyChannel           string  `json:"notify_channel"`
	NotifyBaseURL           string  `json:"notify_base_url"`
	SessionReports          bool    `json:"session_reports"`
	SessionTimeoutMinutes   int     `json:"session_timeout_minutes"` // 0=关闭会话墙钟
	StepTimeoutSeconds      int     `json:"step_timeout_seconds"`    // 0=不限单环节
	SemanticEnabled         bool    `json:"semantic_enabled"`        // 语义路由层（embedding 未配置时实际旁路）
	SemanticMinScore        float64 `json:"semantic_min_score"`      // 0 视图=缺省 0.5
	WebsearchBaseURL        string  `json:"websearch_base_url"`      // 空=关闭
	WebsearchTopK           int     `json:"websearch_top_k"`
	Overridden              bool    `json:"overridden"`

	// 生效时长（**精确值**；对外视图仍是上面两个整分钟/整秒字段）。
	//
	// 为什么另存精确值：DB 覆盖层是分钟/秒粒度，而**文件基座可以是任意时长**
	// （conf scheduler.session_timeout / step_timeout 是 time.Duration）。
	// 只留整分钟视图，30s 基座会被截断成 0 分钟——而 0 在执行侧语义是
	// 「**关闭**」，于是「30s 上限」被翻成「无上限」。推执行侧必须用精确值。
	sessionTimeout time.Duration
	stepTimeout    time.Duration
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
	SemanticEnabled         bool
	SemanticMinScore        float64
	WebsearchBaseURL        string
	WebsearchTopK           int
	// Operator/OperatorIP 审计归因（批次二百六十六；handler 从请求上下文填入，
	// 服务层不感知 hertz）。空=非 HTTP 路径调用（装配重放等），审计 actor 记 system。
	Operator   string
	OperatorIP string
}

// AttachGovernance 注入治理开关的三个执行侧（run.go 装配完成后一次性）。
func (s *SettingsSvc) AttachGovernance(approvals *approval.ApprovalSvc, sched ChainGovernanceApplier, notifier *common.Notifier) {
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
	// 精确基座时长（推执行侧用）：整分钟/整秒视图只给人看，截断过的值推下去
	// 会把「30s 上限」变成「关闭」——见 GovSettings.sessionTimeout 注释。
	out.sessionTimeout = time.Duration(s.cfg.Scheduler.SessionTimeout)
	out.stepTimeout = time.Duration(s.cfg.Scheduler.StepTimeout)
	// 语义路由层基座：总闸缺省开（semanticEmbedder 同语义——配置不全时实际旁路）；
	// min_score 缺省对齐 scheduler.DefaultSemanticMinScore。
	out.SemanticEnabled = s.cfg.Intent.Semantic.Enabled == nil || *s.cfg.Intent.Semantic.Enabled
	out.SemanticMinScore = s.cfg.Intent.Semantic.MinScore
	if out.SemanticMinScore <= 0 {
		out.SemanticMinScore = 0.5
	}
	out.WebsearchBaseURL = s.cfg.WebSearch.BaseURL
	out.WebsearchTopK = s.cfg.WebSearch.TopK
	if out.WebsearchTopK <= 0 {
		out.WebsearchTopK = 5
	}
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
		g.sessionTimeout = time.Duration(*o.SessionTimeoutMinutes) * time.Minute
	}
	if o.StepTimeoutSeconds != nil {
		g.StepTimeoutSeconds = *o.StepTimeoutSeconds
		g.stepTimeout = time.Duration(*o.StepTimeoutSeconds) * time.Second
	}
	if o.SemanticEnabled != nil {
		g.SemanticEnabled = *o.SemanticEnabled
	}
	if o.SemanticMinScore != nil {
		g.SemanticMinScore = *o.SemanticMinScore
	}
	if o.WebsearchBaseURL != nil {
		g.WebsearchBaseURL = *o.WebsearchBaseURL
	}
	if o.WebsearchTopK != nil {
		g.WebsearchTopK = *o.WebsearchTopK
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
		if err := netguard.CheckURLWith(req.NotifyURL, netguard.Allow{Private: true, Loopback: false}); err != nil {
			return nil, fmt.Errorf("notify_url 被出站守卫拒绝: %w", err)
		}
	}
	// 语义路由与检索（批次二百）：min_score 开区间校验（SetSemanticFace 同律）；
	// websearch 端点同 notify 私网放行语义（自建 SearXNG 通常在内网）。
	if req.SemanticMinScore < 0 || req.SemanticMinScore >= 1 {
		return nil, fmt.Errorf("semantic_min_score 须在 [0,1) 开区间内（0=回落缺省 0.5）")
	}
	if req.WebsearchBaseURL != "" {
		if err := netguard.CheckURLWith(req.WebsearchBaseURL, netguard.Allow{Private: true, Loopback: false}); err != nil {
			return nil, fmt.Errorf("websearch_base_url 被出站守卫拒绝: %w", err)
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
		SemanticEnabled:         &req.SemanticEnabled,
		SemanticMinScore:        &req.SemanticMinScore,
		WebsearchBaseURL:        &req.WebsearchBaseURL,
		WebsearchTopK:           &req.WebsearchTopK,
	}
	buf, err := json.Marshal(overrides)
	if err != nil {
		return nil, err
	}
	if err := repo.PutSetting(ctx, s.db, settingKeyGovernance, string(buf)); err != nil {
		return nil, fmt.Errorf("写治理覆盖层失败: %w", err)
	}
	// 审计留痕（批次二百六十六）：治理覆盖层整体替换是高危管理动作。URL 三键
	//（notify_url/notify_base_url/websearch_base_url）只记非空布尔——webhook URL
	// 常带 key/token 查询参数，原样入审计链等于二次泄漏面。
	actor := req.Operator
	if actor == "" {
		actor = "system"
	}
	s.audit.Record(audit.AuditEntry{
		Actor: actor, Role: "admin", Action: audit.AuditSettingsGovUpdate,
		ResourceType: "setting", ResourceID: settingKeyGovernance, IP: req.OperatorIP,
		Detail: map[string]any{
			"approval_timeout_minutes": req.ApprovalTimeoutMinutes, "require_separate_approver": req.RequireSeparateApprover,
			"fast_track_enabled": req.FastTrackEnabled, "fast_track_timeout_minutes": req.FastTrackTimeoutMinutes,
			"fast_track_max_risk": req.FastTrackMaxRisk, "chain_allow_execute": req.ChainAllowExecute,
			"judge_enabled": req.JudgeEnabled, "notify_channel": req.NotifyChannel,
			"notify_url_set": req.NotifyURL != "", "notify_base_url_set": req.NotifyBaseURL != "",
			"websearch_base_url_set": req.WebsearchBaseURL != "", "websearch_top_k": req.WebsearchTopK,
			"session_reports": req.SessionReports, "session_timeout_minutes": req.SessionTimeoutMinutes,
			"step_timeout_seconds": req.StepTimeoutSeconds, "semantic_enabled": req.SemanticEnabled,
			"semantic_min_score": req.SemanticMinScore,
		},
	})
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
		// 推**精确**时长（不是整分钟/整秒视图）：基座可以是任意时长，截断过的值
		// 推下去会把「30s 上限」变成「关闭」（0=关闭，见 GovSettings 注释）。
		s.applyTimeouts(g.sessionTimeout, g.stepTimeout)
	}
	if s.applyRouting != nil {
		s.applyRouting(g)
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

// CheckRolePolicy 纯判定：允许集空=不限；非空时分配（空分配按不限——角色回落
// 缺省链本就是合法态）必须在集内。违规 400 带指引。
func CheckRolePolicy(label, profile string, allowed []string) error {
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
// 档案名核对），防策略先行指向幽灵档案把换装锁死。operator/ip 审计归因
// （批次二百六十六；handler 从请求上下文填入）。
func (s *SettingsSvc) UpdateModelPolicies(ctx context.Context, set ModelPolicySet, operator, ip string) (ModelPolicySet, error) {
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
	actor := operator
	if actor == "" {
		actor = "system"
	}
	s.audit.Record(audit.AuditEntry{
		Actor: actor, Role: "admin", Action: audit.AuditSettingsModelPolicyUpdate,
		ResourceType: "setting", ResourceID: settingKeyModelPolicy, IP: ip,
		Detail: map[string]any{"fast": set.Fast, "deep": set.Deep, "judge": set.Judge},
	})
	return set, nil
}
