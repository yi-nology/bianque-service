// API wire 类型 —— 与 idl/bianque.thrift 一一对应（改 IDL 必须同步改本文件）。
import type {
  ApprovalStatus,
  PolicyMode,
  SessionStatus,
  StepStatus,
} from './domain';

// 信封（biz/router/handlers/middleware.go SuccessResp/Fail 的统一包裹）。
export interface Envelope<T> {
  code: number;
  message: string;
  data: T;
}

// IDL L11-22 + L11-13 用量汇总（llm_usage 事件累加列）
export interface SessionView {
  session_id: string;
  case_id: string;
  owner: string;
  entry: string;
  host: string;
  status: SessionStatus;
  current_step: string;
  title: string;
  final_report: string;
  trace_id: string;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number; // 成本估算（conf llm.pricing；未配价=0）
  pinned_expert?: string; // 粘性锚点（绑定专家；空=自动路由）
  policy_mode?: PolicyMode; // 执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design；缺省 confirm）
  thinking?: string; // 会话级思考档位 auto|on|off（空=auto，P2-4）
  auto_continues?: number; // 已自动续跑轮数（P1-4 预算面）
  goal_status?: string; // 目标驻留状态 active|paused（空=无目标，P3-1）
  cluster?: string; // K8s 诊断目标集群（=kubeconfig 凭证名；空=非集群目标）
  goal_iteration?: number;
  goal_next_action?: string;
  memory_summary?: string; // 跨轮结论压缩摘要（批次三十六；空=尚未折叠过）
  memory_pendings?: number; // 保留近轮结论原文条数
  conv_mode?: 'auto' | 'quick' | 'deep'; // 对话模式（批次三十九；空=auto 智能分诊）
  target_pending?: boolean; // 目标待确认（意图驱动创建反问轮中）
  pending_question?: string; // 目标反问问题文本（批次一百三十八待确认卡）
  pending_options?: string; // 结构化选项 JSON 串（[{label,target}]，空=无卡）
}

// 目标反问待确认卡选项（批次一百三十八；与引擎 ClarifyOption 同形）
export interface PendingTargetOption {
  label: string;
  target?: string;
}

// IDL L24-30 + L7-11 调用树字段 + report（protocol.Report JSON 串；空=未产出）
export interface StepView {
  id: number;
  agent_slug: string;
  step_type: string;
  status: StepStatus;
  error: string;
  report?: string;
  parent_step_id: number; // 0 = 顶层环节
  seq: number;
  depth: number;
  started_at: string; // RFC3339；空=未开始
  finished_at: string; // RFC3339；空=未结束
}

// IDL L33-36
export interface SessionDetail {
  session: SessionView;
  steps: StepView[];
}

// IDL L38-46（用量列与成本估算供列表页摘要展示）
export interface SessionSummary {
  session_id: string;
  case_id: string;
  status: SessionStatus;
  title: string;
  host: string;
  cluster?: string; // K8s 诊断目标集群（=kubeconfig 凭证名；空=主机目标）
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  updated_at?: string; // RFC3339；侧栏会话历史时间分组锚点（缺省=旧服务端，落「更早」）
  target_pending?: boolean; // 目标待确认（意图驱动创建反问轮中）
  pending_question?: string; // 目标反问问题文本（批次一百三十八）
  pending_options?: string; // 结构化选项 JSON 串
}

// IDL L44-46
export interface ListSessionsResult {
  sessions: SessionSummary[];
}

// 设置域（spec 2026-09-20-console-settings-page）：多模型档案 + 角色分配。
// 档案=端点+模型+密钥（密钥只出 set/掩码，永不回明文）；角色各指向一个档案名。
export interface LLMProfile {
  name: string;
  base_url: string;
  api_key_env: string;
  model: string;
  fallback_model: string;
  timeout_seconds: number;
  context_tokens: number;
  max_output_tokens: number;
  api_key_set: boolean;
  api_key_masked: string;
}

export interface LLMRoles {
  fast: string; // 切片/快链：意图分诊/日常问答/聚合
  deep: string; // 深度思考：方案生成/安全审计等强链
  judge: string; // 结论合议裁决
}

