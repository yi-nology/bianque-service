// 思维流投影（批次五百五十六 P3-b task-4b）：buildThoughtStream 实现体 byte-identical
// 迁入（唯一例外：活卡 occurredAt 回落从 new Date() 改为可注入时钟 now，默认
// () => new Date() 行为等价，测试可冻结）。同时从 store/sessionStore 迁入
// deltaKey/DeltaBucket/ThinkSpan 定义：store 改为从本层 re-export（对外导出不变），
// 投影不引 store ⇒ store⇄投影环解除（utils/thoughtStream 转调本层，不再引 store）。
//
// buildThoughtStream：跨步骤的思考流视图模型（全局"思维流"数据源）。
// 从事件流抽取全部 reasoning（按事件 id 升序 = 发生序），归附所属环节的 agent slug，
// 孤儿（环节骨架缺失）保留原 payload agent 不丢数据。纯函数。
// deltas：流式增量桶（真流式）——仍在生成中的轮次（权威 reasoning 快照未到，桶未被
// 吸收）合成为尾部的活卡，文本随分片增长实时刷新；权威到达后桶消失、常规卡接管。
// thinkSpans：思考窗记账（sessionStore）——分片事件被 applyEvent 拦下不入 events，
// 「这一轮想了多久」只能取自记账；键与 deltaKey 的 reasoning 形态同源。
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';

// 流式增量桶（真流式，reasoning_delta/text_delta 事件落地）：分片按 seq 追加成实况
// 文本；同轮权威整段事件（reasoning/text）到达即整桶吸收——权威是回放/终稿口径，
// 桶只存活于生成过程中。key=`${kind}:${step_id}:${iteration}`，agent 供思维流过滤。
export interface DeltaBucket {
  text: string;
  lastSeq: number;
  agent: string;
}

export function deltaKey(kind: string, stepId: number | undefined, iteration: number): string {
  return `${kind}:${stepId ?? 0}:${iteration}`;
}

// 思考窗记账（思维流耗时口径）：分片事件被 applyEvent 拦下**不入 events**（防裁剪），
// 于是「这一轮想了多久」只能在拦截处顺手记账——首片/末片时刻 + 片数 + 末片事件 id
// （单片时分片自身不占时长，需按 id 顺延到同环节下一条事件）。key 同 deltaKey 的
// reasoning 形态；权威 reasoning 到达只吸收文本桶，本记账保留（回放仍要出耗时）。
export interface ThinkSpan {
  first: string;
  last: string;
  count: number;
  lastId: number;
}

export interface ThoughtStreamItem {
  key: string; // 事件 id 唯一
  agent: string; // 展示用 agent 名（优先详情骨架的 agent_slug）
  stepId?: number;
  text: string;
  iteration?: number;
  occurredAt: string;
  live?: boolean; // 真流式活卡：分片仍在到达
  // 思考窗（同环节同轮次的 reasoning_delta 首片 → 末片）。三轮卡原先共用整步起止，
  // 真机 sess-1009-g4mhfrxy 三张全显「思考 52.0s」；分片窗口才是这一轮想了多久。
  // 无分片（未开流/存量）给 undefined——宁缺勿错，组件不显耗时。
  thinkStart?: string;
  thinkEnd?: string;
  reasoningTokens?: number; // 同轮 llm_usage.reasoning_tokens（有则补 token 数）
}

// 键：reasoning:<step_id>:<iteration>（缺省 step=0 / 轮次=0），与 store 记账同源。
const spanKeyOf = (stepId: number | undefined, iteration: number | undefined): string =>
  deltaKey('reasoning', stepId, iteration ?? 0);

const stepIdOfKey = (k: string): number | undefined => Number(k.split(':')[1]) || undefined;

const RUNNING_STATUS = new Set(['running', 'created']);

