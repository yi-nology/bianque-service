// normalizeCharts 全分支：数组/对象/垃圾输入、type 归一与推断、键名回退、脏数据剔除。
import { describe, expect, it } from 'vitest';
import { fmtNum, normalizeCharts } from './charts';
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

describe('fmtNum', () => {
  it('智能小数位', () => {
    expect(fmtNum(123.4)).toBe('123');
    expect(fmtNum(12.34)).toBe('12.3');
    expect(fmtNum(0.456)).toBe('0.46');
    expect(fmtNum(0)).toBe('0.00');
  });
});
