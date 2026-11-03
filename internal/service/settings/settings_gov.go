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

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// ChainGovernanceApplier 诊断链/合议开关的执行侧接缝（scheduler 实现；接口定义在
// 消费侧本包以避免 engine→service 依赖方向问题）。
type ChainGovernanceApplier interface {
	SetGovernance(chainAllowExecute, judgeEnabled bool)
}

// HumanConfirmApplier 审批分离「策略面钳制」的执行侧接缝（session.SessionSvc 实现；
// 接口定义在消费侧本包，避免 settings→session 的具体类型耦合）。
//
// 为什么拆成独立接缝、而不是并进 AttachGovernance：治理主接线在
// run.go 的 attachSettingsRuntime 处完成，而会话服务在其后（setupSessionsPlane）
// 才被创建 ⇒ 装配顺序上「接缝装配」必须晚于会话创建。
type HumanConfirmApplier interface {
	// SetEnforceHumanConfirm 置「人为创建的会话一律收敛 confirm」的钳制开关。
	SetEnforceHumanConfirm(v bool)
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
	ApprovalTimeoutMinutes int `json:"approval_timeout_minutes"`
	// RequireSeparateApprover 审批人≠提审人分离闸（文件基座 ⊕ DB 覆盖）。
	//
	// ⚠️ 该开关**有两个执行面**，本层负责让两面拿到同一个生效值：
	// 决策面（approval.Decide 拦提审人自批）+ 策略面（人为会话强制 confirm，
	// 堵「自选 auto/full 让 system_policy 代批」的绕行）。只推一面 ⇒ 自提自批
	// 从决策面绕到策略面（批次四百七十实查：治理面此前只接决策面）。
	//
	// ⚠️ 开启前先确认部署里有第二个能批的人（详见 internal/conf/config.go 同名字段
	// 的注释：与「仅可决策本人提审」的属主闸互斥 ⇒ 非 admin 提审的审批单在普通
	// 操作者档位下无人可批）。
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
	// OverriddenFields 被 DB 覆盖层钉住的字段名清单（json 键名；批次四百七十一）。
	// 前端据此标出「已覆盖」态——否则「留空保存=回落基座」的回落动作不可感知，
	// 用户无法区分生效值来自文件基座还是 DB 覆盖。空=全部回落基座。
	OverriddenFields []string `json:"overridden_fields"`

	// 生效时长（**精确值**；对外视图仍是上面两个整分钟/整秒字段）。
	//
	// 为什么另存精确值：DB 覆盖层是分钟/秒粒度，而**文件基座可以是任意时长**
	// （conf scheduler.session_timeout / step_timeout 是 time.Duration）。
	// 只留整分钟视图，30s 基座会被截断成 0 分钟——而 0 在执行侧语义是
	// 「**关闭**」，于是「30s 上限」被翻成「无上限」。推执行侧必须用精确值。
	sessionTimeout time.Duration
	stepTimeout    time.Duration
	// 审批/快速档的精确时长（同上理由）：conf Approval.Timeout 可配 30s（测试/低延迟
	// 部署），整分钟视图截断成 0 后「回落基座」推下去的不是 30s 而是不推——
	// 保持旧覆盖值 ⇒ 「回落不回到底」。推执行侧必须用精确值。
	approvalTimeout  time.Duration
	fastTrackTimeout time.Duration
}

// UpdateGovReq 治理覆盖层写入请求（批次四百七十一 三态化）。
//
// 三态语义（与 idl/settings.thrift 的 UpdateGovernanceSettingsReq 对齐）：
// nil = 缺席 ⇒ 回落文件基座该字段（从 DB 覆盖层删除）；显式零值（0/空串/false）=
// 该值本身，写入覆盖层。0 不再兼任「回落」信号——session_timeout=0 的
// 「关闭会话墙钟」语义因此可被显式表达。旧注释「数值 0=回落基座默认」是撒谎
// 死条文（UpdateGovernance 全量写 &req.X ⇒ 恒非 nil ⇒ 回落分支从未执行），
// 且真按它执行会把 0 翻译成默认值、抹掉关墙钟语义。
type UpdateGovReq struct {
	ApprovalTimeoutMinutes  *int
	RequireSeparateApprover *bool
	FastTrackEnabled        *bool
	FastTrackTimeoutMinutes *int
	FastTrackMaxRisk        *int
	ChainAllowExecute       *bool
	JudgeEnabled            *bool
	NotifyURL               *string
	NotifyChannel           *string
	NotifyBaseURL           *string
	SessionReports          *bool
	SessionTimeoutMinutes   *int
	StepTimeoutSeconds      *int
	SemanticEnabled         *bool
	SemanticMinScore        *float64
	WebsearchBaseURL        *string
	WebsearchTopK           *int
	// Operator/OperatorIP 审计归因（批次二百六十六；handler 从请求上下文填入，
	// 服务层不感知 hertz）。空=非 HTTP 路径调用（装配重放等），审计 actor 记 system。
	Operator   string
	OperatorIP string
}

