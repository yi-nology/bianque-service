// 溢出存档提示解析单测（批次二百九十一）：spillHintOf 双形态 + obsFromEvent tool_result
// 透传 spillLocator/spillTruncated（budgetTool 截断提示文案契约的消费面）。
import { describe, expect, it } from 'vitest';
import { obsFromEvent, programOf, spillHintOf, unwrapToolResult } from '../../runtime/projections/mappers';
import type { WireEvent } from '../../types/domain';

function ev(payload: Record<string, unknown>): WireEvent {
  return {
    id: 1,
    session_id: 's1',
    type: 'tool_result',
    level: 'info',
    payload,
    occurred_at: '2026-10-11T00:00:00Z',
  } as unknown as WireEvent;
}

describe('spillHintOf', () => {
  it('retrievable 形态解析定位符', () => {
    const out = '头部…【输出超预算已截断：省略中段 90000 字节（全长 100000）；全文已存档 spill:1760000000000000000-spill.txt——需要中段原文时用 read_spill 工具分页取回（name="1760000000000000000-spill.txt"，offset/limit 续页）；优先仍建议用采集工具的过滤/分页参数缩小范围重查】…尾部';
    expect(spillHintOf(out)).toEqual({ locator: '1760000000000000000-spill.txt', truncated: true });
  });

  it('存量落盘路径形态只标截断（无定位符）', () => {
    const out = '头部…【输出超预算已截断：省略中段 90000 字节（全长 100000）；全文已落盘: data/spills/s1/x-spill.txt；建议改用工具的过滤/分页参数缩小范围重查】…尾部';
    expect(spillHintOf(out)).toEqual({ locator: undefined, truncated: true });
  });

  it('正常输出零标记', () => {
    expect(spillHintOf('一切正常的巡检输出')).toEqual({ truncated: false });
    expect(spillHintOf('')).toEqual({ truncated: false });
  });
});

describe('obsFromEvent tool_result', () => {
  it('截断输出携带 spill 字段', () => {
    const obs = obsFromEvent(
      ev({ tool: 'get_logs', result: '…【输出超预算已截断：省略中段 5000 字节（全长 9000）；全文已存档 spill:42-spill.txt——用 read_spill 取回】…', agent: 'a', latency_ms: 12 }),
    );
    expect(obs?.type).toBe('tool-result');
    if (obs?.type !== 'tool-result') throw new Error('unreachable');
    expect(obs.spillLocator).toBe('42-spill.txt');
    expect(obs.spillTruncated).toBe(true);
    expect(obs.tool).toBe('get_logs');
  });

  it('正常输出无 spill 字段（undefined 而非 false，VM 保持轻量）', () => {
    const obs = obsFromEvent(ev({ tool: 'get_logs', result: 'normal output', agent: 'a' }));
    if (obs?.type !== 'tool-result') throw new Error('expected tool-result');
    expect(obs.spillLocator).toBeUndefined();
    expect(obs.spillTruncated).toBeUndefined();
  });

  it('unwrapToolResult 契约不回归（信封剥壳仍先行）', () => {
    expect(unwrapToolResult('{"content":[{"type":"text","text":"inner"}]}')).toBe('inner');
  });
});

describe('spill 结构化字段双通道（批三百零一）', () => {
  it('payload.spill/spill_truncated 优先：result 被头截 2000 字符吃掉提示也能出徽标', () => {
    const obs = obsFromEvent(
      ev({
        tool: 'get_logs',
        result: '头两行就截没了', // 提示文本不在 result 里（默认 64KB 预算实弹形态）
        agent: 'a',
        spill: '77-spill.txt',
        spill_truncated: true,
      }),
    );
    if (obs?.type !== 'tool-result') throw new Error('expected tool-result');
    expect(obs.spillLocator).toBe('77-spill.txt');
    expect(obs.spillTruncated).toBe(true);
  });

  it('旧事件无结构化字段回落文本解析（契约不变）', () => {
    const obs = obsFromEvent(
      ev({
        tool: 'get_logs',
        result: '…【输出超预算已截断：省略中段 10 字节（全长 20）；全文已存档 spill:88-spill.txt——用 read_spill 取回】…',
        agent: 'a',
      }),
    );
    if (obs?.type !== 'tool-result') throw new Error('expected tool-result');
    expect(obs.spillLocator).toBe('88-spill.txt');
    expect(obs.spillTruncated).toBe(true);
  });
});

describe('programOf（批三百零八程序卡）', () => {
  it('run_program 参数解析程序体', () => {
    const args = JSON.stringify({ program: 'return 42;' });
    expect(programOf('run_program', args)).toBe('return 42;');
  });
  it('非 run_program/无 program/空程序体/坏 JSON → undefined', () => {
    expect(programOf('get_logs', JSON.stringify({ program: 'x' }))).toBeUndefined();
    expect(programOf('run_program', JSON.stringify({ other: 1 }))).toBeUndefined();
    expect(programOf('run_program', JSON.stringify({ program: '  ' }))).toBeUndefined();
    expect(programOf('run_program', 'not-json')).toBeUndefined();
    expect(programOf('run_program', '')).toBeUndefined();
  });
});