export function buildThoughtStream(
  events: WireEvent[],
  steps: StepView[],
  deltas: Record<string, DeltaBucket> = {},
  thinkSpans: Record<string, ThinkSpan> = {},
  // 活卡无思考窗时的当前时刻 fallback；缺省等价旧 new Date()，注入供测试冻结时钟。
  now: () => Date = () => new Date(),
): ThoughtStreamItem[] {
  const sorted = [...events].sort((a, b) => a.id - b.id);
  const slugByStepId = new Map(steps.map((s) => [s.id, s.agent_slug]));
  const stepById = new Map(steps.map((s) => [s.id, s]));

  // 推理 token 取自 llm_usage（正常事件，不经拦截），按（环节，轮次）归附。
  const tokens = new Map<string, number>();
  for (const ev of sorted) {
    if (ev.type !== 'llm_usage') continue;
    const it = typeof ev.payload?.iteration === 'number' ? ev.payload.iteration : 0;
    const rt = typeof ev.payload?.reasoning_tokens === 'number' ? ev.payload.reasoning_tokens : 0;
    if (rt > 0) tokens.set(deltaKey('reasoning', ev.step_id, it), rt);
  }

  // 思考窗终点：多片 → 终点=末片；只有一片时分片自身不占时长，顺延到该片之后的
  // 第一条同环节事件（那才是这一轮真正在「想」的时间）。尚无后续事件（流式进行中）
  // 终点留空——起点保留，组件据此按当前时钟实时计时。
  const thinkEnd = new Map<string, string | undefined>();
  for (const [k, span] of Object.entries(thinkSpans)) {
    thinkEnd.set(
      k,
      span.count > 1
        ? span.last
        : sorted.find((e) => e.step_id === stepIdOfKey(k) && e.id > span.lastId)?.occurred_at,
    );
  }

  const out: ThoughtStreamItem[] = [];
  for (const ev of sorted) {
    if (ev.type !== 'reasoning') continue;
    const text = typeof ev.payload?.text === 'string' ? ev.payload.text : '';
    if (!text) continue;
    const iteration = typeof ev.payload?.iteration === 'number' ? ev.payload.iteration : undefined;
    const payloadAgent = typeof ev.payload?.agent === 'string' ? ev.payload.agent : '';
    const slug = ev.step_id !== undefined ? slugByStepId.get(ev.step_id) : undefined;
    const k = spanKeyOf(ev.step_id, iteration);
    const span = thinkSpans[k];
    out.push({
      key: String(ev.id),
      agent: slug || payloadAgent || 'agent',
      stepId: ev.step_id,
      text,
      iteration,
      occurredAt: ev.occurred_at,
      thinkStart: span?.first,
      thinkEnd: thinkEnd.get(k),
      reasoningTokens: tokens.get(k),
    });
  }
  // 活卡：仍在生成中的轮次（权威未到）。挂在尾部，文本随分片实时增长。
  // 收口兜底（mock/断流形态：分片到了、权威 reasoning 快照永不到达——真机 mock 会话
  // 实弹，卡面会永远停在「未收口」且时钟显示当前墙钟）：环节已收尾时终点取
  // step.finished_at、时钟取末片时刻，读数回到会话真实时间轴。
  for (const [key, bucket] of Object.entries(deltas)) {
    if (!key.startsWith('reasoning:') || !bucket.text) continue;
    const [, stepPart, itPart] = key.split(':');
    const stepId = Number(stepPart) || undefined;
    const iteration = Number(itPart) || undefined;
    const slug = stepId !== undefined ? slugByStepId.get(stepId) : undefined;
    const k = spanKeyOf(stepId, iteration);
    const span = thinkSpans[k];
    const step = stepId !== undefined ? stepById.get(stepId) : undefined;
    const finishedAt = step && step.finished_at && !RUNNING_STATUS.has(step.status) ? step.finished_at : undefined;
    out.push({
      key: `live:${key}`,
      agent: slug || bucket.agent || 'agent',
      stepId,
      text: bucket.text,
      iteration,
      occurredAt: span?.last ?? now().toISOString(),
      live: true,
      thinkStart: span?.first,
      // 终点优先取思考窗（分片窗口才是「想了多久」）；窗口没封口时才回落环节收尾——
      // step.finished_at 是秒级粒度，早于同秒内带微秒的首片会造成倒挂（durationText
      // 倒挂守卫直接判空），所以回落只作兜底。进行中两者皆空 → 组件按当前时钟算。
      thinkEnd: thinkEnd.get(k) ?? finishedAt,
      reasoningTokens: tokens.get(k),
    });
  }
  return out;
}

// 流内出现过的 agent 清单（保序去重），过滤下拉用。
export function streamAgents(items: ThoughtStreamItem[]): string[] {
  const seen = new Set<string>();
  for (const it of items) seen.add(it.agent);
  return [...seen];
}

// 输入对象形态门面：与 buildThoughtStream 同名语义，打包调用点（如其他投影/测试）。
export interface ThoughtInput {
  events: WireEvent[];
  steps: StepView[];
  deltas?: Record<string, DeltaBucket>;
  thinkSpans?: Record<string, ThinkSpan>;
  now?: () => Date;
}

export function thoughtStream(input: ThoughtInput): ThoughtStreamItem[] {
  return buildThoughtStream(input.events, input.steps, input.deltas, input.thinkSpans, input.now);
}
