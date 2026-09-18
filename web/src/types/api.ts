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
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
}

// IDL L44-46
export interface ListSessionsResult {
  sessions: SessionSummary[];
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
}

export interface ListMcpResult {
  servers: McpServerView[];
}

// ── 血缘（完整版规划 Phase C：装配图焦点查询）──
export interface LineageNodeView {
  kind: 'expert' | 'skill' | 'server' | string;
  name: string;
}

export interface LineageEdgeView {
  from: LineageNodeView;
  to: LineageNodeView;
  relation: 'skill' | 'grants' | 'requires_mcp' | string;
}

export interface LineageResult {
  focus: LineageNodeView;
  nodes: LineageNodeView[];
  edges: LineageEdgeView[];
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
  category?: 'credential' | 'connection' | 'service' | string; // 配置中心分组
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

export interface AuditItemView {
  id: number;
  type: string;
  level: string;
  payload: string; // JSON 字符串（服务端已脱敏）
  created_at: string;
}

export interface ListAuditResult {
  items: AuditItemView[];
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

export interface OverviewUsageView {
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  sessions_7d: number;
  since: string; // 7 日窗口起点 RFC3339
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

export interface AuditItemView {
  id: number;
  type: string;
  level: string;
  payload: string; // JSON 字符串直传
  created_at: string;
}

export interface KeyCountView {
  key: string;
  n: number;
}

export interface OverviewView {
  sessions: OverviewSessionsView;
  usage: OverviewUsageView;
  trend: TrendPointView[];
  assets: OverviewAssetsView;
  approvals_pending: number;
  recent_audit: AuditItemView[];
  agent_dist: KeyCountView[]; // 近 7 天专家环节调用 TOP8（柱状图）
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
