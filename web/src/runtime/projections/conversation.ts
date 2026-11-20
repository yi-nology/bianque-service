// conversation 投影（批次五百五十六 P3-b）：「对话流条目」的唯一派生点。
//
// 本文件承 `utils/timeline/assemble.ts` 的 `buildTimeline` 实现体（**搬移，非重写**
// ——下方函数体逐字来自旧文件，只有 import 路径与对外签名变化）。
//
// 此前 `buildTimeline` 的实现体在 utils/ 下、调用面却在视图里（EventTimeline 直接
// import 派生工具）⇒ 视图层与派生层耦合，投影单层无从谈起。搬入本目录后：
//   · 视图只读 `runtime/projections` 的投影结果；
//   · 旧 barrel `utils/timeline/index.ts` 的转调壳已于批次 592 删除
//     （调用点直指本层，回归面收窄到新投影内部）。
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type {
  ObservationVM,
  StepNodeVM,
  TimelineItem,
  UsageDigest,
  VerdictStance,
  WireEvent,
} from '../../types/domain';
import { num, str } from '../../utils/coerce';
import { queueStateOf } from './queueState';
import { auditNotice, alertNotice, identityViolationNotice, pairingLeakNotice, sessionFinishedNotice, turnNotice } from '../../utils/noticeText';
import {
  clarifyOptionsFrom,
  guideFrom,
  levelOf,
  obsFromEvent,
  placeholderApproval,
  routeTraceFrom,
  slotsFrom,
  stubStep,
  usageDigestFromEvent,
} from './mappers';
import { aggregateAuditNotices, collapseRetriedSteps, mergeGeneralistShells } from './postprocess';

export interface ConversationInput {
  session: SessionView | null;
  steps: StepView[];
  events: WireEvent[];
  approvals: Record<string, ApprovalView>;
  report: string | null;
}

// depth≥2 的连续 step_started 折叠为并行专家组（fault-chain 的 4 路子诊断 depth=2；
// workflow 主链步骤 depth=1 保持独立节点）。组标题按父环节语义区分：
// 巡检的并行子采集叫「巡检采集」，通用顾问的三棱镜勘探叫「通用评估勘探」，
// 故障链子诊断才是「专家会诊」。
const GROUP_MIN_DEPTH = 2;
const PATROL_SLUG = 'workflow/system-patrol';
const GENERALIST_SLUG = 'platform/generalist';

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

