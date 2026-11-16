// 「诊断大脑」纯逻辑面测试（批次一百三十五一期；一百五十二二期扩；二百二十盲区显形）：
// 事件→脑区映射、活跃度归一、回放截断、丘脑投射线、事件卡文本 + 二期的状态环判定、
// 通路族谱流量、聚合统计、基线样本桶（localStorage→jsdom 环境）+ 二百二十的
// execution_*/chain_parallel 补映射、未分区事件、异常判定。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import {
  approvalWaits,
  BASELINE_MIN,
  baselineDelta,
  baselineMeanFor,
  distributionFromHistogram,
  eventCardText,
  eventIsAnomaly,
  failureChain,
  firstAnomalyIndex,
  meanOfSamples,
  mergeBaselineSamples,
  metabolismByAgent,
  pathwayStates,
  playbackNarration,
  expandableText,
  projectionActive,
  recordSample,
  regionActivities,
  regionDistribution,
  regionEvents,
  regionOf,
  regionShortLabel,
  regionStates,
  regionStats,
  REGION_DEFS,
  stepSegments,
  regionTokenBurn,
  toolLatencyTop,
  topRegionShare,
  TYPE_NOUN,
  unmappedEvents,
} from '../runtime/projections/brain';
import type { WireEvent } from '../types/domain';

function ev(id: number, type: string, extra?: Record<string, unknown>, level = 'info', at = '2026-10-05T10:00:00Z'): WireEvent {
  return {
    id, type, level, session_id: 's', payload: extra ?? {},
    occurred_at: at,
  } as unknown as WireEvent;
}

function filler(n: number, startId: number): WireEvent[] {
  // 词表外类型占位事件（不落任何脑区，但占窗内下标）——二百二十起 chain_parallel 已
  // 补映射进前额叶，占位改用真正词表外类型
  return Array.from({ length: n }, (_, i) => ev(startId + i, 'future_unknown_event'));
}

