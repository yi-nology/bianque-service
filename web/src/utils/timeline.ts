// buildTimeline：steps[]（权威骨架）+ SSE 事件流（实时语义）→ 纯视图模型时间线。
// 纯函数、无副作用：同一输入必得同一输出，组件层只负责渲染分派。
import type { ApprovalView, SessionView, StepView } from '../types/api';
import type {
  ClarifyOption,
  IntentSlotView,
  ObservationVM,
  RouteTraceNode,
  StepNodeVM,
  TimelineItem,
  UsageDigest,
  VerdictStance,
  WireEvent,
} from '../types/domain';
import { auditNotice, alertNotice, identityViolationNotice, pairingLeakNotice, sessionFinishedNotice } from './noticeText';

// depth≥2 的连续 step_started 折叠为并行专家组（fault-chain 的 4 路子诊断 depth=2；
// workflow 主链步骤 depth=1 保持独立节点）。组标题按父环节语义区分：
// 巡检的并行子采集叫「巡检采集」，故障链子诊断才是「专家会诊」。
const GROUP_MIN_DEPTH = 2;
const PATROL_SLUG = 'workflow/system-patrol';

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function levelOf(ev: WireEvent): 'info' | 'warn' | 'error' {
  return ev.level === 'error' ? 'error' : ev.level === 'warn' ? 'warn' : 'info';
}

// MCP 工具返回信封归一：{"content":[{"type":"text","text":"<内层JSON>"}]} → 剥壳并美化
// 内层 JSON（与后端 executors.parseShellResult / service.parseProbeResult 同族契约）。
// 实弹 2026-09-10：信封转义串直出观测流完全不可读。非契约形态/内层非 JSON 原样返回。
// JSON 美化 + 字符串值内换行还原：JSON.stringify 会把字符串值里的换行转义为字面 \n，
// 运维多行输出（journal 片段/防火墙规则/df 表格）这样展示完全不可读——展示层还原为
// 真实换行（观感优先，不再严格 JSON 语法；真实换行的缩进由调用方容器样式承接）。
function prettyMultiline(obj: unknown): string {
  return JSON.stringify(obj, null, 2).replace(/\\n/g, '\n');
}

export function unwrapToolResult(raw: string): string {
  if (!raw || raw[0] !== '{') return raw;
  try {
    const outer = JSON.parse(raw) as { content?: { text?: unknown }[] };
    const text = outer?.content?.[0]?.text;
    if (typeof text === 'string' && text) {
      try {
        return prettyMultiline(JSON.parse(text));
      } catch {
        return text; // 内层是纯文本（错误说明等）：剥壳保留原文
      }
    }
    return prettyMultiline(outer); // 无信封的合法 JSON：美化透传
  } catch {
    return raw; // 整体非 JSON：原样
  }
}

// 统一报告形态判定（与后端 protocol.reportKeyRe 快速判据同族）：agent 的最终答复就是
// 报告 JSON 本身，引擎会把它作为 text 事件再发一遍——观测流里原样展示只是 JSON dump
// 噪音（实弹 2026-09-10），报告卡/专家报告已结构化渲染，这里跳过。
export function isReportShaped(text: string): boolean {
  const t = text.trimStart();
  return t.startsWith('{') && t.includes('"agent_name"') && t.includes('"conclusion"') && t.includes('"confidence"');
}

// 观测类事件（思考/中间答复/工具/执行命令）→ 视图模型；与调度器 payload 词表同源。
// 导出给 stepTree 复用（树/流两视图同一语义）。
export function obsFromEvent(ev: WireEvent): ObservationVM | null {
  switch (ev.type) {
    case 'reasoning': {
      const text = str(ev.payload?.text);
      return text
        ? { type: 'thought', agent: str(ev.payload?.agent), text, iteration: num(ev.payload?.iteration) }
        : null;
    }
    case 'text': {
      const text = str(ev.payload?.text);
      if (!text || isReportShaped(text)) return null;
      return { type: 'reply', agent: str(ev.payload?.agent), text, iteration: num(ev.payload?.iteration) };
    }
    case 'tool_call':
      return {
        type: 'tool-call',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        args: str(ev.payload?.args),
        iteration: num(ev.payload?.iteration),
        callId: str(ev.payload?.call_id) || undefined,
      };
    case 'tool_result':
      return {
        type: 'tool-result',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        output: unwrapToolResult(str(ev.payload?.result)),
        callId: str(ev.payload?.call_id) || undefined,
        latencyMs: num(ev.payload?.latency_ms),
      };
    case 'execution_dryrun':
    case 'execution_result':
    case 'execution_error':
      return {
        type: 'execution',
        seq: num(ev.payload?.seq) ?? 0,
        cmd: str(ev.payload?.cmd),
        output: str(ev.payload?.output),
        error: str(ev.payload?.error),
        host: str(ev.payload?.host) || undefined,
      };
    default:
      return null;
  }
}