export interface ModelPrice {
  input_per_m: number;
  output_per_m: number;
}

export interface LLMSettings {
  profiles: LLMProfile[];
  roles: LLMRoles;
  pricing: Record<string, ModelPrice>; // 生效定价=文件基座⊕覆盖
  mock: boolean;
  overridden: boolean;
}

// LLM 连通性探测结论（直打目标端点，不经 mock 桩）。
export interface LLMProbe {
  ok: boolean;
  latency_ms: number;
  reply?: string;
  error?: string;
}

// 治理与通知组生效视图（审批治理/诊断链与合议/IM 推送；保存即热生效）。
export interface GovernanceSettings {
  session_timeout_minutes: number; // 编排墙钟上限（0=关闭）
  step_timeout_seconds: number; // 单环节 LLM 上限（0=不限）
  approval_timeout_minutes: number;
  require_separate_approver: boolean;
  fast_track_enabled: boolean;
  fast_track_timeout_minutes: number;
  fast_track_max_risk: number;
  chain_allow_execute: boolean;
  judge_enabled: boolean;
  notify_url: string;
  notify_channel: string;
  notify_base_url: string;
  session_reports: boolean;
  overridden: boolean;
}

// IDL L56-59
export interface CreateSessionResult {
  session_id: string;
  case_id: string;
}

// IDL L75-84
export interface InjectInputResult {
  session_id: string;
  status: string;
  /** true=取消句柄未命中，接管降级为排队续跑 */
  degraded: boolean;
}

// IDL CancelSessionView
export interface CancelSessionResult {
  session_id: string;
  status: string;
  /** true=跨副本受理（202 异步生效，P2-1） */
  accepted?: boolean;
}

// 排队输入条目（P2-3 真队列管理面）
export interface QueueItemView {
  input_id: number;
  text: string;
  takeover?: boolean;
  created_at: string;
}

export interface SessionQueueResult {
  session_id: string;
  items?: QueueItemView[];
}

export interface PromoteQueueResult {
  session_id: string;
  status: string;
  /** true=取消句柄未命中，降级排队续跑 */
  degraded?: boolean;
}

export interface SetGoalResult {
  session_id: string;
  status: string;
  iteration: number;
}

export interface CancelGoalResult {
  session_id: string;
  cancelled: boolean;
}

export interface SetThinkingResult {
  session_id: string;
  mode: string;
}

// 手动压缩跨轮记忆（批次三十六；compacted=false=无待折叠材料）
export interface CompactSessionResult {
  compacted: boolean;
  summary: string;
  pending_count: number;
}

// 会话对话模式（批次三十九；auto=智能分诊 quick=快速咨询 deep=深度诊断）
export interface SetSessionModeResult {
  session_id: string;
  mode: string;
}

// IDL L78-93（plan_report / llm_risk_assessment 为 JSON 串，见 utils/planReport.ts）
export interface ApprovalView {
  approval_id: string;
  case_id: string;
  status: ApprovalStatus;
  request_type: string;
  risk_level: number;
  decision_note: string;
  session_id: string;
  llm_risk_assessment: string;
  plan_report: string;
  expires_at: string; // RFC3339
  l4_first_at?: string | null;
  decided_by: string;
  decided_at?: string | null;
  created_at?: string; // RFC3339（列表接口返回；approval_required 事件构造的视图无此字段）
}

// IDL L103-105
export interface DecideResult {
  status: string;
}

// ── 平台化：专家名册（spec 2026-09-10 §5/§6）──
export interface ExpertView {
  slug: string;
  name: string;
  pack: string; // 来源领域包（"_shared"=平台级）
  layer: string;
  kind: string;
  route_priority: string; // 未登记路由为空串
  route_group: string;
  route_keywords: string[];
  domain: string[];
  symptoms: string[];
  route_desc: string;
  enabled: boolean;
  locked: boolean; // 基座锁定（启停接口 403）
  extras?: Record<string, string>; // ui.yaml extra_fields（卡片增强）
  skills?: ExpertSkillView[]; // 有效技能（页面挂摘 > 文件基座）
  file_skills?: string[]; // 文件基座技能名
  overridden?: boolean; // 是否存在页面挂摘覆盖
  grants?: string[]; // 授予的 MCP server（血缘：专家→server）
  chain_refs?: string[]; // 引用本专家的链 slug（包链+启用自定义链；反向血缘）
  runs?: number; // 能力画像：历史执行量（0=无数据）
  success_rate?: number; // 能力画像：成功率 0~1（0=无数据，前端显示 —）
}