describe('brain 脑区映射与活跃度', () => {
  it('精确与前缀映射落对脑区；未知类型丢弃', () => {
    expect(regionOf('verdict_judged')?.key).toBe('orbitofrontal');
    expect(regionOf('memory_recalled')?.key).toBe('hippocampus');
    expect(regionOf('memory_atom_created')?.key).toBe('hippocampus'); // memory_* 前缀
    expect(regionOf('tool_result')?.key).toBe('cerebellum');
    expect(regionOf('future_unknown_event')).toBeNull();
  });

  it('二百二十补三漏网类型：受审执行两态→小脑（error 级亮红环）/ 并行子图→前额叶', () => {
    expect(regionOf('execution_result')?.key).toBe('cerebellum');
    expect(regionOf('execution_error')?.key).toBe('cerebellum');
    expect(regionOf('chain_parallel')?.key).toBe('prefrontal');
    // execution_error 是 error 级：所在脑区状态环染红（realrun.go level="error"）
    const st = regionStates([ev(1, 'execution_error', { cmd: 'x', error: 'boom' }, 'error')], 1);
    expect(st.cerebellum.status).toBe('error');
  });

  it('二期补映射：clarify→丘脑 / 会话收尾→前额叶 / 报告质量门→眶额叶 / 受审执行→小脑', () => {
    expect(regionOf('clarify_asked')?.key).toBe('thalamus');
    expect(regionOf('session_finished')?.key).toBe('prefrontal');
    expect(regionOf('report_violation')?.key).toBe('orbitofrontal');
    expect(regionOf('report_superseded')?.key).toBe('orbitofrontal');
    expect(regionOf('remediation_executed')?.key).toBe('cerebellum');
    expect(regionOf('execution_degraded')?.key).toBe('cerebellum');
  });

  it('一百五十五真机对拍补盲区：llm_usage→语言区 / 链编排→前额叶 / 上下文面→海马 / 配对泄漏·MCP 池错→小脑', () => {
    expect(regionOf('llm_usage')?.key).toBe('language');
    expect(regionOf('notify_skipped')?.key).toBe('language');
    expect(regionOf('todo_updated')?.key).toBe('prefrontal');
    expect(regionOf('chain_triggered')?.key).toBe('prefrontal');
    expect(regionOf('chain_node')?.key).toBe('prefrontal');
    expect(regionOf('chain_condition')?.key).toBe('prefrontal');
    expect(regionOf('chain_execute_blocked')?.key).toBe('basal');
    expect(regionOf('context_composition')?.key).toBe('hippocampus');
    expect(regionOf('history_compacted')?.key).toBe('hippocampus');
    expect(regionOf('tool_pairing_leak')?.key).toBe('cerebellum');
    expect(regionOf('mcp_pool_error')?.key).toBe('cerebellum');
    expect(regionOf('credential_used')?.key).toBe('cerebellum');
    expect(regionOf('artifact_registered')?.key).toBe('cerebellum');
    expect(regionOf('queue_abandoned')?.key).toBe('thalamus');
    expect(regionOf('queue_removed')?.key).toBe('thalamus');
  });

  it('活跃度：计数与 sqrt 归一（最大区=1，零事件区=0 且仍在解剖位）', () => {
    const events = [
      ev(1, 'tool_call'), ev(2, 'tool_result'), ev(3, 'tool_call'), ev(4, 'tool_result'),
      ev(5, 'verdict_judged'),
    ];
    const acts = regionActivities(events, events.length);
    const cerebellum = acts.find((a) => a.region.key === 'cerebellum')!;
    const orbito = acts.find((a) => a.region.key === 'orbitofrontal')!;
    const thalamus = acts.find((a) => a.region.key === 'thalamus')!;
    expect(cerebellum.count).toBe(4);
    expect(cerebellum.magnitude).toBe(1);
    expect(orbito.magnitude).toBeCloseTo(Math.sqrt(1 / 4));
    expect(thalamus.count).toBe(0);
    expect(thalamus.magnitude).toBe(0);
    expect(acts).toHaveLength(9); // 解剖位恒在
  });

  it('回放截断：cutoff 切片只计窗内事件；recent 倒序取最近', () => {
    const events = [ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'tool_result')];
    const half = regionActivities(events, 2);
    expect(half.find((a) => a.region.key === 'cerebellum')!.count).toBe(1);
    expect(half.find((a) => a.region.key === 'thalamus')!.count).toBe(1);
    expect(projectionActive(events, 2)).toBe(true);
    expect(projectionActive(events, 1)).toBe(false);
    const full = regionActivities(events, 3);
    expect(full.find((a) => a.region.key === 'cerebellum')!.recent[0].id).toBe(3);
  });

  it('事件卡文本：时间+类型+摘要位（preview 优先，tool_call/tool_result 取 tool；intent 取 target）', () => {
    expect(eventCardText(ev(1, 'memory_recalled', { preview: '患者档案…' }))).toContain('memory_recalled — 患者档案…');
    expect(eventCardText(ev(2, 'tool_call', { tool: 'get_logs' }))).toContain('— get_logs');
    expect(eventCardText(ev(3, 'reasoning'))).toMatch(/^10:00:00 reasoning$/);
    expect(eventCardText(ev(4, 'intent_routed', { target: 'k8s-diag' }))).toContain('— k8s-diag');
    expect(eventCardText(ev(5, 'session_finished', { reason: 'token_budget_exhausted' }))).toContain('token_budget_exhausted');
  });

  it('一百五十五对拍：session_finished 真实两态键（正常 {status} / 失败 {error}）+ tool_result 摘要', () => {
    // 生产实弹形状：正常收尾只有 status 键；失败收尾只有 error 键——reason 键在真机不存在
    expect(eventCardText(ev(6, 'session_finished', { status: 'succeeded' }))).toContain('— succeeded');
    expect(eventCardText(ev(7, 'session_finished', { error: '预算已耗尽' }))).toContain('— 预算已耗尽');
    expect(eventCardText(ev(8, 'tool_result', { tool: 'get_logs', latency_ms: 120 }))).toContain('— get_logs');
    expect(eventCardText(ev(9, 'llm_usage', { model: 'glm-4.6' }))).toContain('— glm-4.6');
  });

  it('二百二十对拍：execution_error/result 真实载荷键（realrun.go {seq,cmd,host,error|output}）', () => {
    expect(eventCardText(ev(10, 'execution_error', { seq: 1, cmd: 'rm -rf /tmp/x', error: '拒绝执行' }))).toContain('rm -rf /tmp/x — 拒绝执行');
    expect(eventCardText(ev(11, 'execution_result', { seq: 2, cmd: 'uptime', output: 'load average: 0.1' }))).toContain('uptime — load average: 0.1');
    expect(eventCardText(ev(12, 'execution_result', { seq: 3, cmd: 'df -h' }))).toContain('— df -h');
  });
});