// llm_usage 事件 → 步骤级用量摘要累加（导出给 stepTree 复用）。
export function usageDigestFromEvent(prev: UsageDigest | undefined, ev: WireEvent): UsageDigest {
  const cost = num(ev.payload?.cost_usd) ?? 0;
  const cached = num(ev.payload?.cached_tokens) ?? 0;
  const d: UsageDigest = {
    prompt: (prev?.prompt ?? 0) + (num(ev.payload?.prompt_tokens) ?? 0),
    completion: (prev?.completion ?? 0) + (num(ev.payload?.completion_tokens) ?? 0),
    calls: (prev?.calls ?? 0) + 1,
  };
  if (cached > 0 || (prev?.cached ?? 0) > 0) {
    d.cached = (prev?.cached ?? 0) + cached;
  }
  if (cost > 0 || (prev?.costUsd ?? 0) > 0) {
    d.costUsd = (prev?.costUsd ?? 0) + cost;
  }
  return d;
}

// 归附失败的孤儿观测（缺 step_started 场景）降级为弱化单行。
function obsText(o: ObservationVM): string {
  switch (o.type) {
    case 'thought':
      return `${o.agent || 'agent'} · 思考：${o.text}`;
    case 'reply':
      return `${o.agent || 'agent'} · 中间答复：${o.text}`;
    case 'tool-call':
      return `调用 ${o.tool}${o.args ? `(${o.args})` : ''}${o.agent ? ` · ${o.agent}` : ''}`;
    case 'tool-result':
      return `返回 ${o.tool}：${o.output}${o.agent ? ` · ${o.agent}` : ''}`;
    case 'execution':
      return o.error ? `执行失败 #${o.seq} ${o.cmd}：${o.error}` : `执行 #${o.seq} ${o.cmd}：${o.output}`;
  }
}

// 详情未回包/步骤缺失时的占位骨架（step_started payload 至少带 agent）。
function stubStep(ev: WireEvent): StepView {
  return {
    id: ev.step_id ?? -1,
    agent_slug: str(ev.payload?.agent),
    step_type: 'unknown',
    status: 'running',
    error: '',
    parent_step_id: 0,
    seq: 0,
    depth: num(ev.payload?.depth) ?? 0,
    started_at: '',
    finished_at: '',
  };
}
// approval_requested 的即时占位卡：payload 提供 risk/request_type，全量视图异步补齐。
function placeholderApproval(ev: WireEvent, session: SessionView): ApprovalView {
  return {
    approval_id: str(ev.payload?.approval_id),
    case_id: session.case_id,
    session_id: session.session_id,
    status: 'pending',
    request_type: str(ev.payload?.request_type),
    risk_level: num(ev.payload?.risk_level) ?? 0,
    decision_note: '',
    llm_risk_assessment: '',
    plan_report: '',
    expires_at: '',
    l4_first_at: null,
    decided_by: '',
    decided_at: null,
  };
}

// intent_routed payload.trace[] → 决策树视图模型（后端 scheduler.TraceNode 镜像）。
// 异常形态（非数组/条目缺 label）整棵丢弃——路由卡退化为无树形态，不让坏 payload 炸卡。
function routeTraceFrom(raw: unknown): RouteTraceNode[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const nodes: RouteTraceNode[] = [];
  for (const n of raw) {
    if (typeof n !== 'object' || n === null) continue;
    const o = n as Record<string, unknown>;
    if (typeof o.label !== 'string' || !o.label) continue;
    nodes.push({
      layer: str(o.layer),
      label: o.label,
      hit: o.hit === true,
      winner: o.winner === true || undefined,
      target: str(o.target) || undefined,
      detail: str(o.detail) || undefined,
    });
  }
  return nodes.length > 0 ? nodes : undefined;
}

