// Package service 是扁鹊**业务服务层的稳定门面**（facade）。
//
// # 为什么是门面而不是实现
//
// 2026-10-20 起，业务服务按域拆进子包（alert/approval/chain/credential/identity/
// session/…），每个域一个包、域内高内聚、域间只经显式 import 往来。本文件是
// **对外 API 面**：所有被仓内其它层（run.go 装配面、biz/handler 接入面、
// internal/tooling|openaicompat|markettool|mcpserver|evaltool 工具面）引用的
// 符号，在此以**类型别名 / 函数值别名**原样再导出。
//
// # 手法与理由（与 agent-harness 的 harness_facade.go 同款）
//
// 用**类型别名**（`type ApprovalSvc = approval.ApprovalSvc`）而非包装结构体：
// 别名是**编译期同一类型**，方法集、类型断言、可比较性全部不变——包装结构体
// 会把「同一类型」变成「两个类型」，跨包的类型断言与接口满足关系会静默失效
// （这是门面最经典的坑）。函数用**函数值别名**（`var NewApprovalSvc =
// approval.NewApprovalSvc`）同理：签名与行为逐字继承，不复制签名（复制签名
// 会在上游改签名时留下「门面漏改」的静默偏差）。
//
// # 纪律
//
//   - **子包不得 import 本包**——那会与本文件构成循环依赖；子包之间直接
//     import 彼此（依赖方向由业务域决定，不经门面绕行）。
//   - 门面只做**再导出**，不做任何逻辑：任何「门面里写点逻辑」的做法都会让
//     「实现改了但门面没改」变成看不见的偏差。
//   - 新增业务域时：先在子包实现，再在���文件加一行再导出——**不要**为了省事
//     把实现写回本包（那就等于没拆）。

package service

import (
	"git.enjoye.top/enjoydream/bianque/internal/sandbox"
	"git.enjoye.top/enjoydream/bianque/internal/service/access"
	"git.enjoye.top/enjoydream/bianque/internal/service/alert"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/asset"
	"git.enjoye.top/enjoydream/bianque/internal/service/assetscope"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/automation"
	"git.enjoye.top/enjoydream/bianque/internal/service/chain"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	"git.enjoye.top/enjoydream/bianque/internal/service/eval"
	"git.enjoye.top/enjoydream/bianque/internal/service/expert"
	"git.enjoye.top/enjoydream/bianque/internal/service/hostdiag"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/im"
	"git.enjoye.top/enjoydream/bianque/internal/service/inventory"
	"git.enjoye.top/enjoydream/bianque/internal/service/overview"
	"git.enjoye.top/enjoydream/bianque/internal/service/plugin"
	"git.enjoye.top/enjoydream/bianque/internal/service/pref"
	"git.enjoye.top/enjoydream/bianque/internal/service/project"
	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
	"git.enjoye.top/enjoydream/bianque/internal/service/resourcegraph"
	"git.enjoye.top/enjoydream/bianque/internal/service/rsi"
	"git.enjoye.top/enjoydream/bianque/internal/service/runbook"
	"git.enjoye.top/enjoydream/bianque/internal/service/runner"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"git.enjoye.top/enjoydream/bianque/internal/service/settings"
	"git.enjoye.top/enjoydream/bianque/internal/service/ticket"
	"git.enjoye.top/enjoydream/bianque/internal/service/webhook"
	"git.enjoye.top/enjoydream/bianque/internal/service/workspace"
)

// ── 类型别名（编译期同一类型）──
// AccessTokenSvc 个人访问密钥（0.14.0）：自助签发/列表/撤销 + Bearer 解析。
type AccessTokenSvc = access.Svc

// PrefSvc 助手个人偏好（0.20）：新会话缺省值（规则/思考档/策略档）。
type PrefSvc = pref.Svc

// ProjectSvc 项目空间（0.23）：可见性/CRUD/会话归属校验。
type ProjectSvc = project.Svc