describe('brain 盲区显形与异常判定（批次二百二十）', () => {
  it('unmappedEvents 只收 regionOf 不认识的窗内事件，cutoff 截断生效', () => {
    const events = [
      ev(1, 'tool_call'),
      ev(2, 'future_unknown_event'),
      ev(3, 'intent_routed'),
      ev(4, 'another_unknown'),
    ];
    expect(unmappedEvents(events, 4).map((e) => e.id)).toEqual([2, 4]);
    expect(unmappedEvents(events, 2).map((e) => e.id)).toEqual([2]); // 截断点前
    expect(unmappedEvents([ev(5, 'chain_parallel')], 1)).toHaveLength(0); // 已映射不算盲区
  });

  it('eventIsAnomaly：error 级或环节失败=true；普通事件/普通收尾=false', () => {
    expect(eventIsAnomaly(ev(1, 'execution_error', {}, 'error'))).toBe(true);
    expect(eventIsAnomaly(ev(2, 'step_finished', { status: 'failed' }))).toBe(true);
    expect(eventIsAnomaly(ev(3, 'tool_result', { tool: 'x' }))).toBe(false);
    expect(eventIsAnomaly(ev(4, 'session_finished', { error: '预算耗尽' }))).toBe(false); // 会话收尾非条目异常（payload 无 level）
    expect(eventIsAnomaly(ev(5, 'step_finished', { status: 'succeeded' }))).toBe(false);
  });
});

describe('brain 病灶链（批次二百二十二 P0）', () => {
  it('失败链：工具报错→环节收口失败→会话终止，区域去重保序+相邻同型聚合 ×N', () => {
    const events = [
      ev(1, 'tool_call', { tool: 'get_logs' }),
      ev(2, 'tool_result', { tool: 'get_logs' }, 'error', '2026-10-05T10:00:01Z'),
      ev(3, 'tool_result', { tool: 'get_logs' }, 'error', '2026-10-05T10:00:02Z'),
      ev(4, 'step_finished', { status: 'failed' }, 'info', '2026-10-05T10:00:03Z'),
      ev(5, 'session_finished', { error: '预算耗尽' }, 'info', '2026-10-05T10:00:04Z'),
    ];
    const chain = failureChain(events, events.length)!;
    expect(chain).not.toBeNull();
    expect(chain.regions).toEqual(['cerebellum', 'language', 'prefrontal']); // 去重保序（step_finished 解剖位=语言区；红环亮前额叶是责任归属，话术跟解剖位）
    expect(chain.hops.map((h) => h.type)).toEqual(['tool_result', 'tool_result', 'step_finished', 'session_finished']);
    expect(chain.narrative).toBe('小脑·工具报错 ×2 → 语言区·环节收口失败 → 前额叶·会话终止');
    expect(chain.firstIndex).toBe(1); // 首链事件=第一个 tool_result error（按钮落点=红线起点）
    expect(chain.lastIndex).toBe(4);
    // 聚合组带组首下标/时刻：话术与可点击 chip 同源（点击落点=组首链节）
    expect(chain.hops.map((h) => h.index)).toEqual([1, 2, 3, 4]);
    expect(chain.groups).toEqual([
      { short: '小脑·工具报错', count: 2, firstIndex: 1, time: '10:00:01' },
      { short: '语言区·环节收口失败', count: 1, firstIndex: 3, time: '10:00:03' },
      { short: '前额叶·会话终止', count: 1, firstIndex: 4, time: '10:00:04' },
    ]);
  });

  it('二百二十七：warn 级高信号进链（report_violation）+ 末轮限制（跨轮不串线）', () => {
    // warn 级 report_violation 进链（真机 sess-1008-sfqyvpag 实证缺口）
    const warnOnly = [
      ev(1, 'user_input', { text: '问' }),
      ev(2, 'report_violation', {}),
      ev(3, 'session_finished', { error: 'x' }),
    ];
    const c1 = failureChain(warnOnly, 3)!;
    expect(c1.regions).toEqual(['orbitofrontal', 'prefrontal']);
    expect(c1.narrative).toContain('报告质量门拦截');
    expect(c1.firstIndex).toBe(1); // warn 起头的链也有链首——「第一处异常」按钮据此显形
    // 末轮限制：第 1 轮的工具报错不与第 2 轮的失败串线
    const multi = [
      ev(1, 'user_input', { text: '第一轮' }),
      ev(2, 'tool_result', {}, 'error'),
      ev(3, 'session_finished', { status: 'succeeded' }),
      ev(4, 'user_input', { text: '第二轮' }),
      ev(5, 'session_finished', { error: '预算耗尽' }),
    ];
    const c2 = failureChain(multi, 5)!;
    expect(c2.regions).toEqual(['prefrontal']); // 只剩末轮终止，不串第 1 轮小脑
    expect(c2.firstIndex).toBe(4); // 链首=末轮终止（不指第一轮旧现场）
    // 单轮（无 user_input 锚）全窗可见
    const c3 = failureChain([ev(1, 'tool_result', {}, 'error'), ev(2, 'session_finished', { error: 'x' })], 2)!;
    expect(c3.regions).toEqual(['cerebellum', 'prefrontal']);
  });

  it('正常会话无链；正常收尾（{status}）不进链；cutoff 生效', () => {
    const ok = [ev(1, 'tool_result', { tool: 'x' }), ev(2, 'session_finished', { status: 'succeeded' })];
    expect(failureChain(ok, 2)).toBeNull();
    const mixed = [
      ev(1, 'tool_result', {}, 'error'),
      ev(2, 'session_finished', { status: 'succeeded' }),
      ev(3, 'step_finished', { status: 'failed' }),
    ];
    // cutoff=2 时窗内只有 tool_result 异常（无失败收尾）
    expect(failureChain(mixed, 2)!.hops).toHaveLength(1);
    expect(failureChain(mixed, 3)!.hops).toHaveLength(2);
  });

  it('链话术词表：execution_error→受审执行失败 / dispatch_denied→派发被拒；短名取「·」前段', () => {
    const events = [
      ev(1, 'execution_error', { cmd: 'x' }, 'error'),
      ev(2, 'dispatch_denied', {}, 'error'),
    ];
    const chain = failureChain(events, 2)!;
    expect(chain.narrative).toBe('小脑·受审执行失败 → 杏仁核·派发被拒');
    expect(regionShortLabel('cerebellum')).toBe('小脑');
    expect(regionShortLabel('nope')).toBe('nope');
  });

  it('firstAnomalyIndex：首个异常下标；无异常=-1', () => {
    const events = [
      ev(1, 'tool_call'),
      ev(2, 'tool_result', {}, 'error'),
      ev(3, 'step_finished', { status: 'failed' }),
    ];
    expect(firstAnomalyIndex(events, 3)).toBe(1);
    expect(firstAnomalyIndex(events, 1)).toBe(-1);
    expect(firstAnomalyIndex([ev(9, 'intent_routed')], 1)).toBe(-1);
  });
});