// intent_routed payload.slots → 槽位视图（后端 scheduler.Slots 镜像）。
// 坏形态（非对象/条目缺 value）逐条丢弃，不炸卡；空集返回 undefined。
function slotsFrom(raw: unknown): Record<string, IntentSlotView> | undefined {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return undefined;
  const out: Record<string, IntentSlotView> = {};
  for (const [key, v] of Object.entries(raw as Record<string, unknown>)) {
    if (typeof v !== 'object' || v === null) continue;
    const o = v as Record<string, unknown>;
    if (typeof o.value !== 'string' || !o.value) continue;
    out[key] = { value: o.value, source: str(o.source), evidence: str(o.evidence) || undefined };
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

// intent_routed payload.options[] → 澄清选项视图（后端 scheduler.ClarifyOption 镜像）。
function clarifyOptionsFrom(raw: unknown): ClarifyOption[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const opts: ClarifyOption[] = [];
  for (const o of raw) {
    if (typeof o !== 'object' || o === null) continue;
    const rec = o as Record<string, unknown>;
    if (typeof rec.label !== 'string' || !rec.label) continue;
    opts.push({ label: rec.label, target: str(rec.target) || undefined });
  }
  return opts.length > 0 ? opts : undefined;
}

export function buildTimeline(
  session: SessionView,
  steps: StepView[],
  events: WireEvent[],
  approvals: Record<string, ApprovalView>,
  report: string | null,
): TimelineItem[] {
  const stepById = new Map(steps.map((s) => [s.id, s]));
  const items: TimelineItem[] = [];
  const nodesByStepId = new Map<number, StepNodeVM>();
  let group: { depth: number; steps: StepNodeVM[] } | null = null;
  let groupObs: ObservationVM[] = [];
  const openGroupIds = new Set<number>();

  const flushGroup = () => {
    if (!group) return;
    if (group.steps.length >= 2) {
      // 父环节取详情骨架（缺骨架时 parent_step_id=0 → 回退「专家会诊」）。
      const parent = stepById.get(group.steps[0].step.parent_step_id);
      const title = parent?.agent_slug === PATROL_SLUG ? '巡检采集' : '专家会诊';
      items.push({ kind: 'step-group', title, depth: group.depth, steps: group.steps, observations: groupObs });
    } else {
      // 单成员组：观测并入该节点，按普通步骤渲染
      const single = group.steps[0];
      single.observations.push(...groupObs);
      items.push({ kind: 'step', node: single });
    }
    group = null;
    groupObs = [];
    openGroupIds.clear();
  };

  // 观测事件归附：开放组成员 → 组合并流；其余步骤 → 节点自带；孤儿 → 弱化单行。
  // 节点缺失但详情骨架有该步骤（如 execute 链路不发 step_started）时就地建卡，保证观测落在正确位置。
  const attachObs = (ev: WireEvent): boolean => {
    const obs = obsFromEvent(ev);
    if (!obs) return false;
    const sid = ev.step_id;
    if (group && sid !== undefined && openGroupIds.has(sid)) {
      groupObs.push(obs);
      return true;
    }
    let node = sid !== undefined ? nodesByStepId.get(sid) : undefined;
    if (!node && sid !== undefined) {
      const step = stepById.get(sid);
      if (step) {
        node = {
          step,
          running: step.status === 'running' || step.status === 'created',
          observations: [],
          usage: usageOf(sid),
          roundUsage: roundUsageByStep.get(sid),
        };
        nodesByStepId.set(sid, node);
        flushGroup();
        items.push({ kind: 'step', node });
      }
    }
    if (node) {
      node.observations.push(obs);
      return true;
    }
    items.push({ kind: 'notice', level: levelOf(ev), text: obsText(obs), subtle: true, ev });
    return true;
  };

  const sorted = [...events].sort((a, b) => a.id - b.id);

  // 用量预扫（llm_usage 按 step_id 汇总，含按 iteration 的轮次细目）：
  // 节点可能在事件循环中晚于 llm_usage 创建（详情骨架建卡），预扫保证任何创建路径都拿得到。
  const usageByStep = new Map<number, UsageDigest>();
  const roundUsageByStep = new Map<number, Record<number, UsageDigest>>();
  for (const ev of sorted) {
    if (ev.type !== 'llm_usage' || ev.step_id === undefined) continue;
    const d = usageDigestFromEvent(usageByStep.get(ev.step_id), ev);
    usageByStep.set(ev.step_id, d);
    const it = num(ev.payload?.iteration);
    if (it !== undefined && it > 0) {
      const m = roundUsageByStep.get(ev.step_id) ?? {};
      m[it] = usageDigestFromEvent(m[it], ev);
      roundUsageByStep.set(ev.step_id, m);
    }
  }
  const usageOf = (sid: number | undefined) =>
    sid !== undefined ? usageByStep.get(sid) : undefined;

  for (const ev of sorted) {
    const sid = ev.step_id;
    switch (ev.type) {
      case 'session_created':
        items.push({ kind: 'session-start', entry: str(ev.payload?.entry), host: str(ev.payload?.host), cluster: str(ev.payload?.cluster), ev });
        break;

      case 'user_input': {
        // 用户消息气泡（多轮对话用户侧显性回显）：queued=运行中注入排队。
        // consumed：其后出现新一轮 session_created → 已续跑。
        // takeover：接管注入（当前轮将以本消息重启，前端即时显示「接管中」）。
        // dropped：其后出现取消终局（steered 除外——接管轮其后必开新一轮）且无新一轮
        //   → 随取消作废（治停止后气泡永久卡「排队中」）。
        flushGroup();
        const queued = ev.payload?.queued === true;
        const takeover = ev.payload?.takeover === true;
        const text = str(ev.payload?.text);
        const consumed = queued && sorted.some((e) => e.type === 'session_created' && e.id > ev.id);
        // removed：用户从队列移除（queue_removed 载荷带前 80 字预览，前缀关联本气泡）。
        const removed =
          queued &&
          sorted.some(
            (e) => e.type === 'queue_removed' && e.id > ev.id && text.startsWith(str(e.payload?.text)),
          );
        const dropped =
          queued &&
          !consumed &&
          !removed &&
          sorted.some(
            (e) =>
              e.id > ev.id &&
              ((e.type === 'session_finished' &&
                e.payload?.status === 'cancelled' &&
                e.payload?.steered !== true) ||
                e.type === 'queue_abandoned'), // 失败/预算尽收尾明示结算（P1-2/P1-4）
          );
        const goalIter = num(ev.payload?.iteration);
        items.push({
          kind: 'user-msg',
          text,
          queued,
          consumed,
          takeover,
          dropped,
          removed,
          goalContinuation: ev.payload?.goal_continuation === true && goalIter !== undefined ? goalIter : undefined,
          ev,
        });
        break;
      }

      case 'intent_routed':
        flushGroup();
        items.push({
          kind: 'intent',
          target: str(ev.payload?.target),
          priority: str(ev.payload?.priority),
          source: str(ev.payload?.source),
          reason: str(ev.payload?.reason),
          question: str(ev.payload?.question),
          slots: slotsFrom(ev.payload?.slots),
          options: clarifyOptionsFrom(ev.payload?.options),
          trace: routeTraceFrom(ev.payload?.trace),
          ev,
        });
        break;

      case 'step_started': {
        if (sid === undefined) break;
        const step = stepById.get(sid);
        const depth = num(ev.payload?.depth) ?? 0;
        const node: StepNodeVM = {
          step: step ?? stubStep(ev),
          running: step ? step.status === 'running' || step.status === 'created' : true,
          observations: [],
          usage: usageOf(sid),
          roundUsage: roundUsageByStep.get(sid),
        };
        nodesByStepId.set(sid, node);
        if (depth >= GROUP_MIN_DEPTH) {
          if (group && group.depth === depth) group.steps.push(node);
          else {
            flushGroup();
            group = { depth, steps: [node] };
          }
          if (group) openGroupIds.add(sid);
        } else {
          flushGroup();
          items.push({ kind: 'step', node });
        }
        break;
      }

      case 'step_finished': {
        // 环节收口：立即置非 running 并补终态（详情重拉 200ms 去抖前 UI 先行收敛）
        if (sid === undefined) break;
        const node = nodesByStepId.get(sid);
        if (!node) break;
        const st = str(ev.payload?.status);
        if (st) node.step = { ...node.step, status: st as StepView['status'] };
        node.running = false;
        break;
      }

      case 'reasoning':
      case 'text':
      case 'tool_call':
      case 'tool_result':
      case 'execution_dryrun':
      case 'execution_result':
      case 'execution_error':
        attachObs(ev);
        break;

      case 'report_validated': {
        // info：把 confidence/证据数挂到对应步骤节点；warn：校验告警出提示条
        const node = sid !== undefined ? nodesByStepId.get(sid) : undefined;
        if (node) {
          const conf = str(ev.payload?.confidence);
          if (conf) node.confidence = conf;
          const evidence = num(ev.payload?.evidence);
          if (evidence !== undefined) node.evidenceCount = evidence;
        } else if (ev.level === 'warn') {
          flushGroup();
          const warns = ev.payload?.warns;
          items.push({
            kind: 'notice',
            level: 'warn',
            text: `报告校验告警：${Array.isArray(warns) ? warns.map(String).join('；') : str(ev.payload?.error) || '输出存在风险点'}`,
            subtle: false,
            ev,
          });
        }
        break;
      }

      case 'verdict_judged': {
        // 结论合议裁决留痕（spec 2026-09-15-verdict-judge-design §8）：成功态带
        // stances/confidence，失败跳过态 skipped=judge_error（卡面灰显按聚合结论输出）。
        flushGroup();
        const p = ev.payload as {
          flow?: string;
          trigger?: string;
          stances?: { agent: string; stance: VerdictStance; reason?: string }[];
          confidence?: string;
          skipped?: string;
          calibration?: string; // 校准钳制标记（批次一百二十八）
          coverage_gap?: string[]; // 漏裁补记报告列表（批次一百二十八）
        };
        items.push({
          kind: 'verdict',
          stances: Array.isArray(p.stances) ? p.stances : [],
          confidence: p.confidence ?? '',
          trigger: typeof p.trigger === 'string' ? p.trigger : undefined,
          calibration: typeof p.calibration === 'string' ? p.calibration : undefined,
          coverageGap: Array.isArray(p.coverage_gap) ? p.coverage_gap.map(String) : undefined,
          ev,
        });
        break;
      }

      case 'goal_set':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'info',
          text: `🎯 目标已绑定：${str(ev.payload?.objective) || '（见会话目标）'}`,
          subtle: false,
          ev,
        });
        break;

      case 'goal_verified':
        flushGroup();
        items.push({
          kind: 'notice',
          level: ev.payload?.passed === true ? 'info' : 'warn',
          text:
            ev.payload?.passed === true
              ? `🎯 目标核验：已达成（第 ${num(ev.payload?.iteration) ?? 0} 轮）`
              : `🎯 目标核验：未达成${str(ev.payload?.next_action) ? `——${str(ev.payload?.next_action)}` : ''}（第 ${num(ev.payload?.iteration) ?? 0} 轮）`,
          subtle: ev.payload?.passed !== true,
          ev,
        });
        break;

      case 'goal_completed':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'info',
          text: `🎯 目标达成，验证器放行收敛（共 ${num(ev.payload?.iteration) ?? 0} 轮）`,
          subtle: false,
          ev,
        });
        break;

      case 'history_compacted':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'info',
          text: `🗜️ 跨轮历史已压缩：摘要 ${num(ev.payload?.summary_chars) ?? 0} 字 + 保留 ${num(ev.payload?.pending_count) ?? 0} 轮结论原文（估算 ${num(ev.payload?.before_tokens) ?? 0} → ${num(ev.payload?.after_tokens) ?? 0} token）`,
          subtle: true,
          ev,
        });
        break;

      case 'clarify_asked':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'info',
          text: `❓ 向你澄清：${str(ev.payload?.question) || str(ev.payload?.keyword) || '需要补充信息'}`,
          subtle: true,
          ev,
        });
        break;

      case 'report_violation':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'warn',
          text: `报告违约：${str(ev.payload?.error) || '输出不合协议，已降级处理'}`,
          subtle: false,
          ev,
        });
        break;

      case 'dispatch_denied':
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'error',
          text: `调度拒绝：${str(ev.payload?.caller)} → ${str(ev.payload?.callee)}：${str(ev.payload?.reason)}`,
          subtle: false,
          ev,
        });
        break;

      case 'approval_requested': {
        flushGroup();
        const aid = str(ev.payload?.approval_id);
        items.push({ kind: 'approval', approval: approvals[aid] ?? placeholderApproval(ev, session) });
        break;
      }

      case 'automation_suggested':
        flushGroup();
        items.push({
          kind: 'automation-suggest',
          draft: {
            title: str(ev.payload?.title),
            entry: str(ev.payload?.entry) || 'patrol',
            input: str(ev.payload?.input),
            host: str(ev.payload?.host),
            cron_hint: str(ev.payload?.cron_hint) || '0 9 * * *',
          },
          ev,
        });
        break;

      case 'operation_audited':
        flushGroup();
        items.push({ kind: 'notice', ...auditNotice(ev), ev });
        break;

      case 'artifact_registered': {
        // 会话产物登记（批次八十六）：版本化交付物卡——同产物多版本各自成卡（带 seq）。
        flushGroup();
        items.push({
          kind: 'artifact',
          artifactID: str(ev.payload?.artifact_id),
          artifactKind: str(ev.payload?.kind) || 'file',
          title: str(ev.payload?.title) || '（未命名产物）',
          seq: Number(ev.payload?.seq) || 1,
          size: Number(ev.payload?.size) || 0,
          ev,
        });
        break;
      }

      case 'alert_received':
        flushGroup();
        items.push({ kind: 'notice', ...alertNotice(ev), ev });
        break;

      case 'tool_identity_violation':
        flushGroup();
        items.push({ kind: 'notice', ...identityViolationNotice(ev), ev });
        break;

      case 'tool_pairing_leak':
        flushGroup();
        items.push({ kind: 'notice', ...pairingLeakNotice(ev), ev });
        break;

      case 'session_finished': {
        flushGroup();
        const finished = sessionFinishedNotice(ev);
        if (finished) items.push({ kind: 'notice', ...finished, ev });
        break;
      }

      default:
        break;
    }
  }
  flushGroup();

  // 兜底：详情里存在但事件流未覆盖的步骤（SSE 回放不可用时）按 id 序补齐
  const missing = [...steps].filter((s) => !nodesByStepId.has(s.id)).sort((a, b) => a.id - b.id);
  for (const s of missing) {
    items.push({
      kind: 'step',
      node: {
        step: s,
        running: s.status === 'running' || s.status === 'created',
        observations: [],
        usage: usageOf(s.id),
        roundUsage: roundUsageByStep.get(s.id),
      },
    });
  }

  // 终态报告（succeeded 且拉取成功）
  if (session.status === 'succeeded' && report) {
    items.push({ kind: 'report', markdown: report });
  }
  return aggregateAuditNotices(collapseRetriedSteps(items));
}