// AttachGovernance 注入治理开关的三个执行侧（run.go 装配完成后一次性）。
func (s *SettingsSvc) AttachGovernance(approvals *approval.ApprovalSvc, sched ChainGovernanceApplier, notifier *common.Notifier) {
	s.approvals, s.sched, s.notifier = approvals, sched, notifier
}

// AttachApprovalSeparation 注入审批分离「策略面钳制」执行侧接缝，并立刻推送当前
// 生效值（文件基座 ⊕ DB 覆盖）。
//
// **为什么必须单独注入**：审批分离闸有两个执行面——
// 决策面（approval.Decide 拦提审人自批）与策略面（人为会话强制 confirm，堵
// 「自选 auto/full 让 system_policy 代批」的绕行）。两者必须拿到**同一个**生效值：
// 只接决策面 ⇒ 自提自批从决策面绕到策略面（approval_svc.go 注释里明确要堵的洞）；
// 只接策略面 ⇒ 提审人自批仍放行。
//
// **为什么是独立方法**：治理主接线（AttachGovernance）在会话服务创建**之前**完成
// （run.go:attachSettingsRuntime 早于 setupSessionsPlane）⇒ 策略面接缝只能在其后补接。
func (s *SettingsSvc) AttachApprovalSeparation(ctx context.Context, applier HumanConfirmApplier) {
	s.sessions = applier
	s.PushApprovalSeparation(ctx)
}

// PushApprovalSeparation 把「审批分离」当前生效值推给两个执行面（决策面 + 策略面）。
// 单独成方法的原因：策略面接缝晚于治理主接线装配 ⇒ 首推必须显式补一次，
// 否则 DB 覆盖层在治理页改开关时会「只改决策面」。
func (s *SettingsSvc) PushApprovalSeparation(ctx context.Context) {
	g, err := s.resolveGov(ctx)
	if err != nil {
		return
	}
	if s.approvals != nil {
		s.approvals.SetRequireSeparateApprover(g.RequireSeparateApprover)
	}
	if s.sessions != nil {
		s.sessions.SetEnforceHumanConfirm(g.RequireSeparateApprover)
	}
}