export interface ExpertSkillView {
  name: string;
  description: string;
  version?: string;
  maturity?: 'experimental' | 'stable' | 'frozen' | 'deprecated' | string;
  version_required?: string; // 文件基座声明的 semver 区间（空=无约束）
  optional?: boolean; // 文件基座 optional 引用（缺失警告降级）
  provides?: string[]; // 能力标签（仅登记/展示）
}

export interface ListExpertsResult {
  experts: ExpertView[];
  groups: string[];
  all_skills?: ExpertSkillView[]; // 全库技能清单（挂摘选择器）
}

export interface ExpertToggleResult {
  slug: string;
  enabled: boolean;
}

export interface ReloadImpactView {
  type: string; // skill_version_changed|skill_maturity_changed|deprecation|tools_changed|refs_changed
  skill?: string;
  expert?: string;
  server?: string;
  from?: string;
  to?: string;
  used_by?: string[];
  tools_added?: string[];
  tools_removed?: string[];
}

export interface ReloadExpertsResult {
  expert_count: number;
  warnings?: string[];
  impact?: ReloadImpactView[]; // 结构化影响面（相对进程内上一份血缘）
}

// ── 平台化：技能 / MCP 资产盘点（独立管理页）──
export interface SkillMcpDepView {
  server: string;
  tools?: string[];
  min_version?: string; // 对 tool_manifest.version 的契约声明（警告级对账）
}

export interface SkillDeprecatedView {
  replaced_by?: string;
  remove_after?: string; // YYYY-MM-DD
}

export interface SkillView {
  name: string;
  description: string;
  mode: 'static' | 'on_demand' | string;
  source: string; // 来源领域包或 _shared
  used_by: string[];
  version?: string;
  maturity?: 'experimental' | 'stable' | 'frozen' | 'deprecated' | string;
  requires_mcp?: SkillMcpDepView[];
  deprecated?: SkillDeprecatedView | null;
  provides?: string[]; // 能力标签（仅登记/展示）
}

export interface ListSkillsResult {
  skills: SkillView[];
}

export interface SkillModeResult {
  name: string;
  mode: string;
}

export interface ToolRisk {
  name: string;
  level: string; // low|medium|high（注解 readOnly→low/destructive→high/其余 medium）
}

export interface McpServerView {
  name: string;
  command: string;
  enabled: boolean; // 有效状态 = 配置启用 ∧ 运行时未禁用
  overridden?: boolean; // 配置启用但被运行时禁用
  tools: string[];
  granted_by: string[];
  used_by_skills?: string[]; // requires_mcp 反查的技能名（血缘）
  manifest_version?: string; // tool_manifest 契约版本（无清单为空）
  declared_tools?: string[]; // 清单声明面
  undeclared_tools?: string[]; // 显式授予但清单未声明（灰色 Tag）
  // 状态面（批次五十六 B，对标 ZCode /mcp status）
  conf_enabled?: boolean; // 配置层启用
  runtime_enabled?: boolean; // 运行时启停（bq_mcp_toggle）
  status?: string; // connected|failed|disabled|off|unknown
  transport?: string; // stdio|http
  tool_count?: number; // 目录实列工具数（未建连=0）
  last_error?: string; // 最近探活错误内联
  failure_kind?: string; // failed 归类 timeout|connection|protocol|unknown
  tool_risks?: ToolRisk[];
  auth_url?: string; // authorization_required 时的在途授权 URL（按钮跳转）
  has_auth?: boolean; // conf 配置了 OAuth2 授权
}

export interface ListMcpResult {
  servers: McpServerView[];
}