export function conversationItems(input: ConversationInput): TimelineItem[] {
  const { session, steps, events, approvals, report } = input;
  if (!session) return [];
  const stepById = new Map(steps.map((s) => [s.id, s]));
  const items: TimelineItem[] = [];
  const nodesByStepId = new Map<number, StepNodeVM>();
  // spawn 卡配对表（批次二百四十一）：started→卡引用，finished 按 spawn_id 收口。
  const spawnById = new Map<string, Extract<TimelineItem, { kind: 'spawn' }>>();
  let group: { depth: number; steps: StepNodeVM[] } | null = null;
  let groupObs: ObservationVM[] = [];
  const openGroupIds = new Set<number>();

  const flushGroup = () => {
    if (!group) return;
    if (group.steps.length >= 2) {
      // 父环节取详情骨架（缺骨架时 parent_step_id=0 → 回退「专家会诊」）。
      const parent = stepById.get(group.steps[0].step.parent_step_id);
      const title =
        parent?.agent_slug === PATROL_SLUG
          ? '巡检采集'
          : parent?.agent_slug === GENERALIST_SLUG
            ? '通用评估勘探'
            : '专家会诊';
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

  let seenSessionStart = false; // 续跑复活（取消后注入输入开新 case 同 session）会再发 session_created
  for (const ev of sorted) {
    const sid = ev.step_id;
    switch (ev.type) {
      case 'session_created':
        // 首个=真会话起点；其后=续跑起点（sess-1007-xc3h88ps 实弹：一个时间线两个
        // 「会话起点」自相矛盾，续跑分隔标须正名）。
        items.push({ kind: 'session-start', entry: str(ev.payload?.entry), host: str(ev.payload?.host), cluster: str(ev.payload?.cluster), continued: seenSessionStart, ev });
        seenSessionStart = true;
        break;

      case 'user_input': {
        // 用户消息气泡（多轮对话用户侧显性回显）：排队态判定抽单源 queueState.ts
        //（批三百——SessionControls 排队徽标共用同一套判定，勿在此再写一份）。
        flushGroup();
        const q = queueStateOf(ev, sorted);
        const text = str(ev.payload?.text);
        const goalIter = num(ev.payload?.iteration);
        items.push({
          kind: 'user-msg',
          text,
          queued: q.queued,
          consumed: q.consumed,
          takeover: q.takeover,
          dropped: q.dropped,
          removed: q.removed,
          goalContinuation: ev.payload?.goal_continuation === true && goalIter !== undefined ? goalIter : undefined,
          sessionCreator: session.creator, // 批610定时来源徽标（automation: 前缀 → 「由定时任务发送」）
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
          autonomy: str(ev.payload?.autonomy) || undefined,
          slots: slotsFrom(ev.payload?.slots),
          options: clarifyOptionsFrom(ev.payload?.options),
          guide: guideFrom(ev.payload?.guide),
          trace: routeTraceFrom(ev.payload?.trace),
          track: str(ev.payload?.track) || undefined, // 轨道徽标（批 196 R3 字段，批 241 消费）
          ev,
        });
        break;

      case 'spawn_started': {
        // 派工进行式卡（批次二百四十一 R4 笼子四）：started 建卡（running 态），
        // finished 按 spawn_id 配对收口；无配对 started 的存量/丢帧轮按已收口卡显形。
        flushGroup();
        const spawnId = str(ev.payload?.spawn_id);
        const node: Extract<TimelineItem, { kind: 'spawn' }> = {
          kind: 'spawn',
          spawnId,
          caller: str(ev.payload?.caller),
          target: str(ev.payload?.target),
          mode: str(ev.payload?.mode) || 'single',
          detail: str(ev.payload?.detail),
          host: str(ev.payload?.host) || undefined,
          cluster: str(ev.payload?.cluster) || undefined,
          running: true,
          ev,
        };
        items.push(node);
        if (spawnId) spawnById.set(spawnId, node);
        break;
      }

      case 'spawn_finished': {
        const spawnId = str(ev.payload?.spawn_id);
        const node = spawnId ? spawnById.get(spawnId) : undefined;
        const status = str(ev.payload?.status);
        if (node) {
          node.running = false;
          if (status) node.status = status;
          const lat = num(ev.payload?.latency_ms);
          if (lat !== undefined) node.latencyMs = lat;
          const err = str(ev.payload?.error);
          if (err) node.error = err;
        } else {
          // started 缺席（异常流/帧序缺）不静默吞卡——按终态卡显形，payload 自足
          flushGroup();
          const terminal: Extract<TimelineItem, { kind: 'spawn' }> = {
            kind: 'spawn',
            spawnId,
            caller: str(ev.payload?.caller),
            target: str(ev.payload?.target),
            mode: str(ev.payload?.mode) || 'single',
            detail: '',
            running: false,
            status: status || undefined,
            ev,
          };
          items.push(terminal);
        }
        break;
      }

      case 'step_started': {
        if (sid === undefined) break;
        const step = stepById.get(sid);
        const depth = num(ev.payload?.depth) ?? 0;
        const node: StepNodeVM = {
          step: step ?? stubStep(ev),
          running: step ? step.status === 'running' || step.status === 'created' : true,
          label: str(ev.payload?.label) || undefined,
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

      case 'model_fallback':
        // 选模悬空回落（批次二百五十二）：会话档案链已不可用（删除/停用/摘密钥/mock
        // 形态），本轮按缺省链跑——warn 非 subtle，静默换脑不可接受。
        flushGroup();
        items.push({
          kind: 'notice',
          level: 'warn',
          text: `⚠️ 所选模型档案「${str(ev.payload?.profile) || '?'}」已不可用，本轮回落缺省链${str(ev.payload?.returned_model) ? `（${str(ev.payload?.returned_model)}）` : ''}——会话保持原选择，档案恢复即生效`,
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

      case 'report_violation': {
        flushGroup();
        // 编排中断的占位收尾（interrupted 载荷）不是「违约」——用户自己取消却被横幅
        // 「报告违约」指着（sess-1007-xc3h88ps 实弹），按中断说明软化渲染且降弱提示档。
        if (ev.payload?.interrupted === true) {
          const reason = str(ev.payload?.reason) || '用户取消';
          items.push({
            kind: 'notice',
            level: 'warn',
            text: `环节中断（${reason}）：本轮以占位报告收尾，无实际产出`,
            subtle: true,
            ev,
          });
          break;
        }
        items.push({
          kind: 'notice',
          level: 'warn',
          text: `报告违约：${str(ev.payload?.error) || '输出不合协议，已降级处理'}`,
          subtle: false,
          ev,
        });
        break;
      }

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

      case 'turn_started':
      case 'turn_ended': {
        // 轮次括号显形（批三百零一）：批二百八十四轮次硬收口的事件对此前落 default
        // 被静默丢弃——时间线看不出轮的开闭与收口方式（panic/恢复机制/启动对账补记
        // =中断轮语义）。开括号 subtle 低噪、闭括号按 closed_by 分级（turnNotice 单源）。
        flushGroup();
        items.push({ kind: 'notice', ...turnNotice(ev), ev });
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

  // 历史轮结论回归轮组（sess-1007-fqw8ks8r 实弹：session_created 作废尾卡后，上一轮
  // 结论在时间线彻底不可见，多轮对话丢对话语义）：有报告的顶层完结环节，在其 step 项
  // （含子环节块）之后插入 round-report 节点；仅终态会话的最新报告轮不插——该轮结论由
  // 尾部 report 项覆盖，防同文双卡。插入按 step id 降序（后插前面的索引不受影响）。
  const reported = steps
    .filter((s) => !s.parent_step_id && s.status === 'succeeded' && (s.report ?? '').trim() !== '')
    .sort((a, b) => b.id - a.id);
  const tailCovered = session.status === 'succeeded' ? (reported[0]?.id ?? 0) : 0;
  const idxByStep = new Map<number, number>();
  items.forEach((it, i) => {
    if (it.kind === 'step') idxByStep.set(it.node.step.id, i);
  });
  for (const s of reported) {
    if (s.id === tailCovered || !idxByStep.has(s.id)) continue;
    // 跳过直属子环节块（含并行组）：通用轨流程壳的报告卡不得插进壳与子卡之间——
    // mergeGeneralistShells 依赖母子紧邻，插中间会让二百一十五修的「双同貌卡」回归。
    let at = (idxByStep.get(s.id) ?? -1) + 1;
    while (at < items.length) {
      const n = items[at];
      if (n.kind === 'step' && n.node.step.parent_step_id === s.id) {
        at++;
        continue;
      }
      if (n.kind === 'step-group' && n.steps.some((g) => g.step.parent_step_id === s.id)) {
        at++;
        continue;
      }
      break;
    }
    items.splice(at, 0, {
      kind: 'round-report', stepId: s.id, raw: s.report,
      // 结论时刻供渲染层与「后续用户输入」比时序判废弃（不依赖渲染序）。
      at: s.finished_at || s.started_at || '',
    });
  }

  // 终态报告（succeeded 且拉取成功）
  if (session.status === 'succeeded' && report) {
    items.push({ kind: 'report', markdown: report });
  }
  return aggregateAuditNotices(collapseRetriedSteps(mergeGeneralistShells(items)));
}