describe('brain 代谢/审批等待/时延/章回（批次二百二十二 P1）', () => {
  it('metabolismByAgent 按 agent 聚合 token（真实载荷键）并按总量降序', () => {
    const events = [
      ev(1, 'llm_usage', { agent: 'ask-ops', model: 'glm-4.6', prompt_tokens: 1000, completion_tokens: 100, cached_tokens: 200, reasoning_tokens: 50, duration_ms: 800, cost_usd: 0.01 }),
      ev(2, 'llm_usage', { agent: 'ask-ops', model: 'glm-4.6', prompt_tokens: 500, completion_tokens: 50, duration_ms: 200 }),
      ev(3, 'llm_usage', { agent: 'triage', model: 'glm-4.6-air', prompt_tokens: 100, completion_tokens: 10 }),
      ev(4, 'tool_result', { tool: 'x' }), // 非 llm_usage 不计
    ];
    const rows = metabolismByAgent(events, 4);
    expect(rows).toHaveLength(2);
    expect(rows[0].agent).toBe('ask-ops');
    expect(rows[0].calls).toBe(2);
    expect(rows[0].prompt).toBe(1500);
    expect(rows[0].completion).toBe(150);
    expect(rows[0].cached).toBe(200);
    expect(rows[0].durationMs).toBe(1000);
    expect(rows[0].costUsd).toBeCloseTo(0.01);
    expect(rows[1].agent).toBe('triage');
  });

  it('approvalWaits：approval_id 精确配对出等待时长；未决单运行中按 now、终态按窗尾封顶', () => {
    const t = (s: number) => `2026-10-05T10:00:${String(s).padStart(2, '0')}Z`;
    const events = [
      ev(1, 'approval_requested', { approval_id: 'a1', risk_level: 'high' }, 'info', t(0)),
      ev(2, 'intent_routed', {}, 'info', t(10)),
      ev(3, 'approval_decided', { approval_id: 'a1' }, 'info', t(30)),
      ev(4, 'approval_requested', { approval_id: 'a2' }, 'info', t(40)),
    ];
    // 运行中：a2 未决，等待按 nowMs 计
    const running = approvalWaits(events, 4, Date.parse('2026-10-05T10:01:00Z'));
    expect(running.waits.find((w) => w.approvalId === 'a1')!.waitMs).toBe(30_000);
    expect(running.pendingCount).toBe(1);
    expect(running.pendingMaxMs).toBe(20_000);
    expect(running.totalMs).toBe(50_000);
    // 终态：窗尾是 session_finished，未决单封顶在窗尾
    const terminal = approvalWaits(
      [...events, ev(5, 'session_finished', { error: 'x' }, 'info', t(50))], 5, Date.parse(t(999)),
    );
    expect(terminal.pendingMaxMs).toBe(10_000);
    // 中途回放（二百二十七时轴修正）：同数组 cutoff=4/5 对照——回放切点按窗尾计（a2 等 0s），
    // 实时边按现实时钟计（等 20s）；修复前两者同为 20s=回放轴被现实时钟夸大
    const liveArr = [...events, ev(5, 'tool_result', {}, 'info', t(50))];
    const mid = approvalWaits(liveArr, 4, Date.parse('2026-10-05T10:01:00Z'));
    expect(mid.pendingMaxMs).toBe(0);
    const live = approvalWaits(liveArr, 5, Date.parse('2026-10-05T10:01:00Z'));
    expect(live.pendingMaxMs).toBe(20_000);
  });

  it('toolLatencyTop 按 tool 分组合计降序+max；无时延/无工具名的帧不计', () => {
    const events = [
      ev(1, 'tool_result', { tool: 'get_logs', latency_ms: 500 }),
      ev(2, 'tool_result', { tool: 'get_logs', latency_ms: 300 }),
      ev(3, 'tool_result', { tool: 'k8s_analyze', latency_ms: 5000 }),
      ev(4, 'tool_result', { tool: 'no_latency' }),
      ev(5, 'tool_call', { tool: 'get_logs', latency_ms: 1 }), // tool_call 不计
    ];
    const rows = toolLatencyTop(events, 5, 2);
    expect(rows[0].tool).toBe('k8s_analyze');
    expect(rows[0].maxMs).toBe(5000);
    expect(rows[1].tool).toBe('get_logs');
    expect(rows[1].count).toBe(2);
    expect(rows[1].totalMs).toBe(800);
  });

  it('stepSegments 按 step_id 切章，slug 从 steps 表查、缺表回落 #id', () => {
    const events = [
      ev(1, 'intent_routed'),
      ev(2, 'step_started', {}, 'info'), // 无 step_id：跳过
      ev(3, 'reasoning'),
      ev(4, 'tool_result', { tool: 'x' }),
      ev(5, 'step_finished', { status: 'succeeded' }),
    ];
    (events[1] as WireEvent).step_id = 7;
    (events[2] as WireEvent).step_id = 7;
    (events[3] as WireEvent).step_id = 9;
    (events[4] as WireEvent).step_id = 7;
    const segs = stepSegments(events, 5, [
      { id: 7, agent_slug: 'ask-ops', status: 'succeeded' },
    ]);
    expect(segs).toHaveLength(2);
    expect(segs[0]).toMatchObject({ stepId: 7, slug: 'ask-ops', status: 'succeeded', startIndex: 1, endIndex: 4 });
    expect(segs[1]).toMatchObject({ stepId: 9, slug: '#9', startIndex: 3, endIndex: 3 });
  });
});

