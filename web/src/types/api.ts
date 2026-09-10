// API wire 类型 —— 与 idl/bianque.thrift 一一对应（改 IDL 必须同步改本文件）。
import type {
  ApprovalStatus,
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

// IDL L66-69
export interface InjectInputResult {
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
}

export interface ExpertSkillView {
  name: string;
  description: string;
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

export interface ReloadExpertsResult {
  expert_count: number;
  warnings?: string[];
}

// ── 平台化：技能 / MCP 资产盘点（独立管理页）──
export interface SkillView {
  name: string;
  description: string;
  mode: 'static' | 'on_demand' | string;
  source: string; // 来源领域包或 _shared
  used_by: string[];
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
}

export interface ListMcpResult {
  servers: McpServerView[];
}