// ── 凭证管理（spec 2026-09-11-credential-plane-design §10；与 idl/bianque.thrift 一一对应）──
export interface FieldDefView {
  name: string;
  title: string;
  kind: 'string' | 'int' | 'bool' | 'enum' | 'secret' | 'secret_multiline' | 'credential_ref' | string;
  required: boolean;
  default?: string;
  options?: string[];
  placeholder?: string;
  help?: string;
  ref_type?: string; // kind=credential_ref 的目标类型
  mask?: 'hidden' | 'fingerprint' | string;
}

export interface CredentialTypeView {
  name: string;
  title: string;
  maturity?: string;
  category?: 'hosts' | 'kubernetes' | 'observability' | 'knowledge' | 'collab' | 'itsm' | 'storage' | string; // 领域分组，空=未分组（归「其他」）
  fields: FieldDefView[];
  testable: boolean;
}

export interface ListCredentialTypesResult {
  types: CredentialTypeView[];
}

export interface CredentialView {
  name: string;
  type: string;
  enabled: boolean;
  masked: Record<string, string>; // 掩码视图，永不回明文
  labels?: string[];
  last_test_at?: string;
  last_test_ok?: boolean;
  has_last_test?: boolean;
  last_test_reason?: string;
  created_at?: string;
  updated_at?: string;
  staged_servers?: string[];
  used_by_packs?: string[]; // requires_credentials 引用该类型的领域包（血缘）
  scope?: string;  // 作用域三档（批次九十四）：global|team|user；空=global
  team_id?: string;
  creator?: string;
}

export interface ListCredentialsResult {
  credentials: CredentialView[];
}

export interface CredentialTestResult {
  supported: boolean; // 类型未声明测试=false
  skipped?: boolean; // 前置守卫不满足（如 mode=local）
  ok: boolean;
  reason?: string;
  latency_ms?: number;
}

export interface CredentialDeleteResult {
  name: string;
  staged_servers?: string[];
}

// AuditItemView 审计行视图（审计页与总览 recent_audit 共用——此前同名定义两份，2026-10-04 收敛）。
export interface AuditItemView {
  id: number;
  type: string;
  level: string;
  payload: string; // JSON 字符串（服务端已脱敏；总览面直传同一视图）
  created_at: string;
}

export interface ListAuditResult {
  items: AuditItemView[];
}

// ── 评测面（批次九十七 G5；admin-only 真实 LLM 额度面，与 idl/eval.thrift 对应）──
export interface EvalSet {
  id: number;
  name: string;
  case_count: number;
  created_by: string;
  created_at: string;
}

export interface EvalRun {
  id: number;
  set_id: number;
  set_name: string;
  status: string;
  total: number;
  done: number;
  route_hits: number;
  note: string;
  created_at: string;
  updated_at: string;
}

export interface EvalCase {
  case_id: string;
  entry: string;
  host: string;
  session_id: string;
  status: string;
  route_hit: boolean;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  error: string;
}

// ── 插件总览（插件化可视化页；与 idl/bianque.thrift 一一对应）──
export interface CredentialRequirementView {
  type: string;
  satisfied: boolean;
}

export interface McpDepView {
  name: string;
  min_version?: string;
}

export interface PluginView {
  name: string;
  dir: string;
  version?: string;
  description?: string;
  api_version: number;
  experts: string[];
  skills: string[];
  chains?: string[]; // 包声明链 slug（门面第四资产）
  mcp_manifests: string[];
  credential_types: string[];
  requires_credentials: CredentialRequirementView[];
  depends_skills: string[];
  depends_mcp: McpDepView[];
  provides_skills: string[];
  provides_experts: string[];
  changelog?: string;
}

export interface ListPluginsResult {
  plugins: PluginView[];
}