// govBase 文件基座的治理生效值。
func (s *SettingsSvc) govBase() GovSettings {
	out := GovSettings{
		ApprovalTimeoutMinutes:  int(time.Duration(s.cfg.Approval.Timeout) / time.Minute),
		RequireSeparateApprover: s.cfg.Approval.RequireSeparateApprover,
		FastTrackEnabled:        s.cfg.Approval.FastTrack.Enabled,
		FastTrackMaxRisk:        s.cfg.Approval.FastTrack.MaxRisk,
		ChainAllowExecute:       s.cfg.Chain.AllowExecute,
		JudgeEnabled:            s.cfg.VerdictJudge.JudgeOn(),
		NotifyURL:               s.cfg.Notify.URL,
		NotifyChannel:           s.cfg.Notify.Channel,
		NotifyBaseURL:           s.cfg.Notify.BaseURL,
		SessionReports:          s.cfg.Notify.SessionReportsOn(),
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
	// 审批/快速档同理（批次四百七十二）：conf Approval.Timeout 可配 30s，
	// 整分钟视图截断成 0 后「回落基座」不是推 30s 而是不推（applyGov 旧 >0 守卫），
	// 保持旧覆盖值 ⇒ 回落不回到底。先归一精确值（FastTrack 缺省 5m），
	// 再导出分钟视图（截断只影响显示，行为以精确值为准——同 session/step 取舍）。
	out.approvalTimeout = time.Duration(s.cfg.Approval.Timeout)
	out.fastTrackTimeout = time.Duration(s.cfg.Approval.FastTrack.Timeout)
	if out.fastTrackTimeout <= 0 {
		out.fastTrackTimeout = 5 * time.Minute
	}
	out.FastTrackTimeoutMinutes = int(out.fastTrackTimeout / time.Minute)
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

// fieldNames 覆盖层里被显式钉住的字段名（json 键名，稳定顺序）。
// 只列非 nil 键：三态语义下 nil=已回落基座（覆盖层 omitempty 不存）。
func (o govOverrides) fieldNames() []string {
	var names []string
	for _, kv := range []struct {
		name string
		set  bool
	}{
		{"approval_timeout_minutes", o.ApprovalTimeoutMinutes != nil},
		{"require_separate_approver", o.RequireSeparateApprover != nil},
		{"fast_track_enabled", o.FastTrackEnabled != nil},
		{"fast_track_timeout_minutes", o.FastTrackTimeoutMinutes != nil},
		{"fast_track_max_risk", o.FastTrackMaxRisk != nil},
		{"chain_allow_execute", o.ChainAllowExecute != nil},
		{"judge_enabled", o.JudgeEnabled != nil},
		{"notify_url", o.NotifyURL != nil},
		{"notify_channel", o.NotifyChannel != nil},
		{"notify_base_url", o.NotifyBaseURL != nil},
		{"session_reports", o.SessionReports != nil},
		{"session_timeout_minutes", o.SessionTimeoutMinutes != nil},
		{"step_timeout_seconds", o.StepTimeoutSeconds != nil},
		{"semantic_enabled", o.SemanticEnabled != nil},
		{"semantic_min_score", o.SemanticMinScore != nil},
		{"websearch_base_url", o.WebsearchBaseURL != nil},
		{"websearch_top_k", o.WebsearchTopK != nil},
	} {
		if kv.set {
			names = append(names, kv.name)
		}
	}
	return names
}

// resolveGov 基座 ⊕ 覆盖 → 生效视图。
func (s *SettingsSvc) resolveGov(ctx context.Context) (GovSettings, error) {
	g := s.govBase()
	o, overridden, err := s.loadGovOverrides(ctx)
	if err != nil {
		return g, err
	}
	g.Overridden = overridden
	g.OverriddenFields = o.fieldNames()
	if o.ApprovalTimeoutMinutes != nil {
		g.ApprovalTimeoutMinutes = *o.ApprovalTimeoutMinutes
		g.approvalTimeout = time.Duration(*o.ApprovalTimeoutMinutes) * time.Minute
	}
	if o.RequireSeparateApprover != nil {
		g.RequireSeparateApprover = *o.RequireSeparateApprover
	}
	if o.FastTrackEnabled != nil {
		g.FastTrackEnabled = *o.FastTrackEnabled
	}
	if o.FastTrackTimeoutMinutes != nil {
		g.FastTrackTimeoutMinutes = *o.FastTrackTimeoutMinutes
		g.fastTrackTimeout = time.Duration(*o.FastTrackTimeoutMinutes) * time.Minute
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
	// 三态合并（批次四百七十一）：每字段 nil=缺席⇒回落文件基座（覆盖层不存该键），
	// 非 nil=显式值⇒写覆盖层（含显式 0/空串/false）。旧实现把 &req.X 全量写死 ⇒
	// 保存一次即全部钉在提交值上，「回落基座」分支从未执行（死条文）。
	// 出站守卫只拦**显式提交**的 URL（缺席=回落基座，文件基座是运维本地信任面）。
	// 写面校验拒绝一律 *BizError(400)（批次四百七十四，215 生产实弹）：裸 fmt.Errorf
	// 会被 mw.Fail 拍平成 500 internal server error，裁决文本（唯一可诊断信息）全部
	// 丢失——生产三案例（top_k=0 / min_score=1.5 / channel 空）实测全 500。
	// 出站守卫两处用 WrapBizErrorWithStatus 保 cause 链（错误链优先纪律），
	// Message 含完整裁决文本（mw.Fail 的 400 响应体只写 bizErr.Message）。
	if v := req.NotifyURL; v != nil && *v != "" {
		if err := egress.Callback.Check(*v); err != nil {
			return nil, ekiterrors.WrapBizErrorWithStatus(400, 400,
				fmt.Sprintf("notify_url 被出站守卫拒绝: %v", err), err)
		}
	}
	// 语义路由与检索（批次二百）：min_score 开区间校验（SetSemanticFace 同律）；
	// websearch 端点同 notify 私网放行语义（自建 SearXNG 通常在内网）。
	if v := req.SemanticMinScore; v != nil && (*v < 0 || *v >= 1) {
		return nil, ekiterrors.NewBadRequestError("semantic_min_score 须在 [0,1) 开区间内")
	}
	// 显式值范围校验（批次四百七十二）：这些字段的 0/空串**没有业务语义**
	//（approval=0 是「立即超时」、top_k=0 是「不检索」、notify_channel 空串无频道），
	//「缺省」只属于文件基座（govBase 归一）。写面拒掉，别让下游静默归一
	//（SetFastTrack ≤0→5min / UpdateEndpoint topK>0 / channel 空→wecom）把
	//「显式 0」偷换成缺省值——那正是「0 兼任回落信号」的残留形态。
	// 有真实 0 语义的字段不在此列：session_timeout=0 关墙钟、step_timeout=0 不限、
	// semantic_min_score=0 全命中，写面照收（见上）。
	if v := req.ApprovalTimeoutMinutes; v != nil && (*v < 1 || *v > 1440) {
		return nil, ekiterrors.NewBadRequestError("approval_timeout_minutes 须在 [1,1440]（分钟）")
	}
	if v := req.FastTrackTimeoutMinutes; v != nil && (*v < 1 || *v > 1440) {
		return nil, ekiterrors.NewBadRequestError("fast_track_timeout_minutes 须在 [1,1440]（分钟）")
	}
	if v := req.FastTrackMaxRisk; v != nil && (*v < 1 || *v > 4) {
		return nil, ekiterrors.NewBadRequestError("fast_track_max_risk 须在 [1,4]（风险等级）")
	}
	if v := req.WebsearchTopK; v != nil && (*v < 1 || *v > 20) {
		return nil, ekiterrors.NewBadRequestError("websearch_top_k 须在 [1,20]")
	}
	if v := req.NotifyChannel; v != nil {
		switch *v {
		case "wecom", "dingtalk", "feishu", "raw":
		default:
			return nil, ekiterrors.NewBadRequestError("notify_channel 须为 wecom|dingtalk|feishu|raw 之一")
		}
	}
	if v := req.WebsearchBaseURL; v != nil && *v != "" {
		if err := egress.Search.Check(*v); err != nil {
			return nil, ekiterrors.WrapBizErrorWithStatus(400, 400,
				fmt.Sprintf("websearch_base_url 被出站守卫拒绝: %v", err), err)
		}
	}
	// 覆盖层只存显式提交的字段（指针直拷；govOverrides 的 omitempty 判指针 nil，
	// 显式零值指针会落库）⇒ 缺席字段从覆盖层消失=回落文件基座。
	overrides := govOverrides{
		ApprovalTimeoutMinutes:  req.ApprovalTimeoutMinutes,
		RequireSeparateApprover: req.RequireSeparateApprover,
		FastTrackEnabled:        req.FastTrackEnabled,
		FastTrackTimeoutMinutes: req.FastTrackTimeoutMinutes,
		FastTrackMaxRisk:        req.FastTrackMaxRisk,
		ChainAllowExecute:       req.ChainAllowExecute,
		JudgeEnabled:            req.JudgeEnabled,
		NotifyURL:               req.NotifyURL,
		NotifyChannel:           req.NotifyChannel,
		NotifyBaseURL:           req.NotifyBaseURL,
		SessionReports:          req.SessionReports,
		SessionTimeoutMinutes:   req.SessionTimeoutMinutes,
		StepTimeoutSeconds:      req.StepTimeoutSeconds,
		SemanticEnabled:         req.SemanticEnabled,
		SemanticMinScore:        req.SemanticMinScore,
		WebsearchBaseURL:        req.WebsearchBaseURL,
		WebsearchTopK:           req.WebsearchTopK,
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
		// 值为指针直记：JSON 序列化 null=本次未提交（回落基座），数值=显式值。
		Detail: map[string]any{
			"approval_timeout_minutes": req.ApprovalTimeoutMinutes, "require_separate_approver": req.RequireSeparateApprover,
			"fast_track_enabled": req.FastTrackEnabled, "fast_track_timeout_minutes": req.FastTrackTimeoutMinutes,
			"fast_track_max_risk": req.FastTrackMaxRisk, "chain_allow_execute": req.ChainAllowExecute,
			"judge_enabled": req.JudgeEnabled, "notify_channel": req.NotifyChannel,
			"notify_url_set":         req.NotifyURL != nil && *req.NotifyURL != "",
			"notify_base_url_set":    req.NotifyBaseURL != nil && *req.NotifyBaseURL != "",
			"websearch_base_url_set": req.WebsearchBaseURL != nil && *req.WebsearchBaseURL != "",
			"websearch_top_k":        req.WebsearchTopK,
			"session_reports":        req.SessionReports, "session_timeout_minutes": req.SessionTimeoutMinutes,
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
		// 推精确时长（批次四百七十二）：旧 >0 守卫用整分钟视图——基座 30s 截断成 0
		// ⇒ 不推 ⇒ 保持旧覆盖值（回落不回到底）。精确值恒 >0（写面已拒 0，
		// 基座 0=未配由 SetTimeout 的 d>0 防御跳过）。
		s.approvals.SetTimeout(g.approvalTimeout)
		s.approvals.SetRequireSeparateApprover(g.RequireSeparateApprover)
		s.approvals.SetFastTrack(g.FastTrackEnabled, g.fastTrackTimeout, g.FastTrackMaxRisk)
	}
	// 审批分离·策略面：与决策面**同一个**生效值（治理页改开关 ⇒ 两面同步）。
	// 缺这一行 ⇒ 治理页开了开关只改决策面，策略面仍能自选 auto/full ⇒
	// 自提自批从决策面绕到策略面（applyGov 是热更路径，接缝晚装配时由
	// AttachApprovalSeparation 首推兜底）。
	if s.sessions != nil {
		s.sessions.SetEnforceHumanConfirm(g.RequireSeparateApprover)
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