describe('brain 直方图分布（批次二百二十二 P2）', () => {
  it('distributionFromHistogram 后端 {type:count} → REGION_DEFS 对齐分布；未分区不计', () => {
    const dist = distributionFromHistogram({ tool_result: 10, intent_routed: 5, future_unknown: 3 });
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'cerebellum')]).toBe(10);
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'thalamus')]).toBe(5);
    expect(dist.reduce((a, b) => a + b, 0)).toBe(15);
  });
});

describe('brain 基线云同步与参照（批次二百二十三 P2）', () => {
  it('mergeBaselineSamples 服务端权威序+本地独有殿后+cap 截断', () => {
    const local = [
      { sid: 's1', dist: [1] },
      { sid: 's-local', dist: [2] },
    ];
    const server = [
      { session_id: 's2', dist: [3] },
      { session_id: 's1', dist: [9] }, // 同 sid 服务端为准
    ];
    const merged = mergeBaselineSamples(local, server, 20);
    expect(merged.map((s) => s.sid)).toEqual(['s2', 's1', 's-local']);
    expect(merged[1].dist).toEqual([9]);
    // cap 截断保最新
    const many = Array.from({ length: 25 }, (_, i) => ({ session_id: `x${i}`, dist: [i] }));
    expect(mergeBaselineSamples([], many, 20)).toHaveLength(20);
    expect(mergeBaselineSamples([], many, 20)[0].sid).toBe('x5');
  });

  it('topRegionShare top 脑区短名+占比；空分布 null', () => {
    const dist = regionDistribution([ev(1, 'tool_result'), ev(2, 'tool_call'), ev(3, 'intent_routed')]);
    const top = topRegionShare(dist)!;
    expect(top.key).toBe('cerebellum');
    expect(top.label).toBe('小脑');
    expect(top.share).toBe(67);
    expect(topRegionShare(REGION_DEFS.map(() => 0))).toBeNull();
  });

  it('meanOfSamples 样本集均值（<3 null）——本地/云桶合并后的统一计算口', () => {
    const samples = [
      { sid: 'a', dist: [3, 0, 0, 0, 0, 0, 0, 0, 0] },
      { sid: 'b', dist: [1, 0, 0, 0, 0, 0, 0, 3, 0] },
      { sid: 'c', dist: [2, 0, 0, 0, 0, 0, 0, 0, 0] },
    ];
    const mean = meanOfSamples(samples)!;
    expect(mean[0]).toBeCloseTo(2);
    expect(mean[7]).toBeCloseTo(1);
    expect(meanOfSamples(samples.slice(0, BASELINE_MIN - 1))).toBeNull(); // 不足门槛不出均值
  });
});

