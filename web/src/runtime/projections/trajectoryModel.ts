// 运行轨迹投影模型投影（批次五百五十六 P3-b task-4d2）。
// 实现体由 components/workbench/trajectory/trajectoryModel.ts 原样搬入
// （函数体逐字未动，仅 import 路径适配）；旧模块现为纯 re-export 转调壳。
// 等价性判据 = observationTrajectory.golden.json。
// 运行轨迹投影模型（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §5.2）。
//
// ⭐ 本文件是轨迹的**判定面单源**：事件类型 → kind 的映射、行合并策略、指标口径
// 全部只在这里写一次。组件只做渲染（不得各判一次）。
//
// ⭐ 与 octop 的两处**刻意不同**（octop 实测缺陷，见台账 §8.97.1）：
//   ① **真时间轴**：用事件实测时间（occurred_at）定位，**不按 payload 体积估算
//      时长**（octop 的 duration 模式时长是编的，不可当性能数据）；
//   ② **tool_call 与 tool_result 合成一行**（按 call_id 配对），而不是各占一行
//      ——账本里「工具名」与「工具结果」分开两行会让「调用了几次工具」看不清。
//
// ⭐ 与对话流同源：输入是 sessionStore.events（与左侧时间线**同一份事件**），
// 不自建流 ⇒ 不会出现「对话里已见工具调用、轨迹里还没有」的双源不一致。
import type { WireEvent } from '../../types/domain';
import { num, str } from '../../utils/coerce';

export type TrajectoryKind =
  | 'user'
  | 'assistant'
  | 'tool'
  | 'step'
  | 'approval'
  | 'chain'
  | 'system';

export interface TrajectoryRow {
  /** 稳定 id：合成行用 `__<call_id|step_id>`，普通行用事件 id。 */
  id: string;
  kind: TrajectoryKind;
  /** 实测发生时刻（ms）。 */
  occurredAt: number;
  /** 实测耗时（ms）；无实测则 undefined（**不估算**）。 */
  durationMs?: number;
  title: string;
  detail?: string;
  isError: boolean;
  level: 'info' | 'warn' | 'error';
  agent?: string;
  tool?: string;
  payload?: Record<string, unknown>;
  /** 合成行聚合的事件 id（普通行只有一个）。 */
  eventIds: number[];
}

/** 泳道序号：0=输入/系统，1=模型与环节，2=工具与审批。 */
export type TrajectoryLane = 0 | 1 | 2;

export function laneForKind(kind: TrajectoryKind): TrajectoryLane {
  switch (kind) {
    case 'user':
    case 'system':
      return 0;
    case 'assistant':
    case 'step':
      return 1;
    case 'tool':
    case 'approval':
    case 'chain':
      return 2;
  }
}

/**
 * 事件类型 → kind 的**唯一**映射。
 *
 * 词表来源：web/src/types/domain.ts 的 EVENT_TYPES（与后端 eventbus 词表同源）。
 */
export function classifyEvent(ev: WireEvent): TrajectoryKind {
  switch (ev.type) {
    case 'user_input':
    case 'clarify_asked':
      return 'user';
    case 'reasoning':
    case 'reasoning_delta':
    case 'text':
    case 'text_delta':
    case 'report_delta':
    case 'report_validated':
    case 'report_violation':
    case 'memory_recalled':
    case 'todo_updated':
    case 'llm_usage':
    case 'model_fallback':
      return 'assistant';
    case 'tool_call':
    case 'tool_result':
    case 'execution_result':
    case 'execution_error':
    case 'execution_dryrun':
    case 'operation_audited':
      return 'tool';
    case 'step_started':
    case 'step_finished':
    case 'spawn_started':
    case 'spawn_finished':
      return 'step';
    case 'approval_requested':
    case 'approval_decided':
    case 'approval_expired':
      return 'approval';
    case 'chain_node':
    case 'chain_graph_started':
    case 'chain_graph_completed':
    case 'chain_node_var_unresolved':
    case 'chain_node_retried':
    case 'chain_condition':
    case 'chain_gate_requested':
    case 'chain_parallel':
    case 'chain_execute_blocked':
    case 'notify_skipped':
      return 'chain';
    default:
      return 'system';
  }
}

