import type { PolicyMode, SessionStatus, StepStatus } from '../domain';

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
