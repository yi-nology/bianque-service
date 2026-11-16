// 时间线性能基准（批次二百九十八，差距审计 P2-10，dsh vitest.web.perf/stress 对标）：
// 千级事件的全量重建路径（obsFromEvent×N + buildRounds + conversationItems）设时间预算
// 防退化——长会话每条 SSE 事件全量重建时间线 VM（值相等 memo 是渲染层缓解，组装层
// 无基准就无防退化门）。预算刻意宽松（秒级）：只拦数量级退化（O(n²) 回归/意外同步
// IO），不拦微优化——机器差异不致假红。
import { describe, expect, it } from 'vitest';
import { buildRounds } from '../../runtime/projections/observationRounds';
import { conversationItems } from '../../runtime/projections';
import { obsFromEvent } from '../../runtime/projections/mappers';
import type { ObservationVM, WireEvent } from '../../types/domain';

const N = 1000;
const BUDGET_MS = 2000; // 宽松预算：千级事件组装应在百毫秒级，2s 只拦数量级退化

function synthEvents(n: number): WireEvent[] {
  const out: WireEvent[] = [];
  for (let i = 0; i < n; i++) {
    const kind = i % 3;
    out.push({
      id: i + 1,
      session_id: 's1',
      step_id: i % 20 === 0 ? undefined : Math.floor(i / 20) + 1,
      type: kind === 0 ? 'reasoning' : kind === 1 ? 'tool_result' : 'text',
      level: 'info',
      payload:
        kind === 0
          ? { agent: 'a', text: '思考'.repeat(20), iteration: 1 }
          : kind === 1
            ? { agent: 'a', tool: 'get_logs', result: '输出'.repeat(50), latency_ms: 5 }
            : { agent: 'a', text: '答复'.repeat(10), iteration: 1 },
      occurred_at: '2026-10-11T00:00:00Z',
    } as unknown as WireEvent);
  }
  return out;
}

describe('时间线组装性能基准', () => {
  it(`千级事件映射+分轮+组装 ≤ ${BUDGET_MS}ms`, () => {
    const events = synthEvents(N);
    const t0 = performance.now();
    const obs: ObservationVM[] = [];
    for (const ev of events) {
      const o = obsFromEvent(ev);
      if (o) obs.push(o);
    }
    const rounds = buildRounds(obs);
    const items = conversationItems({
      session: { id: 's1', status: 'succeeded' } as never,
      steps: [] as never,
      events,
      approvals: {} as never,
      report: null,
    });
    const elapsed = performance.now() - t0;
    // 组装语义同时校验（防「快了但丢了」）：分轮与时间线条目都非空。
    expect(obs.length).toBeGreaterThan(0);
    expect(rounds.rounds.length).toBeGreaterThan(0);
    expect(items.length).toBeGreaterThan(0);
    expect(elapsed).toBeLessThan(BUDGET_MS);
  });
});