/** 事件时刻（ms）；解析失败落 0（排序时仍按原顺序稳定）。 */
export function eventTime(ev: WireEvent): number {
  const t = Date.parse(ev.occurred_at ?? ev.created_at ?? '');
  return Number.isFinite(t) ? t : 0;
}

export function titleOf(ev: WireEvent): string {
  const agent = str(ev.payload?.agent);
  const label = str(ev.payload?.label);
  switch (ev.type) {
    case 'user_input':
      return '用户输入';
    case 'clarify_asked':
      return '澄清反问';
    case 'step_started':
      return label ? `环节 · ${label}` : agent ? `环节 · ${agent}` : '环节开始';
    case 'step_finished':
      return label ? `环节收口 · ${label}` : agent ? `环节收口 · ${agent}` : '环节收口';
    case 'tool_call':
      return `调用 ${str(ev.payload?.tool) || '工具'}`;
    case 'tool_result':
      return `返回 ${str(ev.payload?.tool) || '工具'}`;
    case 'execution_result':
    case 'execution_error':
    case 'execution_dryrun':
      return `执行 ${str(ev.payload?.tool) || ''}`.trim();
    case 'approval_requested':
      return '待审批';
    case 'approval_decided':
      return '审批裁决';
    case 'approval_expired':
      return '审批过期';
    case 'chain_node':
      return `链节点 · ${str(ev.payload?.path) || str(ev.payload?.node) || ''}`.trim();
    case 'chain_graph_started':
      return '工作流图开始';
    case 'chain_graph_completed':
      return '工作流图收口';
    case 'reasoning':
    case 'reasoning_delta':
      return '模型思考';
    case 'text':
    case 'text_delta':
      return '模型正文';
    case 'report_delta':
      return '报告增量';
    case 'report_validated':
      return '报告校验通过';
    case 'report_violation':
      return '报告违规';
    case 'llm_usage':
      return '用量结算';
    case 'model_fallback':
      return '模型回落';
    case 'todo_updated':
      return '任务清单更新';
    case 'memory_recalled':
      return '记忆召回';
    case 'operation_audited':
      return '操作审计';
    case 'session_created':
      return '会话创建';
    case 'session_finished':
      return '会话结束';
    case 'intent_routed':
      return '意图路由';
    case 'dispatch_denied':
      return '派发被拒';
    case 'verdict_judged':
      return '结论裁决';
    case 'alert_received':
      return '外部告警';
    case 'turn_started':
      return '本轮开始';
    case 'turn_ended':
      return '本轮结束';
    default:
      // ⚠️ 兜底（批次四百七十二）：此前 default 直接返回 `ev.type` ⇒ 事件名列
      //   露出**内部英文事件名**（实弹：「turn_started」「context_composition」）。
      //   ⇒ ① 先按已知别名表翻成人话；② 仍未知 ⇒ 把 snake_case 拆词成可读短语
      //   （turn_started → 「turn started」），**不再让内部标识直接怼到用户脸上**。
      return humanizeEventType(ev.type);
  }
}

/**
 * 事件类型的人话兜底（批次四百七十二）。
 *
 * 为什么需要：前端 titleOf 的 case 清单是**手写枚举**，后端新增事件类型时
 * 前端不会自动跟上 ⇒ 未覆盖的类型落进 default ⇒ 事件名列显示内部英文标识
 * （实弹：「turn_started」「context_composition」混在中文行里，运维读不懂）。
 * ⇒ ① 别名表覆盖已知的新类型；② 仍未知则拆 snake_case 成词组（至少可读）。
 */
