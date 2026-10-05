import { describe, expect, it } from 'vitest';
import { collectChartsFromSteps, currentRoundSteps, riskLevelOf, stripStepOrdinal } from './planReport';
import type { StepView } from '../types/api';

// plan_report JSON 夹具（charts 经 normalizeCharts 归一后仍存活的最小形态：
// pie 需 items[value>0]、line 需 series[points>=2]）
const reportWith = (charts: unknown[]): string =>
  JSON.stringify({
    agent_name: 'a', conclusion: 'c', confidence: 'high', summary: 's',
    charts,
  });

const pie = (title: string) => ({ type: 'pie', title, items: [{ label: 'a', value: 3 }, { label: 'b', value: 1 }] });
// 同名不同数据（数值分布不同——后续环节修正后的更新版）
const pie2 = (title: string) => ({ type: 'pie', title, items: [{ label: 'a', value: 5 }, { label: 'b', value: 9 }] });
const line = (title: string) => ({
  kind: 'line', title,
  series: [{ label: 'x', points: [{ t: '10:00', v: 1 }, { t: '10:05', v: 2 }] }],
});

describe('collectChartsFromSteps', () => {
  it('聚合各环节 charts 并保步骤序', () => {
    const steps = [
      { report: reportWith([pie('CPU 占比')]) },
      { report: reportWith([line('负载趋势')]) },
    ] as unknown as StepView[];
    const out = collectChartsFromSteps(steps);
    expect(out.map((c) => c.title)).toEqual(['CPU 占比', '负载趋势']);
  });

  it('同名同数据去重保留首现；同名不同数据共存不丢', () => {
    const steps = [
      { report: reportWith([pie('CPU 占比')]) },
      { report: reportWith([pie('CPU 占比'), pie2('CPU 占比'), { type: 'bar', title: '对比', series: [{ label: 'x', points: [{ t: 'a', v: 1 }] }] }]) },
    ] as unknown as StepView[];
    const out = collectChartsFromSteps(steps);
    // 同名同数据（pie）去重；同名不同数据（pie2）共存；bar 新增
    expect(out).toHaveLength(3);
    expect(out.map((c) => c.title)).toEqual(['CPU 占比', 'CPU 占比', '对比']);
  });

  it('cap 截断与空/坏 report 跳过', () => {
    const steps = [
      { report: 'not-a-report' },
      { report: undefined },
      ...Array.from({ length: 9 }, (_, i) => ({
        report: reportWith([pie(`图${i}`)]),
      })),
    ] as unknown as StepView[];
    const out = collectChartsFromSteps(steps, 6);
    expect(out).toHaveLength(6);
    expect(collectChartsFromSteps(undefined)).toHaveLength(0);
  });
});

describe('currentRoundSteps', () => {
  const steps = [
    { id: 1, started_at: '2026-10-05T16:42:43+08:00' },
    { id: 2, started_at: '2026-10-05T16:44:58+08:00' },
    { id: 3, started_at: null },
  ] as unknown as StepView[];
  const events = (inputs: string[]) => inputs.map((t) => ({ type: 'user_input', occurred_at: t }));

  it('取最后一条用户输入之后开始的步骤（中间轮不挂历史轮图表）', () => {
    const out = currentRoundSteps(steps, events(['2026-10-05T16:44:57+08:00']));
    expect(out.map((s) => (s as { id: number }).id)).toEqual([2, 3]); // id=1 早于追问被切掉；无 started_at 保守保留
  });
  it('无用户输入取全量；更晚输入推进轮边界', () => {
    expect(currentRoundSteps(steps, [])).toHaveLength(3);
    expect(currentRoundSteps(steps, events(['2026-10-05T16:40:00+08:00']))).toHaveLength(3);
    expect(currentRoundSteps(steps, events(['2026-10-05T16:45:30+08:00'])).map((s) => (s as { id: number }).id)).toEqual([3]);
  });
});

// 展示层升级批次：步骤编号剥离（与 Go 侧 protocol.stripStepOrdinal 同语义）+ 风险分级提取。
describe('stripStepOrdinal / riskLevelOf', () => {
  it('剥离模型自带编号/列表前缀；无前缀原样保留', () => {
    expect(stripStepOrdinal('1. 检查磁盘水位')).toBe('检查磁盘水位');
    expect(stripStepOrdinal('2、清理过期日志')).toBe('清理过期日志');
    expect(stripStepOrdinal('（3）重启服务')).toBe('重启服务');
    expect(stripStepOrdinal('- 观察指标')).toBe('观察指标');
    expect(stripStepOrdinal('kill -9 1234')).toBe('kill -9 1234');
    expect(stripStepOrdinal('  12) 第十二步 ')).toBe('第十二步');
  });

  it('riskLevelOf 只认 L1-L4 前缀形态，自由文本不臆断', () => {
    expect(riskLevelOf('L2')).toBe(2);
    expect(riskLevelOf('l3 中危')).toBe(3);
    expect(riskLevelOf('kill 可能导致短时业务中断')).toBeNull();
    expect(riskLevelOf('影响 3 个实例')).toBeNull();
    expect(riskLevelOf(undefined)).toBeNull();
  });
});