const (
	// AccessTokenDefaultExpiresInDays 密钥缺省有效期（天）。
	AccessTokenDefaultExpiresInDays = access.DefaultExpiresInDays
	// AccessTokenMaxExpiresInDays 密钥最长有效期（天）。
	AccessTokenMaxExpiresInDays = access.MaxExpiresInDays
)

type AlertInput = alert.AlertInput
type AlertLogger = alert.AlertLogger
type AlertRouteInput = alert.AlertRouteInput
type AlertRouteSvc = alert.AlertRouteSvc
type AlertSvc = alert.AlertSvc
type AlertWebhookResult = alert.AlertWebhookResult
type ApprovalSvc = approval.ApprovalSvc
type ArtifactContent = content.ArtifactContent
type ArtifactSvc = content.ArtifactSvc
type ArtifactVersionMeta = content.ArtifactVersionMeta
type ArtifactView = content.ArtifactView
type AttachmentConfig = content.AttachmentConfig
type AttachmentMeta = content.AttachmentMeta
type AttachmentSvc = content.AttachmentSvc
type AssetNlDraft = asset.AssetNlDraft
type AssetSvc = asset.AssetSvc

// 用户资产作用域（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
type AssetScopeSvc = assetscope.Svc
type AssetScopeSurface = assetscope.Surface
type AssetScopeItem = assetscope.Item
type AssetScopeSets = assetscope.Sets
type AssetScopePackInfo = assetscope.PackInfo
type AssetScopeMCPInfo = assetscope.MCPInfo
type AuditEntry = audit.AuditEntry
type AuditForwardConfig = audit.AuditForwardConfig
type AuditSvc = audit.AuditSvc
type AutomationNlDraft = automation.AutomationNlDraft
type AutomationSvc = automation.AutomationSvc
type BaselineSample = content.BaselineSample
type BrainChainHop = content.BrainChainHop
type BrainSvc = content.BrainSvc
type CallbackPayload = alert.CallbackPayload
type CallbackRemediation = alert.CallbackRemediation
type ChainGovernanceApplier = settings.ChainGovernanceApplier
type ChainNlDraft = chain.ChainNlDraft
type ChainPromoteDraft = chain.ChainPromoteDraft
type ChainRouteView = chain.ChainRouteView
type ChainSvc = chain.ChainSvc
type ChainVersionInfo = chain.ChainVersionInfo
type ChainRevisionView = chain.ChainRevisionView
type ChannelInput = im.ChannelInput
type ChannelRow = im.ChannelRow
type CredentialNlDraft = credential.CredentialNlDraft
type CredentialRequirement = inventory.CredentialRequirement
type CredentialRow = credential.CredentialRow
type CredentialSvc = credential.CredentialSvc
type DiagSvc = hostdiag.DiagSvc
type Dispatcher = common.Dispatcher
type EvalSvc = eval.EvalSvc
type ExpertGrantDetail = expert.ExpertGrantDetail
type ExpertRow = expert.ExpertRow
type ExpertSoulRow = expert.ExpertSoulRow
type ExpertSvc = expert.ExpertSvc
type FeedbackSvc = session.FeedbackSvc

type RequirementSvc = requirement.RequirementSvc
type RequirementTriggerInput = requirement.RequirementTriggerInput
type RequirementTriggerRunResult = requirement.RequirementTriggerRunResult
type RequirementTriggerDispatchItem = requirement.RequirementTriggerDispatchItem

// RunnerSvc 执行机器登记面（M3-A）。
type RunnerSvc = runner.RunnerSvc

// SandboxSvc per-run 沙箱生命周期（M3-B1；默认关闭）。
type SandboxSvc = sandbox.Svc
type RunnerCreateInput = runner.CreateInput
type RunnerUpdateInput = runner.UpdateInput
type RunnerView = runner.View

// RSISvc RSI 改进任务生命周期（M5-C1/C2）：状态机推进/必填闸/发布回滚。
type RSISvc = rsi.Svc
type RSICreateInput = rsi.CreateInput
type RSIAdvanceOptions = rsi.AdvanceOptions

type RequirementEnsurer = requirement.Ensurer