describe('brain 状态外环（批次一百五十二）', () => {
  it('error 级事件染红所在脑区；环节失败记前额叶（调度责任）', () => {
    const events = [
      ev(1, 'tool_result', { tool: 'x' }, 'error'),
      ev(2, 'step_finished', { status: 'failed' }),
    ];
    const st = regionStates(events, events.length);
    expect(st.cerebellum.status).toBe('error');
    expect(st.prefrontal.status).toBe('error');
    expect(st.language.status).toBe('normal'); // 语言区只管产出，不替调度背锅
  });

  it('审批提请未决=琥珀；裁决后回正常', () => {
    const pending = [ev(1, 'approval_requested', { approval_id: 'a1' })];
    expect(regionStates(pending, 1).basal.status).toBe('waiting');
    const settled = [...pending, ev(2, 'approval_decided', { approval_id: 'a1' })];
    expect(regionStates(settled, 2).basal.status).toBe('normal');
  });

  it('呼吸判定：窗尾 3 条内有活动=true，久远活动=false', () => {
    const stale = [ev(1, 'tool_call'), ...filler(9, 2)];
    expect(regionStates(stale, stale.length).cerebellum.breathing).toBe(false);
    const fresh = [...filler(8, 2), ev(99, 'tool_call')];
    expect(regionStates(fresh, fresh.length).cerebellum.breathing).toBe(true);
  });
});

describe('brain 通路族谱（批次一百五十二）', () => {
  it('通路计数与 sqrt 归一（最忙通路=1）；delta 流不点亮通路', () => {
    const events = [
      ev(1, 'tool_call'), ev(2, 'tool_call'), ev(3, 'tool_call'),
      ev(4, 'intent_routed'), ev(5, 'verdict_judged'), ev(6, 'report_delta'),
    ];
    const pws = pathwayStates(events, events.length);
    const tools = pws.find((p) => p.pathway.key === 'tools')!;
    const route = pws.find((p) => p.pathway.key === 'route')!;
    expect(tools.count).toBe(3);
    expect(tools.intensity).toBe(1);
    expect(route.count).toBe(1);
    expect(route.intensity).toBeCloseTo(Math.sqrt(1 / 3));
    const lang = pws.find((p) => p.pathway.key === 'lang')!;
    expect(lang.count).toBe(0); // report_delta 不是通路触发型事件
    expect(lang.intensity).toBe(0);
  });

  it('空窗：全部通路计数 0 且不点亮', () => {
    const pws = pathwayStates([], 0);
    expect(pws).toHaveLength(8);
    expect(pws.every((p) => p.count === 0 && p.intensity === 0)).toBe(true);
  });
});