const EVENT_TYPE_ALIASES: Record<string, string> = {
  turn_started: '本轮开始',
  turn_ended: '本轮结束',
  context_composition: '上下文构成',
  report_delta: '报告增量',
  report_validated: '报告校验通过',
  llm_usage: '用量结算',
  intent_routed: '意图路由',
  session_created: '会话创建',
  session_finished: '会话结束',
  step_started: '环节开始',
  step_finished: '环节收口',
  user_input: '用户输入',
  tool_call: '调用工具',
  tool_result: '工具返回',
  reasoning: '模型思考',
  reasoning_delta: '模型思考',
  text: '模型正文',
  text_delta: '模型正文',
};

/** 未知事件类型 → 可读短语（snake_case 拆词；不加空格的中文标识原样保留）。 */
function humanizeEventType(type: string): string {
  const alias = EVENT_TYPE_ALIASES[type];
  if (alias) return alias;
  if (!type) return '事件';
  // 已是中文 ⇒ 原样（内部标识不该是中文，但兜底不破坏内容）。
  if (/[一-龥]/.test(type)) return type;
  return type.replace(/_/g, ' ');
}

function detailOf(ev: WireEvent): string | undefined {
  const p = ev.payload ?? {};
  switch (ev.type) {
    case 'tool_call': {
      const args = str(p.args);
      return args ? args.slice(0, 300) : undefined;
    }
    case 'tool_result': {
      const r = str(p.result);
      return r ? r.slice(0, 300) : undefined;
    }
    case 'approval_requested': {
      const t = str(p.request_type);
      const risk = num(p.risk_level);
      return t ? `${t}${risk !== undefined ? ` · 风险 ${risk}` : ''}` : undefined;
    }
    case 'approval_decided':
    case 'approval_expired':
      return str(p.decision) || str(p.status) || undefined;
    case 'step_finished':
      return str(p.status) || undefined;
    case 'spawn_finished':
      return str(p.status) || undefined;
    case 'chain_node':
      return str(p.status) || str(p.node_type) || undefined;
    case 'chain_node_var_unresolved':
      return str(p.variable) || str(p.field) || undefined;
    case 'dispatch_denied':
      return str(p.reason) || undefined;
    case 'model_fallback':
      return `${str(p.profile) || '档案'} → ${str(p.returned_model) || ''}`.trim();
    default:
      return undefined;
  }
}

/**
 * 事件流 → 轨迹行。
 *
 * 合并规则：
 *   · `tool_call` + `tool_result`（按 payload.call_id）→ 一行，耗时取
 *     tool_result 的**实测** latency_ms（没有就 undefined，不估算）；
 *   · `step_started` + `step_finished`（按 step_id）→ 一行；
 *   · 其余事件各自一行。
 *
 * ⚠️ call_id 缺失时**不合并**（宁可两行也不猜配对——错配会把无关的两条事件
 * 焊成一行，比不分更坏）。
 */
