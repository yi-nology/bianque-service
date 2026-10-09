// normalizeCharts 全分支：数组/对象/垃圾输入、type 归一与推断、键名回退、脏数据剔除。
import { describe, expect, it } from 'vitest';
import { fmtNum, niceIntTicks, normalizeCharts } from './charts';
import type { ChartSpecVM } from '../types/domain';

const asBar = (s: ChartSpecVM) => s as Extract<ChartSpecVM, { kind: 'bar' }>;

describe('normalizeCharts', () => {
  it('正常 pie+line 解析', () => {
    const specs = normalizeCharts([
      { type: 'pie', title: '磁盘用量', unit: '%', items: [{ label: '/', value: 78.2 }, { label: '/data', value: 45.6 }] },
      {
        type: 'line',
        title: 'eth0 流量',
        unit: 'MB/s',
        series: [
          { label: 'rx', points: [{ t: '10:00', v: 12.4 }, { t: '10:05', v: 18.9 }] },
          { label: 'tx', points: [{ t: '10:00', v: 3.1 }, { t: '10:05', v: 4.2 }] },
        ],
      },
    ]);
    expect(specs).toHaveLength(2);
    expect(specs[0]).toEqual({
      kind: 'pie',
      title: '磁盘用量',
      unit: '%',
      items: [{ label: '/', value: 78.2 }, { label: '/data', value: 45.6 }],
    });
    expect(specs[1].kind).toBe('line');
  });

  it('单对象 charts 包一层数组；undefined/null/字符串输入得空数组', () => {
    expect(normalizeCharts({ type: 'pie', items: [{ label: 'a', value: 1 }] })).toHaveLength(1);
    expect(normalizeCharts(undefined)).toEqual([]);
    expect(normalizeCharts(null)).toEqual([]);
    expect(normalizeCharts('磁盘 78%')).toEqual([]);
    expect(normalizeCharts(42)).toEqual([]);
  });

  it('type 漂移归一：donut→pie、line_chart→line；缺 type 按数据形态推断', () => {
    const specs = normalizeCharts([
      { type: 'donut', items: [{ label: 'a', value: 1 }] },
      { type: 'Line_Chart', series: [{ label: 'x', points: [{ t: 'a', v: 1 }, { t: 'b', v: 2 }] }] },
      { items: [{ label: 'a', value: 3 }] }, // 无 type 有 items → pie
      { series: [{ points: [{ v: 1 }, { v: 2 }] }] }, // 无 type 有 series → line
    ]);
    expect(specs.map((s) => s.kind)).toEqual(['pie', 'line', 'pie', 'line']);
  });

  it('键名回退与字符串数值：percent/v/value、name、time', () => {
    const specs = normalizeCharts([
      {
        type: 'pie',
        items: [{ name: '已用', percent: '62.4%' }, { label: '空闲', value: '37.6' }],
      },
      {
        type: 'line',
        series: [{ name: 'rx', points: [{ time: '14:00', value: '12.4' }, { t: '14:05', v: 18 }] }],
      },
    ]);
    expect(specs[0].kind === 'pie' && specs[0].items).toEqual([
      { label: '已用', value: 62.4 },
      { label: '空闲', value: 37.6 },
    ]);
    expect(specs[1].kind === 'line' && specs[1].series[0].points).toEqual([
      { t: '14:00', v: 12.4 },
      { t: '14:05', v: 18 },
    ]);
  });

  it('脏数据剔除：pie 负值/非法值点丢弃、全无效剔除 spec；line 单点系列剔除；垃圾元素跳过', () => {
    const specs = normalizeCharts([
      { type: 'pie', items: [{ label: 'a', value: -5 }, { label: 'b', value: 'abc' }] }, // 全无效 → 剔除
      { type: 'pie', items: [{ label: 'keep', value: 1 }, { label: 'drop', value: 0 }] },
      { type: 'line', series: [{ label: 'x', points: [{ v: 1 }] }] }, // 单点 → 剔除 spec
      { type: 'line', series: [{ label: 'y', points: [{ v: -1 }, { v: 2 }, { v: 'nan' }, { v: 4 }] }] }, // 脏点丢、≥2 点保留
      'garbage',
      null,
      { type: 'pie', items: 'not-an-array' }, // 无有效数据 → 剔除
    ]);
    expect(specs).toHaveLength(2);
    expect(specs[0].kind === 'pie' && specs[0].items).toEqual([{ label: 'keep', value: 1 }]);
    expect(specs[1].kind === 'line' && specs[1].series[0].points).toEqual([{ t: '', v: 2 }, { t: '', v: 4 }]);
  });

  it('饼图按 value 降序排列（大片从 12 点开始）', () => {
    const specs = normalizeCharts([{ type: 'pie', items: [{ label: '小', value: 1 }, { label: '大', value: 9 }] }]);
    expect(specs[0].kind === 'pie' && specs[0].items[0].label).toBe('大');
  });
});