describe('brain 聚合统计（批次一百五十二）', () => {
  it('按类型计数排序、错误计数、tool_result 时延合计', () => {
    const list = [
      ev(1, 'tool_call', { tool: 'a' }),
      ev(2, 'tool_result', { latency_ms: 120 }),
      ev(3, 'tool_result', { latency_ms: 80 }),
      ev(4, 'dispatch_denied', {}, 'error'),
    ];
    const s = regionStats(list);
    expect(s.count).toBe(4);
    expect(s.errors).toBe(1);
    expect(s.byType[0]).toEqual({ type: 'tool_result', count: 2 });
    expect(s.latencySum).toBe(200);
    expect(s.latencyCount).toBe(2);
    expect(s.firstAt).toBe('2026-10-05T10:00:00Z');
  });

  it('regionEvents 按 cutoff 与脑区过滤', () => {
    const list = [
      ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'tool_result'), ev(4, 'dispatch_denied'),
    ];
    expect(regionEvents(list, 2, 'cerebellum')).toHaveLength(1);
    expect(regionEvents(list, 4, 'cerebellum')).toHaveLength(2);
    expect(regionEvents(list, 4, 'amygdala')).toHaveLength(1);
    expect(regionEvents(list, 4, 'thalamus')).toHaveLength(1);
  });
});

describe('brain 基线对比（批次一百五十二，本地样本桶）', () => {
  afterEach(() => localStorage.clear());

  it('分布与 REGION_DEFS 对齐；未映射事件不计', () => {
    const dist = regionDistribution([ev(1, 'tool_call'), ev(2, 'intent_routed'), ev(3, 'future_unknown_event')]);
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'cerebellum')]).toBe(1);
    expect(dist[REGION_DEFS.findIndex((r) => r.key === 'thalamus')]).toBe(1);
    expect(dist.reduce((a, b) => a + b, 0)).toBe(2);
  });

  it('样本按会话 id upsert；<3 不出均值；同会话重开不重复累积', () => {
    const d = regionDistribution([ev(1, 'tool_call')]);
    expect(recordSample('k8s', 's1', d).mean).toBeNull();
    recordSample('k8s', 's2', d);
    const third = recordSample('k8s', 's3', d);
    expect(third.samples).toBe(3);
    expect(third.mean).not.toBeNull();
    expect(recordSample('k8s', 's3', d).samples).toBe(3); // upsert 幂等
    expect(baselineMeanFor('k8s').samples).toBe(3);
    expect(baselineMeanFor('nope').mean).toBeNull();
  });

  it('baselineDelta 占比偏差百分数；基线缺失/零占比回 null 不硬造', () => {
    const mean = [3, 1, 1, 1, 1, 1, 1, 3, 1]; // 合计 13，小脑（idx7）基线占比 3/13
    const idx = REGION_DEFS.findIndex((r) => r.key === 'cerebellum');
    expect(baselineDelta(6, 13, mean, idx)).toBe(100); // 6/13 vs 3/13 → +100%
    expect(baselineDelta(3, 13, mean, idx)).toBe(0);
    expect(baselineDelta(6, 13, null, idx)).toBeNull();
    expect(baselineDelta(6, 13, REGION_DEFS.map(() => 0), idx)).toBeNull();
  });
});