// aggregateAuditNotices 操作审计行聚合（批次一百五十七）：巡检链一次采集产出 20 条
// 「工具调用 → 自动放行」同模板弱化行平铺刷屏（sess-1005-afzbzq9q 实弹）——连续
// auto_proceed 审计段合并为一条带工具计数的汇总；deny/need_human 保持独立显形
//（重要裁决不并入）。单条不合并（保持既有粒度），无法解析工具名的行不并入（防吞）。
const AUDIT_AUTO_RE = /^操作审计：工具调用 (\S+) → 自动放行（([^）]*)）/;

type NoticeItem = Extract<TimelineItem, { kind: 'notice' }>;

function aggregateAuditNotices(items: TimelineItem[]): TimelineItem[] {
  const out: TimelineItem[] = [];
  let run: { tool: string; rule: string; first: NoticeItem }[] = [];
  const flushRun = () => {
    if (run.length > 1) {
      const byTool = new Map<string, number>();
      let rule = '';
      for (const r of run) {
        byTool.set(r.tool, (byTool.get(r.tool) ?? 0) + 1);
        if (!rule) rule = r.rule;
        else if (rule !== r.rule) rule = '混合规则';
      }
      const tools = [...byTool.entries()]
        .sort((a, b) => b[1] - a[1])
        .map(([t, n]) => (n > 1 ? `${t}×${n}` : t));
      out.push({
        kind: 'notice',
        level: 'info',
        subtle: true,
        ev: run[0].first.ev,
        text: `操作审计：${run.length} 次工具调用全部自动放行（${rule}）：${tools.join('、')}`,
      });
    } else if (run.length === 1) {
      out.push(run[0].first);
    }
    run = [];
  };
  for (const it of items) {
    if (it.kind === 'notice' && it.subtle && it.level === 'info') {
      const m = AUDIT_AUTO_RE.exec(it.text);
      if (m) {
        run.push({ tool: m[1], rule: m[2], first: it });
        continue;
      }
    }
    flushRun();
    out.push(it);
  }
  flushRun();
  return out;
}