describe('normalizeCharts bar', () => {
  it('bar 正常解析：series/points 容错、单点成柱', () => {
    const out = normalizeCharts([
      {
        type: 'bar',
        title: 'TOP 进程',
        unit: '%',
        series: [{ label: 'cpu%', points: [{ t: 'mysqld', v: 132.5 }, { t: 'node', value: '88.2%' }] }],
      },
    ]);
    expect(out).toHaveLength(1);
    expect(out[0]).toMatchObject({ kind: 'bar', title: 'TOP 进程', unit: '%' });
    expect(asBar(out[0]).series[0].points).toEqual([
      { t: 'mysqld', v: 132.5 },
      { t: 'node', v: 88.2 },
    ]);
  });

  it('类型别名归一：bar_chart/column/histogram→bar；series 形态兜底仍为 line', () => {
    const s = { series: [{ points: [{ t: 'a', v: 1 }, { t: 'b', v: 2 }] }] };
    for (const type of ['bar', 'bar_chart', 'column', 'histogram']) {
      const out = normalizeCharts([{ type, ...s }]);
      expect(out[0].kind).toBe('bar');
    }
    expect(normalizeCharts([{ ...s }])[0].kind).toBe('line'); // 缺 type 按 series 推断 line（不变）
  });

  it('脏数据剔除：负值/非法点丢弃、空系列剔除 spec', () => {
    const out = normalizeCharts([
      { type: 'bar', series: [{ points: [{ t: 'a', v: -3 }, { t: 'b', v: 'x' }] }] },
      { type: 'bar', series: [{ points: [{ t: 'ok', v: 2 }] }] },
    ]);
    expect(out).toHaveLength(1);
    expect(asBar(out[0]).series[0].points).toEqual([{ t: 'ok', v: 2 }]);
  });
});

describe('normalizeCharts topo', () => {
  const asTopo = (s: ChartSpecVM): Extract<ChartSpecVM, { kind: 'topo' }> => s as Extract<ChartSpecVM, { kind: 'topo' }>;

  it('topo 正常解析：节点 id/label、状态、group；边端点按 id 解析', () => {
    const out = normalizeCharts([
      {
        type: 'topo',
        title: '服务部署拓扑',
        nodes: [
          { id: 'nginx', label: 'Nginx', status: 'ok', group: '接入层' },
          { id: 'app', label: 'app-01', status: 'down', group: '应用层' },
        ],
        edges: [{ from: 'nginx', to: 'app', label: '反代' }],
      },
    ]);
    expect(out).toHaveLength(1);
    expect(out[0]).toMatchObject({ kind: 'topo', title: '服务部署拓扑' });
    const topo = asTopo(out[0]);
    expect(topo.nodes).toHaveLength(2);
    expect(topo.nodes[1]).toMatchObject({ id: 'app', label: 'app-01', status: 'down', group: '应用层' });
    expect(topo.edges).toEqual([{ from: 'nginx', to: 'app', label: '反代', status: undefined }]);
  });

  it('类型别名归一：deployment/topology/architecture→topo；缺 type 按 nodes+edges 推断；仅 nodes 也推断 topo', () => {
    const g = { nodes: [{ id: 'a' }], edges: [{ from: 'a', to: 'a' }] };
    for (const type of ['topo', 'topology', 'architecture', 'deployment', '拓扑图']) {
      expect(normalizeCharts([{ type, ...g }])[0].kind).toBe('topo');
    }
    expect(normalizeCharts([{ ...g }])[0].kind).toBe('topo'); // 缺 type 推断
    expect(normalizeCharts([{ type: 'topo', nodes: [{ id: 'a' }] }])[0].kind).toBe('topo'); // 仅 nodes
  });

  it('漂移容错：id/label 互回退、状态词归一（healthy/error/警告）、source/target 键回退、label 索引解析边', () => {
    const out = normalizeCharts([
      {
        type: 'deployment',
        nodes: [
          { name: 'cache', state: '警告' },
          { label: 'MySQL', status: 'healthy' },
          { label: '孤儿', status: 'error' },
        ],
        edges: [
          { source: 'cache', target: 'MySQL' },
          { from: 'cache', to: 'MySQL' },
          { from: 'cache', to: '幽灵' },
        ],
      },
    ]);
    expect(out).toHaveLength(1);
    const topo = asTopo(out[0]);
    expect(topo.nodes).toHaveLength(3);
    expect(topo.nodes[0]).toMatchObject({ id: 'cache', label: 'cache', status: 'warn' });
    expect(topo.nodes[1]).toMatchObject({ id: 'MySQL', status: 'ok' });
    expect(topo.nodes[2]).toMatchObject({ id: '孤儿', status: 'down' });
    expect(topo.edges).toHaveLength(2); // 幽灵端点解析不到，整条剔除
    expect(topo.edges[0]).toMatchObject({ from: 'cache', to: 'MySQL', status: undefined });
  });

  it('脏数据剔除：无有效节点剔除 spec；空端点边、重复 id 去重、垃圾元素跳过', () => {
    expect(normalizeCharts([{ type: 'topo', nodes: [{}, { id: '' }], edges: [] }])).toHaveLength(0);
    const out = normalizeCharts([
      {
        type: 'topo',
        nodes: [{ id: 'a', label: 'A' }, { id: 'a', label: 'A2' }],
        edges: [{ from: '', to: 'a' }, { from: 'a' }, 'junk'],
      },
    ]);
    expect(asTopo(out[0]).nodes).toHaveLength(1); // 重复 id 首个胜出
    expect(asTopo(out[0]).edges).toHaveLength(0); // 空端点边丢弃
  });
});