type RequirementUpdateInput = requirement.UpdateInput

type RequirementEnsureInput = requirement.EnsureInput
type GovSettings = settings.GovSettings
type HostProbe = hostdiag.HostProbe
type HostSvc = hostdiag.HostSvc

// WorkspaceSvc 控制台工作区面（批次四百五十五）：会话目标主机的远端只读文件视图。
type WorkspaceSvc = workspace.Svc
type ImSvc = im.ImSvc
type Impact = content.Impact
type IngestResult = webhook.IngestResult
type InventorySvc = inventory.InventorySvc
type JiraIssue = ticket.JiraIssue
type LLMCredTarget = credential.LLMCredTarget
type LLMCredentialOption = credential.LLMCredentialOption
type LLMProbe = settings.LLMProbe
type LLMRoles = settings.LLMRoles
type LLMSettings = settings.LLMSettings
type LineageHub = content.LineageHub
type LintResult = common.LintResult
type LoginResult = identity.LoginResult
type LoopbackInjectInput = im.LoopbackInjectInput
type MCPDepView = inventory.MCPDepView
type MCPProbeProvider = inventory.MCPProbeProvider
type MCPStatusProvider = inventory.MCPStatusProvider
type McpGovernanceUpdate = inventory.McpGovernanceUpdate
type McpProbeResult = inventory.McpProbeResult
type McpRow = inventory.McpRow
type McpToolDetail = inventory.McpToolDetail
type MeInfo = identity.MeInfo
type MemoryCandidate = content.MemoryCandidate
type MemoryManualInput = content.MemoryManualInput
type MemorySvc = content.MemorySvc
type ModelOption = settings.ModelOption
type ModelPolicySet = settings.ModelPolicySet
type ModelPrice = settings.ModelPrice
type ModelProfile = settings.ModelProfile
type Notifier = common.Notifier
type Overview = overview.Overview
type OverviewAlertItem = overview.OverviewAlertItem
type OverviewAlerts = overview.OverviewAlerts
type OverviewAssets = overview.OverviewAssets
type OverviewFailureBucket = overview.OverviewFailureBucket
type OverviewFailureDaily = overview.OverviewFailureDaily
type OverviewFailures = overview.OverviewFailures
type OverviewFollowup = overview.OverviewFollowup
type OverviewLLM = overview.OverviewLLM
type OverviewLatency = overview.OverviewLatency
type OverviewQuality = overview.OverviewQuality
type OverviewRouteSource = overview.OverviewRouteSource
type OverviewRouteStats = overview.OverviewRouteStats
type OverviewSessions = overview.OverviewSessions
type OverviewSvc = overview.OverviewSvc
type EfficiencyBucket = overview.EfficiencyBucket
type EfficiencyReport = overview.EfficiencyReport
type ModeCount = overview.ModeCount
type OverviewTrendPoint = overview.OverviewTrendPoint
type OverviewUsage = overview.OverviewUsage
type PluginAdminView = plugin.PluginAdminView

// PluginDiagnostic 插件对账诊断（批597；封闭词表见 internal/service/plugin/reconcile.go DiagCodes）。
type PluginDiagnostic = plugin.PluginDiagnostic
type PluginDerivedFrom = plugin.PluginDerivedFrom
type PluginSvc = plugin.PluginSvc

// PackUserConfigOption 包级用户配置项声明（批598E；类型单源在 internal/agents，
// plugin 包转发别名——biz/handler 映射 schema 面用）。
type PackUserConfigOption = plugin.PackUserConfigOption

// MarketCatalog/MarketEntry 市场目录视图（批598 A 段；biz/handler 消费）。
type MarketCatalog = plugin.MarketCatalog
type MarketEntry = plugin.MarketEntry