// ── 自动化（定时规则；与 idl/bianque.thrift 一一对应，spec 2026-09-11-automation）──
export interface AutomationView {
  id: string;
  title: string;
  enabled: boolean;
  trigger_type: 'cron' | 'run_at' | string;
  cron_expr: string;
  run_at: string; // RFC3339；空=非一次性
  entry: string;
  input: string;
  host: string;
  overlap: string; // skip | parallel
  max_runs: number;
  run_count: number;
  status: string; // active | completed
  next_run_at: string;
  last_run_at: string;
  last_session_id: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  expert_slug?: string; // 绑定执行专家；空=自动路由
  policy_mode?: PolicyMode; // 到点会话执行策略模式；空=confirm
  cluster?: string; // K8s 集群目标（=kubeconfig 凭证名）；空=主机目标
  team_id?: string; // 团队作用域（批次一百零六；空=全局仅 admin 管理）
}

export interface ListAutomationsResult {
  automations: AutomationView[];
}

export interface CreateAutomationResult {
  automation: AutomationView;
}

export interface TriggerAutomationResult {
  session_id: string;
  case_id: string;
}

export interface AutomationRunView {
  id: number;
  automation_id: string;
  fire_ts: string; // 预约锚点 RFC3339；手动触发为空
  manual: boolean;
  status: string; // created | skipped_overlap | failed_enqueue | run_pending
  session_id: string;
  error: string;
  created_at: string;
}

export interface ListAutomationRunsResult {
  runs: AutomationRunView[];
}

export interface CronPreviewResult {
  times: string[];
}

// ── 平台总览（IDL OverviewView，控制台仪表盘）──
export interface TrendPointView {
  date: string; // 本地时区 MM-DD
  sessions: number;
  tokens: number; // prompt+completion 合计
  cost_usd: number;
}

export interface OverviewSessionsView {
  total: number;
  active: number; // created+running
  waiting_approval: number;
  succeeded: number;
  failed: number;
  cancelled: number;
  today: number;
}

// OverviewSessionsExtView 会话可靠性扩展（批次一百五十八，顶层平行键 sessions_ext）。
export interface OverviewSessionsExtView {
  completed: number; // 窗口内终态（succeeded+failed）
  success_rate: number; // 窗口成功率 0-100
  success_rate_prev: number; // 上一同长窗口（同环比）
}

export interface OverviewUsageView {
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  sessions_7d: number;
  since: string; // 窗口起点 RFC3339
}

// OverviewUsageExtView 用量同环比/诊断负荷扩展（批次一百五十八，顶层平行键 usage_ext）。
export interface OverviewUsageExtView {
  sessions_prev: number;
  tokens_prev: number; // prompt+completion 合计
  llm_calls_prev: number;
  cost_usd_prev: number;
  duration_min: number; // 窗口内终态会话时长合计（分钟）
}

// ── 总览洞察面（批次一百五十八；handler 扩展字段，可选/空=取数失败整卡隐藏）──
export interface OverviewLatencyView {
  p50_ms: number;
  p95_ms: number;
  samples: number;
}

export interface OverviewQualityView {
  total: number;
  skipped: number;
  conflicts: number;
  conflict_rate: number;
  high_confidence: number;
}

export interface OverviewFailureBucketView {
  key: string; // budget|timeout|rate_limit|auth|tool_mcp|network|llm|other
  n: number;
}

export interface OverviewFailureDailyView {
  date: string;
  failed: number;
}

export interface OverviewFailuresView {
  total: number;
  buckets: OverviewFailureBucketView[];
  daily: OverviewFailureDailyView[];
}

export interface OverviewAlertItemView {
  severity: string; // critical|warning|info
  host: string;
  title: string;
  status: string;
  session_id: string;
  starts_at: string;
  created_at: string;
}

export interface OverviewAlertsView {
  total: number;
  critical: number;
  warning: number;
  info: number;
  recent: OverviewAlertItemView[];
}

export interface OverviewAssetsView {
  experts_enabled: number;
  experts_total: number;
  skills: number;
  mcp_enabled: number;
  mcp_total: number;
  credentials: number;
  automations_active: number;
  degraded: string[]; // 聚合失败降级的面（该面计 0）
}

export interface KeyCountView {
  key: string;
  n: number;
}

// OverviewLlmView LLM 链路真实形态（mock 诚实化，IDL OverviewLlmView 同名投影）：
// 不配 key 的静默 mock 在总览页常驻显形，杜绝把占位报告当真诊断。
export interface OverviewLlmView {
  mock: boolean;
  model?: string; // 实际缺省链模型名（mock 模式=mock-model）
}

