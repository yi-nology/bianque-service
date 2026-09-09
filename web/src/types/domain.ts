// 领域词表：状态机/事件类型联合 + SSE 帧形状 + 时间线视图模型。
// 状态词表与后端状态机同源；事件词表与 internal/engine/eventbus/eventbus.go L27-38 同源。
import type { ApprovalView, StepView } from './api';

export type SessionStatus =
  | 'created'
  | 'running'
  | 'waiting_approval'
  | 'succeeded'
  | 'failed'
  | 'timed_out'
  | 'cancelled';

export type StepStatus =
  | 'created'
  | 'running'
  | 'waiting_approval'
  | 'approved'
  | 'rejected'
  | 'expired'
  | 'cancelled'
  | 'succeeded'
  | 'failed';

export type ApprovalStatus = 'pending' | 'approved' | 'rejected' | 'expired' | 'cancelled';

// 事件词表运行时清单：SSE 帧带命名 event 字段，EventSource 需按类型注册监听。
// 与 eventbus.go 词表 + 调度器/执行器附加类型（tool_call/tool_result/execution_*）同源。
export const EVENT_TYPES = [
  'session_created',
  'intent_routed',
  'dispatch_denied',
  'step_started',
  'step_finished',
  'report_validated',
  'report_violation',
  'approval_requested',
  'approval_decided',
  'approval_expired',
  'execution_dryrun',
  'session_finished',
  'reasoning',
  'tool_call',
  'tool_result',
  'execution_result',
  'execution_error',
] as const;

export type EventType = (typeof EVENT_TYPES)[number] | (string & {});

// SSE 帧即 eventbus.Event 的 JSON（internal/engine/eventbus/eventbus.go L14-23）。
export interface WireEvent {
  id: number;
  type: EventType;
  level: 'info' | 'warn' | 'error' | (string & {});
  session_id: string;
  case_id?: string;
  step_id?: number;
  payload?: Record<string, unknown>;
  occurred_at: string;
}

// ── protocol.Report 的 TS 镜像（internal/engine/protocol/report.go L147-170）──

export interface EvidenceVM {
  tool: string;
  snippet: string;
  interpretation: string;
}

export interface RecVM {
  action: string;
  steps: string[];
  requires_execution: boolean;
  requires_approval: boolean;
}

export interface PlanReport {
  agent_name: string;
  domain: string;
  symptom: string;
  conclusion: string;
  evidence?: EvidenceVM[];
  impact?: string;
  recommendation?: RecVM;
  request_type?: string;
  risk?: string;
  rollback?: string;
  rollback_steps?: string[];
  needs_followup?: string[];
  confidence: string;
  summary: string;
}

// ── 时间线视图模型（utils/timeline.ts 的产物）──

// 步骤执行过程的观测记录（思考/工具/执行命令），归附到所属步骤或专家组。
export type ObservationVM =
  | { type: 'thought'; agent: string; text: string }
  | { type: 'tool-call'; agent: string; tool: string; args: string }
  | { type: 'tool-result'; agent: string; tool: string; output: string }
  | { type: 'execution'; seq: number; cmd: string; output: string; error: string };

// 步骤节点：steps[] 提供权威骨架，SSE 补 confidence/证据数/执行过程等运行时语义。
export interface StepNodeVM {
  step: StepView;
  running: boolean;
  confidence?: string;
  evidenceCount?: number;
  observations: ObservationVM[];
}

export type TimelineItem =
  | { kind: 'session-start'; entry: string; host: string; ev: WireEvent }
  | {
      kind: 'intent';
      target: string;
      priority: string;
      source: string;
      reason: string;
      question: string;
      ev: WireEvent;
    }
  | {
      kind: 'step-group';
      title: string;
      depth: number;
      steps: StepNodeVM[];
      observations: ObservationVM[];
    }
  | { kind: 'step'; node: StepNodeVM }
  | { kind: 'approval'; approval: ApprovalView }
  | {
      kind: 'notice';
      level: 'info' | 'warn' | 'error';
      text: string;
      subtle: boolean; // 词表外杂项用弱化样式
      ev: WireEvent;
    }
  | { kind: 'report'; markdown: string };