// ToolSurface 包级工具授权面（批次四百四十三，供应链透明面）。
type ToolSurface = plugin.ToolSurface
type PluginView = inventory.PluginView
type ProfileView = settings.ProfileView
type RegisterInput = content.RegisterInput
type ResyncResult = credential.ResyncResult
type RunbookSvc = runbook.RunbookSvc
type SessionHistogram = content.SessionHistogram
type SessionSvc = session.SessionSvc
type SettingsSvc = settings.SettingsSvc
type SkillDraft = runbook.SkillDraft
type SkillRow = inventory.SkillRow
type TeamSvc = identity.TeamSvc
type TeamWithMembers = identity.TeamWithMembers
type TestLLMReq = settings.TestLLMReq
type TestResult = credential.TestResult
type TicketPayload = ticket.TicketPayload
type TicketSourceInput = ticket.TicketSourceInput
type TicketSourceSvc = ticket.TicketSourceSvc
type TicketSvc = ticket.TicketSvc
type TicketTarget = ticket.TicketTarget
type TitleSvc = session.TitleSvc
type ToolManifest = common.ToolManifest
type ToolRisk = inventory.ToolRisk
type TypeMeta = credential.TypeMeta
type UpdateGovReq = settings.UpdateGovReq
type UpdateLLMReq = settings.UpdateLLMReq
type UpdateProfileReq = settings.UpdateProfileReq
type UsageCreatorRow = overview.UsageCreatorRow
type UsageDailyRow = overview.UsageDailyRow
type UsageModelRow = overview.UsageModelRow
type UsageReport = overview.UsageReport
type UsageTeamRow = overview.UsageTeamRow
type UserSvc = identity.UserSvc
type Viewer = identity.Viewer

// UserQuery 账号目录查询条件（批次四百四十二：服务端分页 + 关键字过滤）。
type UserQuery = identity.UserQuery

// 被诊断资源知识图谱（批次四百四十八）：节点=被诊断资源（机器/集群）+ 用过它们的
// 专家；边=「在这个资源上跑过这个专家」。
type (
	// ResourceGraph 图谱聚合结果。
	ResourceGraph = resourcegraph.Graph
	// ResourceGraphSvc 被诊断资源图谱服务。
	ResourceGraphSvc = resourcegraph.Svc
)

// NewResourceGraphSvc 构造被诊断资源图谱服务。
var NewResourceGraphSvc = resourcegraph.New

type WebhookFilter = webhook.WebhookFilter
type WebhookSourceInput = webhook.WebhookSourceInput
type WebhookSvc = webhook.WebhookSvc

// ── 函数/变量/常量别名（签名与行为逐字继承）──
var AnonIdentity = identity.AnonIdentity
var BuildLineage = content.BuildLineage
var CanonicalCmdHash = approval.CanonicalCmdHash
var CollectUsedSkills = common.CollectUsedSkills
var CredentialUsageAllowed = credential.CredentialUsageAllowed
var CredentialVisibleTo = credential.CredentialVisibleTo
var EmitSystemEvent = common.EmitSystemEvent
var EntryTeamClaimable = identity.EntryTeamClaimable
var EntryTeamWriteAllowed = identity.EntryTeamWriteAllowed
var ErrInFlight = common.ErrInFlight
var ErrNoPending = common.ErrNoPending
var ErrStaleState = common.ErrStaleState
var InvokeMCPTool = hostdiag.InvokeMCPTool
var IsDuplicateErr = identity.IsDuplicateErr
var KindByExt = content.KindByExt
var LintAssets = common.LintAssets
var MetasOf = content.MetasOf
var MineTeamsOf = identity.MineTeamsOf
var NewAlertRouteSvc = alert.NewAlertRouteSvc
var NewAlertSvc = alert.NewAlertSvc
var NewApprovalSecret = approval.NewApprovalSecret
var NewApprovalSvc = approval.NewApprovalSvc

var NewRequirementSvc = requirement.NewRequirementSvc
var NewRunnerSvc = runner.NewRunnerSvc
var NewRSISvc = rsi.NewSvc