// collapseRetriedSteps 重试折叠（批次一百五十一）：同 agent 连续 failed 且紧随的后继
// 同 agent 环节 succeeded 时，failed 尝试折叠为成功节点的 retries（计数+各次失败原因）
// 并从主时间线移除——重试失败史不再刷屏（215 实弹：heal-plan 5 连失败把成功轮淹没）。
// 仅折叠 top-level step 项（step-group 内的并行子环节不折叠）；尾部失败无后继成功=
// 真实失败态，保留不折。
function collapseRetriedSteps(items: TimelineItem[]): TimelineItem[] {
  type Ref = { idx: number; agent: string; status: string };
  const stepRefs: Ref[] = [];
  items.forEach((it, idx) => {
    if (it.kind === 'step') stepRefs.push({ idx, agent: it.node.step.agent_slug, status: it.node.step.status });
  });
  const remove = new Set<number>();
  for (let i = 0; i < stepRefs.length; i++) {
    const cur = stepRefs[i];
    if (cur.status !== 'failed') continue;
    // 后继扫描：同 agent failed=连续重试（一并折叠）；不同 agent failed=旁支失败不阻断
    //（其自身按同规则处理）；不同 agent succeeded=本 agent 轮次已推进，停止（跨 agent 不折）
    for (let j = i + 1; j < stepRefs.length; j++) {
      const nxt = stepRefs[j];
      if (nxt.agent !== cur.agent) {
        if (nxt.status === 'failed') continue;
        break;
      }
      if (nxt.status === 'failed') {
        remove.add(stepRefs[j].idx); // 连续失败串：除最后一个外全部折叠（下面统一归并）
        continue;
      }
      if (nxt.status === 'succeeded') {
        remove.add(cur.idx);
      }
      break;
    }
  }
  if (remove.size === 0) return items;
  // 归并：按 agent 聚集被折叠项的失败原因，写入后继成功节点
  const errorsByAgent = new Map<string, string[]>();
  const out: TimelineItem[] = [];
  for (let idx = 0; idx < items.length; idx++) {
    const it = items[idx];
    if (it.kind !== 'step' || !remove.has(idx)) {
      out.push(it);
      continue;
    }
    const agent = it.node.step.agent_slug;
    const err = it.node.step.error || '运行失败（含重试）';
    const list = errorsByAgent.get(agent) ?? [];
    list.push(err);
    errorsByAgent.set(agent, list);
  }
  for (const it of out) {
    if (it.kind !== 'step') continue;
    const errs = errorsByAgent.get(it.node.step.agent_slug);
    if (errs?.length && it.node.step.status === 'succeeded') {
      it.node.retries = { count: errs.length, errors: errs };
    }
  }
  return out;
}