describe('brain 量纲二：token 触面分摊（批次二百二十四）', () => {
  it('llm_usage 按同 step 触面等分摊；无触面/无 step_id 回落语言区', () => {
    const mk = (id: number, type: string, step: number | undefined, extra?: Record<string, unknown>): WireEvent =>
      ({ id, type, level: 'info', session_id: 's', step_id: step, payload: extra ?? {}, occurred_at: '2026-10-08T10:00:00Z' } as unknown as WireEvent);
    const events = [
      mk(1, 'tool_call', 7),                       // 环节7 触面=小脑
      mk(2, 'tool_result', 7),
      mk(3, 'llm_usage', 7, { prompt_tokens: 900, completion_tokens: 100 }), // 等分到小脑
      mk(4, 'reasoning', 8),                       // 环节8 触面=语言区
      mk(5, 'llm_usage', 8, { prompt_tokens: 600, completion_tokens: 0 }),
      mk(6, 'llm_usage', undefined, { prompt_tokens: 50, completion_tokens: 50 }), // 无 step→语言区
      mk(7, 'llm_usage', 99, { prompt_tokens: 10, completion_tokens: 0 }),         // 未知环节（窗内无触面）→语言区
    ];
    const burn = regionTokenBurn(events, events.length);
    const idx = (k: string) => REGION_DEFS.findIndex((r) => r.key === k);
    expect(burn[idx('cerebellum')]).toBeCloseTo(1000);
    expect(burn[idx('language')]).toBeCloseTo(600 + 100 + 10);
    expect(burn[idx('thalamus')]).toBe(0);
    // 加权分摊（二百二十七）：环节内 3 工具事件+1 推理 → 75/25 而非五五开
    const weighted = [
      mk(10, 'tool_call', 20), mk(11, 'tool_result', 20), mk(12, 'tool_result', 20),
      mk(13, 'reasoning', 20),
      mk(14, 'llm_usage', 20, { prompt_tokens: 400, completion_tokens: 0 }),
    ];
    const wb = regionTokenBurn(weighted, 5);
    expect(wb[idx('cerebellum')]).toBeCloseTo(300);
    expect(wb[idx('language')]).toBeCloseTo(100);
    // cutoff 截断生效
    const half = regionTokenBurn(events, 2);
    expect(half[idx('cerebellum')]).toBe(0);
    expect(half[idx('language')]).toBe(0);
  });
});

describe('brain 过程读出与思考展开（易用性轮）', () => {
  const steps = [{ id: 7, agent_slug: 'ops/ask-ops', status: 'running' }];

  it('playbackNarration：环节+动词+计数派生；词表外类型不硬造=null；空窗 null', () => {
    const events = [
      ev(1, 'user_input', { text: '查一下' }),
      ev(2, 'step_started'),
      ev(3, 'reasoning'),
      ev(4, 'tool_call', { tool: 'get_logs' }),
      ev(5, 'reasoning'),
      ev(6, 'tool_call', { tool: 'get_logs' }),
    ];
    for (const e of events.slice(1)) e.step_id = 7;
    // 无环节帧（会话开头输入）：只有动词、不可跳章
    expect(playbackNarration(events, 1, steps)).toEqual({ text: '收到输入', jumpCutoff: null });
    // 环节首帧：环节+动词，计数未起；跳章落点=环节首事件下标+1
    expect(playbackNarration(events, 2, steps)).toEqual({ text: '第1环 · ask-ops · 环节开始', jumpCutoff: 2 });
    // 环节中：处境句全要素（截至 cutoff 的本环计数）
    expect(playbackNarration(events, 5, steps)).toEqual({ text: '第1环 · ask-ops · 正在思考 · 工具×1 · 思考×2', jumpCutoff: 2 });
    expect(playbackNarration(events, 6, steps)).toEqual({ text: '第1环 · ask-ops · 调用工具 · 工具×2 · 思考×2', jumpCutoff: 2 });
    // 词表外类型（无环节）回落 null——读出条保持 eventCardText 原样，不造噪音句
    expect(playbackNarration([ev(9, 'zzz_future')], 1, steps)).toBeNull();
    expect(playbackNarration([], 0, steps)).toBeNull();
  });

  it('expandableText：reasoning/text 给 payload.text 全文；无文本/其他类型 null', () => {
    expect(expandableText(ev(1, 'reasoning', { text: '先查日志再看重启记录……' }))).toBe('先查日志再看重启记录……');
    expect(expandableText(ev(2, 'text', { text: '结论是磁盘满' }))).toBe('结论是磁盘满');
    expect(expandableText(ev(3, 'reasoning', {}))).toBeNull();
    expect(expandableText(ev(4, 'tool_call', { text: '不该展开' }))).toBeNull();
  });
});

describe('brain 事件名词词表（易用性轮：详情卡分组头人话化）', () => {
  it('TYPE_NOUN 关键类型有名词且总量不被意外削减（与 EVENT_VERB 分工不混用）', () => {
    expect(TYPE_NOUN.tool_result).toBe('工具返回');
    expect(TYPE_NOUN.reasoning).toBe('思考');
    expect(TYPE_NOUN.report_violation).toBe('报告被质量门拦截');
    expect(TYPE_NOUN.llm_usage).toBe('模型记账');
    expect(TYPE_NOUN.session_finished).toBe('会话收尾');
    expect(Object.keys(TYPE_NOUN).length).toBeGreaterThanOrEqual(40);
  });
});
