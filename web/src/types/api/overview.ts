import type { AuditItemView } from './audit';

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
