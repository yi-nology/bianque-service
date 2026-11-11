// LLM 轮次视图（ObservationVM 路线）投影（批次五百五十六 P3-b task-4d2）。
// 实现体由 utils/rounds.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = observationTrajectory.golden.json。
// 注意与 rounds.ts（timeline 路线 buildRounds）同名不同义，勿混。
// buildRounds：步骤观测流 → LLM 轮次视图模型（DeepSeek 思维链卡片的数据源）。
// 轮次语义与后端调度器一致：同一 assistant 消息的思考/工具声明同轮（iteration 去重），
// 工具返回收口后进入下一轮；后端 payload 已带 iteration 时优先采用（跨重试单调），
// 缺失（老事件/回放）时按同一规则本地推断。纯函数。
import type { ObservationVM, RoundVM, UsageDigest } from '../../types/domain';

interface RoundsResult {
  rounds: RoundVM[];
  // 轮次语义不适用的事件（执行器终端块等）原样透传，渲染层单独展示。
  others: ObservationVM[];
}

export function buildRounds(items: ObservationVM[], usageByIteration?: Record<number, UsageDigest>): RoundsResult {
  const rounds: RoundVM[] = [];
  const others: ObservationVM[] = [];
  let cur: RoundVM | null = null;
  let counted = false; // 当前轮是否已计（与后端 counted 去重同构）

  const roundOf = (iter: number | undefined): RoundVM => {
    if (iter !== undefined && Number.isFinite(iter) && iter > 0) {
      // 后端 iteration 权威：轮不存在则补位（中间轮全失败等极端场景）
      let r = rounds.find((x) => x.iteration === iter);
      if (!r) {
        r = { iteration: iter, calls: [] };
        rounds.push(r);
      }
      return r;
    }
    if (!counted) {
      counted = true;
      cur = { iteration: rounds.length + 1, calls: [] };
      rounds.push(cur);
    }
    return cur!;
  };

  for (const o of items) {
    switch (o.type) {
      case 'thought': {
        const r = roundOf(o.iteration);
        if (!r.thought) r.thought = o.text;
        else r.thought += `\n${o.text}`;
        break;
      }
      case 'reply': {
        const r = roundOf(o.iteration);
        r.reply = r.reply ? `${r.reply}\n${o.text}` : o.text;
        break;
      }
      case 'tool-call': {
        const r = roundOf(o.iteration);
        r.calls.push({ tool: o.tool, args: o.args || undefined, callId: o.callId || undefined });
        break;
      }
      case 'tool-result': {
        // 返回不开启新轮；配对优先 call_id，否则落到最近一轮里最早未回填的调用上
        if (rounds.length === 0) {
          // 孤儿返回（无任何前置轮）：单独成轮兜底，不丢数据
          rounds.push({ iteration: 1, calls: [] });
          counted = true;
        }
        let target = rounds[rounds.length - 1];
        if (o.callId) {
          const hit = rounds.find((r) => r.calls.some((c) => !c.output && c.callId === o.callId));
          if (hit) target = hit;
        }
        const pending = [...target.calls].reverse().find((c) => !c.output);
        if (pending) {
          pending.output = o.output;
          pending.latencyMs = o.latencyMs;
        } else {
          target.calls.push({ tool: o.tool, output: o.output, latencyMs: o.latencyMs });
        }
        counted = false; // 收口：下一个思考/调用属下一轮
        cur = null;
        break;
      }
      default:
        others.push(o);
        break;
    }
  }

  if (usageByIteration) {
    for (const r of rounds) {
      const u = usageByIteration[r.iteration];
      if (u) r.usage = u;
    }
  }
  return { rounds, others };
}

// 按观测的 agent 维度切分（保序）——并行专家组共享一条合并观测流，但各专家的
// iteration 序列相互独立，必须先按 agent 切分再做轮次分组，否则串轮。
export function groupByAgent(items: ObservationVM[]): { agent: string; items: ObservationVM[] }[] {
  const order: string[] = [];
  const map = new Map<string, ObservationVM[]>();
  for (const o of items) {
    const agent = o.type === 'execution' ? 'executor' : o.agent || 'agent';
    let list = map.get(agent);
    if (!list) {
      list = [];
      map.set(agent, list);
      order.push(agent);
    }
    list.push(o);
  }
  return order.map((agent) => ({ agent, items: map.get(agent)! }));
}