describe('fmtNum', () => {
  it('智能小数位', () => {
    expect(fmtNum(123.4)).toBe('123');
    expect(fmtNum(12.34)).toBe('12.3');
    expect(fmtNum(0.456)).toBe('0.46');
    expect(fmtNum(0)).toBe('0'); // 展示层批次：零值整写（坐标轴 0.00 刻度观感差）
    expect(fmtNum(2)).toBe('2'); // 批次一百五十二：整数值整写（计数刻度 "2.0" 观感差）
    expect(fmtNum(1500)).toBe('1500');
  });
});

describe('niceIntTicks', () => {
  it('计数型值域整数刻度：1-2-5 步进，末条覆盖 maxV*1.08', () => {
    expect(niceIntTicks(1)).toEqual({ ticks: [0, 1, 2], top: 2 });
    expect(niceIntTicks(3)).toEqual({ ticks: [0, 1, 2, 3, 4], top: 4 });
    expect(niceIntTicks(8)).toEqual({ ticks: [0, 2, 4, 6, 8, 10], top: 10 });
    expect(niceIntTicks(100)).toEqual({ ticks: [0, 50, 100, 150], top: 150 });
  });
  it('末刻度始终 ≥ 数据最大值的 1.08 倍域（不悬空中段）', () => {
    for (const maxV of [1, 2, 5, 7, 13, 40, 120]) {
      const { ticks, top } = niceIntTicks(maxV);
      expect(top).toBeGreaterThanOrEqual(maxV * 1.08);
      expect(ticks[ticks.length - 1]).toBe(top);
      expect(ticks[0]).toBe(0);
    }
  });
});

describe('normalizeCharts timeline', () => {
  const asTimeline = (s: ChartSpecVM) => s as Extract<ChartSpecVM, { kind: 'timeline' }>;

  it('timeline 先于 line 判定（子串陷阱）+ 事件键回退与状态归一', () => {
    const specs = normalizeCharts([
      {
        type: 'timeline',
        title: '故障演进',
        events: [
          { time: '14:02', label: '网关 5xx 突增', status: 'down', desc: '错误率 0.1%→7%' },
          { at: '14:05', name: '上游超时', state: '警告' },
          { t: '14:20', event: '恢复', health: 'healthy', detail: '滚动重启完成' },
        ],
      },
    ]);
    expect(specs).toHaveLength(1);
    const tl = asTimeline(specs[0]);
    expect(tl.kind).toBe('timeline');
    expect(tl.events[0]).toEqual({ time: '14:02', label: '网关 5xx 突增', status: 'down', desc: '错误率 0.1%→7%' });
    expect(tl.events[1]).toEqual({ time: '14:05', label: '上游超时', status: 'warn', desc: undefined });
    expect(tl.events[2]).toEqual({ time: '14:20', label: '恢复', status: 'ok', desc: '滚动重启完成' });
  });

  it('中文别名/缺 type 按 events 推断/timeseries 仍归 line', () => {
    expect(asTimeline(normalizeCharts([{ type: '时间线', events: [{ label: 'a' }] }])[0]).kind).toBe('timeline');
    expect(asTimeline(normalizeCharts([{ events: [{ label: 'a' }] }])[0]).kind).toBe('timeline');
    expect(normalizeCharts([{ type: 'timeseries', series: [{ points: [{ v: 1 }, { v: 2 }] }] }])[0].kind).toBe('line');
  });

  it('label/desc 互回退，全缺事件丢弃；空事件剔除整 spec', () => {
    const specs = normalizeCharts([{ type: 'timeline', events: [{ desc: '仅 desc' }, { time: '9' }, 'garbage'] }]);
    const tl = asTimeline(specs[0]);
    expect(tl.events).toHaveLength(1);
    expect(tl.events[0].label).toBe('仅 desc');
    expect(normalizeCharts([{ type: 'timeline', events: [] }, { type: 'timeline' }])).toHaveLength(0);
  });

  it('事件上限 40 截断（与 Go 侧 chartEvents 同语义）', () => {
    const many = Array.from({ length: 45 }, (_, i) => ({ label: `ev${i}` }));
    expect(asTimeline(normalizeCharts([{ type: 'timeline', events: many }])[0]).events).toHaveLength(40);
  });
});