export function buildTrajectoryRows(events: WireEvent[]): TrajectoryRow[] {
  const rows: TrajectoryRow[] = [];
  const byCall = new Map<string, TrajectoryRow>();
  const byStep = new Map<number, TrajectoryRow>();

  for (const ev of events) {
    const kind = classifyEvent(ev);
    const at = eventTime(ev);
    const isError = ev.level === 'error';
    const base: Omit<TrajectoryRow, 'id'> = {
      kind,
      occurredAt: at,
      title: titleOf(ev),
      detail: detailOf(ev),
      isError,
      level: ev.level === 'warn' ? 'warn' : isError ? 'error' : 'info',
      agent: str(ev.payload?.agent) || undefined,
      tool: str(ev.payload?.tool) || undefined,
      payload: ev.payload,
      eventIds: [ev.id],
    };

    if (ev.type === 'tool_call' || ev.type === 'tool_result') {
      const callId = str(ev.payload?.call_id);
      if (callId && byCall.has(callId)) {
        const row = byCall.get(callId)!;
        // 结果事件补齐标题/耗时/错误面（调用事件已有 args 明细）。
        if (ev.type === 'tool_result') {
          row.durationMs = num(ev.payload?.latency_ms) ?? undefined;
          row.isError = isError;
          row.level = isError ? 'error' : row.level;
          const r = str(ev.payload?.result);
          if (r) row.detail = r.slice(0, 300);
        }
        row.eventIds.push(ev.id);
        continue;
      }
      const row: TrajectoryRow = { ...base, id: callId ? `__${callId}` : `e${ev.id}` };
      rows.push(row);
      if (callId) byCall.set(callId, row);
      continue;
    }

    if (ev.type === 'step_started' || ev.type === 'step_finished') {
      const sid = ev.step_id;
      if (sid !== undefined && sid !== null && byStep.has(sid)) {
        const row = byStep.get(sid)!;
        if (ev.type === 'step_finished') {
          row.durationMs = num(ev.payload?.latency_ms) ?? undefined;
          row.isError = isError;
          row.level = isError ? 'error' : row.level;
          const st = str(ev.payload?.status);
          if (st) row.title = `${row.title} · ${st}`;
        }
        row.eventIds.push(ev.id);
        continue;
      }
      const row: TrajectoryRow = { ...base, id: sid !== undefined && sid !== null ? `s${sid}` : `e${ev.id}` };
      rows.push(row);
      if (sid !== undefined && sid !== null) byStep.set(sid, row);
      continue;
    }

    rows.push({ ...base, id: `e${ev.id}` });
  }

  rows.sort((a, b) => a.occurredAt - b.occurredAt || a.eventIds[0] - b.eventIds[0]);
  return rows;
}

export interface TrajectoryMetrics {
  rounds: number;
  steps: number;
  toolCalls: number;
  approvals: number;
  approvalsRejected: number;
  errors: number;
  /** 首事件 → 末事件的墙钟（ms），实测不估算。 */
  spanMs: number;
}

/**
 * 会话指标（口径**单源**，全 UI 只此一处算）。
 *
 * ⚠️ 「步骤数」口径 = distinct step_id 数，**不是**事件总数——octop 同屏两种口径
 * （指标条 steps=事件总数 vs 折叠摘要 steps=distinct request_seq）会让人对不上数。
 */
export function aggregateMetrics(rows: TrajectoryRow[]): TrajectoryMetrics {
  let rounds = 0;
  let toolCalls = 0;
  let approvals = 0;
  let approvalsRejected = 0;
  let errors = 0;
  const stepIds = new Set<string>();
  let first = Number.POSITIVE_INFINITY;
  let last = 0;

  for (const row of rows) {
    if (row.kind === 'user') rounds += 1;
    if (row.kind === 'tool' && row.title.startsWith('调用 ')) toolCalls += 1;
    if (row.kind === 'approval') {
      if (row.title === '待审批') approvals += 1;
      if (row.title === '审批裁决' && /reject|拒绝/i.test(row.detail ?? '')) approvalsRejected += 1;
    }
    if (row.isError) errors += 1;
    if (row.kind === 'step') stepIds.add(row.id);
    if (row.occurredAt > 0) {
      if (row.occurredAt < first) first = row.occurredAt;
      if (row.occurredAt > last) last = row.occurredAt;
    }
  }

  return {
    rounds,
    steps: stepIds.size,
    toolCalls,
    approvals,
    approvalsRejected,
    errors,
    spanMs: Number.isFinite(first) && last > first ? last - first : 0,
  };
}

/** 毫秒 → 人读（1.2s / 340ms）。 */
export function formatSpan(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  const m = Math.floor(ms / 60_000);
  const s = Math.round((ms % 60_000) / 1000);
  return `${m}m${s}s`;
}