// ── 轮级折叠分段（批次四十一，对标 ZCode ConversationTurnGroup 的 "Worked for Ns"）──
// 把已收尾轮次的工作明细收成一行可展开的摘要，最终报告与用户气泡永远外露。
// 收尾判定用原始 session_finished 事件（成功收尾不产 notice 项，items 里看不见）。

export type RoundStatus = 'succeeded' | 'needs_review' | 'failed' | 'interrupted' | 'live';

export interface RoundSegment {
  kind: 'item' | 'group';
  item?: TimelineItem; // kind=item：独立渲染（用户气泡/会话起点/终态报告——永不折叠）
  items?: TimelineItem[]; // kind=group：轮内工作明细（含收尾项）
  key: string; // 稳定 React key + 展开态索引（首项事件 id 派生）
  status?: RoundStatus; // live=未收尾（进行中/回放尾段）
  count: number; // 工作明细项数
  startedAt?: string;
  endedAt?: string;
  collapsible: boolean; // succeeded/needs_review 默认收合；failed/interrupted 默认展开；live 不可收合
}

function itemTime(it: TimelineItem): string {
  if ('ev' in it) return it.ev?.occurred_at ?? '';
  if ('node' in it) return it.node.step.started_at || it.node.step.finished_at || '';
  return '';
}