export interface OverviewView {
  sessions: OverviewSessionsView;
  usage: OverviewUsageView;
  trend: TrendPointView[];
  assets: OverviewAssetsView;
  approvals_pending: number;
  recent_audit: AuditItemView[];
  agent_dist: KeyCountView[]; // 近窗口专家环节调用 TOP8（柱状图）
  llm?: OverviewLlmView; // 缺省=旧服务端未下发（状态行不渲染模拟模式提示）
  // 洞察面扩展（批次一百五十八；缺省=旧服务端/取数失败，卡隐藏）
  window_days?: number;
  sessions_ext?: OverviewSessionsExtView;
  usage_ext?: OverviewUsageExtView;
  latency?: OverviewLatencyView | null;
  quality?: OverviewQualityView | null;
  failures?: OverviewFailuresView | null;
  alerts?: OverviewAlertsView | null; // 仅 admin 视角下发
}

// ── 审批列表（跨会话审批中心，IDL ApprovalListView）──
export interface ApprovalListResult {
  items: ApprovalView[];
  total: number;
}

// ── 诊断链模板（spec 2026-09-18-chain-v2-workflow，IDL chain.thrift）──
export interface ChainTemplateView {
  id: string;
  slug: string; // ^workflow/custom/[a-z0-9-]+$（可派发不可路由）
  name: string;
  description: string;
  spec_yaml: string; // ChainDef YAML 文本（编辑面直取直存）
  enabled: boolean;
  node_count: number; // 扁平节点总数（含分支内）
  created_by: string;
  created_at: string;
  updated_at: string;
  team_id?: string; // 团队作用域（批次一百一十六；空=全局）
}

// 链运行历史条目（entry=chain 会话摘要，slug=pinned_expert 查询键）。
export interface ChainRun {
  session_id: string;
  case_id: string;
  status: string;
  title: string;
  host: string;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  updated_at: string; // RFC3339
}

export interface ChainRunsResult {
  runs: ChainRun[];
}

// 保存前校验+结构回显（不落库）：ok=false 时 issues 为逐条问题清单。
export interface ChainValidateResult {
  ok: boolean;
  outline: string;
  issues: string[];
}

// 包声明链 def 只读面（GET /chains/def；slug 不在包链集合 spec_yaml 为空串）
export interface ChainDefGetResult {
  slug: string;
  spec_yaml: string;
}

// 告警→链路由规则（conf.Alert.ChainRoutes 只读面；管理面一期只读）
export interface ChainAlertRoute {
  severity: string; // 空=任意档
  source: string; // 空=任意源
  labels: Record<string, string>; // 全部键值命中才算命中
  chain: string;
  status: 'enabled' | 'disabled' | 'pack' | 'missing' | string;
}

export interface ChainAlertRoutesResult {
  routes: ChainAlertRoute[];
}

// 工具节点试调结果（失败也 200 带 output 呈现）
export interface ChainNodeProbeResult {
  output: string;
}

export interface ListChainsResult {
  chains: ChainTemplateView[];
}

export interface CreateChainResult {
  chain: ChainTemplateView;
}

export interface RunChainResult {
  session_id: string;
}

// ── 插件管理面（批次五十三市场运行时；与 idl/plugin.thrift 对应）──

export interface PluginAdminView {
  name: string;
  source: 'core' | 'market';
  origin?: string;
  version?: string;
  description?: string;
  disabled: boolean;
  experts?: string[];
  fingerprint?: string;
  installed_at?: string;
  dir_present: boolean;
  // 专家级迷你包血缘（bq-markettool install --expert 产物；2026-10-05 批）。
  derived_from?: { pack: string; version: string; expert: string };
  // 源包在位版本 ≠ 派生时版本（源包升级后未重派生）；undefined=源包不在位无法判定。
  derived_stale?: boolean;
}

export interface ListPluginAdminResult {
  plugins: PluginAdminView[];
}

export interface PluginOpResult {
  ok: boolean;
  name: string;
  plugin?: PluginAdminView;
}
