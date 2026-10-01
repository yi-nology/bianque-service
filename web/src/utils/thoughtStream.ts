// buildThoughtStream：跨步骤的思考流视图模型（全局"思维流"数据源）。
// 从事件流抽取全部 reasoning（按事件 id 升序 = 发生序），归附所属环节的 agent slug，
// 孤儿（环节骨架缺失）保留原 payload agent 不丢数据。纯函数。
// deltas：流式增量桶（真流式）——仍在生成中的轮次（权威 reasoning 快照未到，桶未被
// 吸收）合成为尾部的活卡，文本随分片增长实时刷新；权威到达后桶消失、常规卡接管。
import type { StepView } from '../types/api';
import type { WireEvent } from '../types/domain';
import type { DeltaBucket } from '../store/sessionStore';

export interface ThoughtStreamItem {
  key: string; // 事件 id 唯一
  agent: string; // 展示用 agent 名（优先详情骨架的 agent_slug）
  stepId?: number;
  text: string;
  iteration?: number;
  occurredAt: string;
  live?: boolean; // 真流式活卡：分片仍在到达
}

export function buildThoughtStream(
  events: WireEvent[],
  steps: StepView[],
  deltas: Record<string, DeltaBucket> = {},
): ThoughtStreamItem[] {
  const slugByStepId = new Map(steps.map((s) => [s.id, s.agent_slug]));
  const out: ThoughtStreamItem[] = [];
  for (const ev of [...events].sort((a, b) => a.id - b.id)) {
    if (ev.type !== 'reasoning') continue;
    const text = typeof ev.payload?.text === 'string' ? ev.payload.text : '';
    if (!text) continue;
    const payloadAgent = typeof ev.payload?.agent === 'string' ? ev.payload.agent : '';
    const slug = ev.step_id !== undefined ? slugByStepId.get(ev.step_id) : undefined;
    out.push({
      key: String(ev.id),
      agent: slug || payloadAgent || 'agent',
      stepId: ev.step_id,
      text,
      iteration: typeof ev.payload?.iteration === 'number' ? ev.payload.iteration : undefined,
      occurredAt: ev.occurred_at,
    });
  }
  // 活卡：仍在生成中的轮次（权威未到）。挂在尾部，文本随分片实时增长。
  for (const [key, bucket] of Object.entries(deltas)) {
    if (!key.startsWith('reasoning:') || !bucket.text) continue;
    const [, stepPart, itPart] = key.split(':');
    const stepId = Number(stepPart) || undefined;
    const iteration = Number(itPart) || undefined;
    const slug = stepId !== undefined ? slugByStepId.get(stepId) : undefined;
    out.push({
      key: `live:${key}`,
      agent: slug || bucket.agent || 'agent',
      stepId,
      text: bucket.text,
      iteration,
      occurredAt: new Date().toISOString(),
      live: true,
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