var NewSessionAPIWithRequirements = im.NewSessionAPIWithRequirements
var NewAccessTokenSvc = access.NewSvc
var NewPrefSvc = pref.New
var NewProjectSvc = project.New
var NewArtifactSvc = content.NewArtifactSvc
var NewAssetScopeSvc = assetscope.New
var NewAssetSvc = asset.NewAssetSvc
var NewAttachmentSvc = content.NewAttachmentSvc
var NewAuditSvc = audit.NewAuditSvc
var NewAutomationSvc = automation.NewAutomationSvc

// NewCronPortAdapter 会话侧定时任务五工具的 CronPort adapter（批609；组合根注入 runner
// 内置工具注册表——engine 不依赖 service，经门面再导出）。
var NewCronPortAdapter = automation.NewCronPortAdapter
var NewBrainSvc = content.NewBrainSvc
var NewChainSvc = chain.NewChainSvc
var NewCredentialSvc = credential.NewCredentialSvc
var NewDiagSvc = hostdiag.NewDiagSvc
var NewDispatcher = common.NewDispatcher
var NewEvalSvc = eval.NewEvalSvc
var NewExpertSvc = expert.NewExpertSvc
var NewFeedbackSvc = session.NewFeedbackSvc
var NewHostSvc = hostdiag.NewHostSvc

// NewWorkspaceSvc 工作区服务构造器（批次四百五十五）。
var NewWorkspaceSvc = workspace.New
var NewImSvc = im.NewImSvc

// NewIntakeGateFromConf 入口准入闸装配（批次五百二十五）：legacy 档返回 nil（不装配）。
var NewIntakeGateFromConf = im.NewIntakeGateFromConf
var NewInventorySvc = inventory.NewInventorySvc
var NewLineageHub = content.NewLineageHub
var NewMemorySvc = content.NewMemorySvc
var NewNotifier = common.NewNotifier
var NewOverviewSvc = overview.NewOverviewSvc

// EfficiencySVG / Filename 效能报表 SVG 直出（#21）：handler 只做权限/参数面。
var EfficiencySVG = overview.EfficiencySVG
var EfficiencySVGFilename = overview.EfficiencySVGFilename
var NewPluginSvc = plugin.NewPluginSvc
var NewRunbookSvc = runbook.NewRunbookSvc
var NewSessionAPI = im.NewSessionAPI
var NewSessionSvc = session.NewSessionSvc
var NewSettingsSvc = settings.NewSettingsSvc
var NewTeamSvc = identity.NewTeamSvc
var NewTicketSourceSvc = ticket.NewTicketSourceSvc
var NewTicketSvc = ticket.NewTicketSvc
var NewTitleSvc = session.NewTitleSvc
var NewUserSvc = identity.NewUserSvc
var NewWebhookSvc = webhook.NewWebhookSvc
var NoRedirect = common.NoRedirect
var ParseChainSpec = chain.ParseChainSpec
var PiiRedact = common.PiiRedact
var PiiRedactValue = common.PiiRedactValue
var ProvidesDupWarn = common.ProvidesDupWarn
var PublishEvent = common.PublishEvent
var RandChars = common.RandChars
var RandHex = common.RandHex
var RandToken = common.RandToken
var ReconcileToolContracts = common.ReconcileToolContracts
var SanitizeFilename = content.SanitizeFilename
var StripYAMLFence = common.StripYAMLFence
var TeamRowVisible = identity.TeamRowVisible
var ValidHost = hostdiag.ValidHost
var ValidatePackDeps = common.ValidatePackDeps
var ValidateSessionInput = session.ValidateSessionInput
var ParseUserConfigValues = plugin.ParseUserConfigValues // 批598E：wire 字符串化值 → typed
var ValidateSkillRanges = common.ValidateSkillRanges
var DestructiveTools = common.DestructiveTools
var DiffLineage = content.DiffLineage
var ErrAnchorDrifted = automation.ErrAnchorDrifted
var ErrAssetScopeLocked = assetscope.ErrLockedAsset
var ErrAssetScopeNoUser = assetscope.ErrNoUser
var ErrAssetScopeUnknown = assetscope.ErrUnknownAsset
var ErrAssetScopeUnknownUser = assetscope.ErrUnknownUser
var ErrConfDisabled = inventory.ErrConfDisabled
var ErrCorePlugin = plugin.ErrCorePlugin
var ErrPluginNotFound = plugin.ErrPluginNotFound // 批598E：包用户配置面 404 判定
var ErrLocked = expert.ErrLocked
var ErrUnknownSkill = expert.ErrUnknownSkill
var GoldenExpectRoutes = eval.GoldenExpectRoutes
var HostRe = session.HostRe