function itemKey(it: TimelineItem, idx: number): string {
  if ('ev' in it) return `e${it.ev?.id ?? idx}`;
  if ('node' in it) return `s${it.node.step.id}`;
  return `x${idx}`;
}

function roundStatusOf(finished: WireEvent): RoundStatus {
  const st = typeof finished.payload?.status === 'string' ? finished.payload.status : '';
  if (st === 'failed') return 'failed';
  if (st === 'cancelled' || st === 'timed_out') return 'interrupted';
  if (finished.payload?.needs_review === true) return 'needs_review';
  return 'succeeded';
}

// buildRounds 轮分段：user-msg / session-start / 终态报告独立成段（关键节点外露）；
// 其余工作项滚入当前轮组，session_finished 事件（按 occurred_at 与 items 归并）关闭轮组。
// 异常轮（failed/interrupted）默认展开——错误上下文不该被折叠藏起来（对标 ZCode
// forceOpenHistory）；live 组（无收尾的进行中/回放尾段）恒展开。
export function buildRounds(items: TimelineItem[], finished: WireEvent[]): RoundSegment[] {
  const closers = [...finished].sort((a, b) => (a.occurred_at < b.occurred_at ? -1 : 1));
  const segs: RoundSegment[] = [];
  let group: TimelineItem[] = [];
  let groupKey = '';
  let startedAt: string | undefined;
  let fi = 0;

  const flush = () => {
    if (group.length === 0) return;
    segs.push({
      kind: 'group', items: group, key: `g-${groupKey || `x${segs.length}`}`,
      status: 'live', count: group.length, startedAt, collapsible: false,
    });
    group = [];
    groupKey = '';
    startedAt = undefined;
  };
  const closeWith = (closer: WireEvent) => {
    if (group.length === 0) return; // 空组（连续收尾事件）不产段
    const status = roundStatusOf(closer);
    segs.push({
      kind: 'group', items: group, key: `g-${groupKey || `c${closer.id}`}`,
      status, count: group.length, startedAt, endedAt: closer.occurred_at,
      collapsible: status === 'succeeded' || status === 'needs_review',
    });
    group = [];
    groupKey = '';
    startedAt = undefined;
  };

  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const t = itemTime(it);
    while (fi < closers.length && t !== '' && closers[fi].occurred_at < t) {
      closeWith(closers[fi]);
      fi++;
    }
    if (it.kind === 'user-msg' || it.kind === 'session-start' || it.kind === 'report') {
      flush(); // 关键节点外露：用户气泡/会话起点/终态报告不进折叠组
      segs.push({ kind: 'item', item: it, key: itemKey(it, i), count: 1, collapsible: false });
      continue;
    }
    if (group.length === 0) {
      groupKey = itemKey(it, i);
      startedAt = t || undefined;
    }
    group.push(it);
  }
  // 收尾事件全部结算后，剩余闭合组收掉；仍开放的组（无收尾=进行中/回放尾段）原样保留
  while (fi < closers.length) {
    closeWith(closers[fi]);
    fi++;
  }
  flush();
  return segs;
}
