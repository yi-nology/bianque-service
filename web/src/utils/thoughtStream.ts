// buildThoughtStream：跨步骤的思考流视图模型（全局"思维流"数据源）。
// 从事件流抽取全部 reasoning（按事件 id 升序 = 发生序），归附所属环节的 agent slug，
// 孤儿（环节骨架缺失）保留原 payload agent 不丢数据。纯函数。
import type { StepView } from '../types/api';
import type { WireEvent } from '../types/domain';

export interface ThoughtStreamItem {
  key: string; // 事件 id 唯一
  agent: string; // 展示用 agent 名（优先详情骨架的 agent_slug）
  stepId?: number;
  text: string;
  iteration?: number;
  occurredAt: string;
}

export function buildThoughtStream(events: WireEvent[], steps: StepView[]): ThoughtStreamItem[] {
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
  return out;
}

// 流内出现过的 agent 清单（保序去重），过滤下拉用。
export function streamAgents(items: ThoughtStreamItem[]): string[] {
  const seen = new Set<string>();
  for (const it of items) seen.add(it.agent);
  return [...seen];
}