const ApprovalL4RiskLevel = approval.L4RiskLevel // 批C4：handler 403 data 的 can_delegate 判据与 svc.Delegate 禁委派校验链同源
const ArtifactKindData = content.ArtifactKindData
const ArtifactKindFile = content.ArtifactKindFile
const ArtifactKindReport = content.ArtifactKindReport
const ArtifactKindScript = content.ArtifactKindScript
const ArtifactReasonExport = content.ArtifactReasonExport
const ArtifactReasonManual = content.ArtifactReasonManual
const ArtifactReasonTool = content.ArtifactReasonTool
const AuditApprovalSettle = audit.AuditApprovalSettle
const AuditAuthLogin = audit.AuditAuthLogin
const AuditAuthLoginFailed = audit.AuditAuthLoginFailed
const AuditAuthOidcLogin = audit.AuditAuthOidcLogin
const AuditAuthPasswordChange = audit.AuditAuthPasswordChange
const AuditAuthRegister = audit.AuditAuthRegister
const AuditCredentialCreate = audit.AuditCredentialCreate
const AuditCredentialDelete = audit.AuditCredentialDelete
const AuditCredentialEnable = audit.AuditCredentialEnable
const AuditCredentialScope = audit.AuditCredentialScope
const AuditCredentialUpdate = audit.AuditCredentialUpdate
const AuditCredentialUse = audit.AuditCredentialUse
const AuditDiagnosticsExport = hostdiag.AuditDiagnosticsExport
const AuditForwardCursorKey = audit.AuditForwardCursorKey
const AuditPluginDisable = audit.AuditPluginDisable
const AuditPluginEnable = audit.AuditPluginEnable
const AuditPluginInstall = audit.AuditPluginInstall
const AuditPluginUninstall = audit.AuditPluginUninstall
const AuditPluginUpgrade = audit.AuditPluginUpgrade
const AuditSettingsGovUpdate = audit.AuditSettingsGovUpdate
const AuditSettingsLLMUpdate = audit.AuditSettingsLLMUpdate
const AuditSettingsModelPolicyUpdate = audit.AuditSettingsModelPolicyUpdate
const AuditTeamCreate = audit.AuditTeamCreate
const AuditTeamDelete = audit.AuditTeamDelete
const AuditTeamMemberAdd = audit.AuditTeamMemberAdd
const AuditTeamMemberDel = audit.AuditTeamMemberDel
const AuditTeamMemberRole = audit.AuditTeamMemberRole
const AuditTeamUpdate = audit.AuditTeamUpdate
const AuditUserErase = audit.AuditUserErase
const AuditUserExport = audit.AuditUserExport
const AuditUserInviteCreate = audit.AuditUserInviteCreate
const AuditUserInviteRevoke = audit.AuditUserInviteRevoke
const AuditUserRoleSet = audit.AuditUserRoleSet
const BizConflictInFlight = common.BizConflictInFlight
const BizConflictNoPending = common.BizConflictNoPending
const BizConflictStaleState = common.BizConflictStaleState
const DefaultInflight = common.DefaultInflight
const KindBinary = content.KindBinary
const KindImage = content.KindImage
const KindText = content.KindText
const MaxCustomInstruction = session.MaxCustomInstruction
const MaxInputLen = session.MaxInputLen
const McpToolUnlimited = inventory.McpToolUnlimited
const NarrativeModelSlug = content.NarrativeModelSlug
const TicketJira = ticket.TicketJira
const TicketPagerDuty = ticket.TicketPagerDuty
const WebhookBodyMaxBytes = webhook.WebhookBodyMaxBytes
