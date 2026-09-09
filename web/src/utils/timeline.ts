// buildTimeline：steps[]（权威骨架）+ SSE 事件流（实时语义）→ 纯视图模型时间线。
// 纯函数、无副作用：同一输入必得同一输出，组件层只负责渲染分派。
import type { ApprovalView, SessionView, StepView } from '../types/api';
import type { ObservationVM, StepNodeVM, TimelineItem, WireEvent } from '../types/domain';

// depth≥2 的连续 step_started 折叠为并行专家组（fault-chain 的 4 路子诊断 depth=2；
// workflow 主链步骤 depth=1 保持独立节点）。
const GROUP_MIN_DEPTH = 2;

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function levelOf(ev: WireEvent): 'info' | 'warn' | 'error' {
  return ev.level === 'error' ? 'error' : ev.level === 'warn' ? 'warn' : 'info';
}

// 观测类事件（思考/工具/执行命令）→ 视图模型；与调度器 payload 词表同源。
function obsFromEvent(ev: WireEvent): ObservationVM | null {
  switch (ev.type) {
    case 'reasoning': {
      const text = str(ev.payload?.text);
      return text ? { type: 'thought', agent: str(ev.payload?.agent), text } : null;
    }
    case 'tool_call':
      return {
        type: 'tool-call',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        args: str(ev.payload?.args),
      };
    case 'tool_result':
      return {
        type: 'tool-result',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        output: str(ev.payload?.result),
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
      };
    default:
      return null;
  }
}

// 归附失败的孤儿观测（缺 step_started 场景）降级为弱化单行。
function obsText(o: ObservationVM): string {
  switch (o.type) {
    case 'thought':
      return `${o.agent || 'agent'} · 思考：${o.text}`;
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
      items.push({ kind: 'step-group', title: '专家会诊', depth: group.depth, steps: group.steps, observations: groupObs });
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
        node = { step, running: step.status === 'running' || step.status === 'created', observations: [] };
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

  for (const ev of sorted) {
    const sid = ev.step_id;
    switch (ev.type) {
      case 'session_created':
        items.push({ kind: 'session-start', entry: str(ev.payload?.entry), host: str(ev.payload?.host), ev });
        break;

      case 'intent_routed':
        flushGroup();
        items.push({
          kind: 'intent',
          target: str(ev.payload?.target),
          priority: str(ev.payload?.priority),
          source: str(ev.payload?.source),
          reason: str(ev.payload?.reason),
          question: str(ev.payload?.question),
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

      case 'reasoning':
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

      case 'session_finished':
        flushGroup();
        if (ev.level === 'error' || ev.payload?.error) {
          items.push({
            kind: 'notice',
            level: 'error',
            text: `会话失败收敛：${str(ev.payload?.error) || '引擎异常终止'}`,
            subtle: false,
            ev,
          });
        }
        break;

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
      node: { step: s, running: s.status === 'running' || s.status === 'created', observations: [] },
    });
  }

  // 终态报告（succeeded 且拉取成功）
  if (session.status === 'succeeded' && report) {
    items.push({ kind: 'report', markdown: report });
  }
  return items;
}
