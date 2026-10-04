// 「诊断大脑」纯逻辑面测试（批次一百三十五）：事件→脑区映射、活跃度归一、回放截断、
// 丘脑投射线判据、事件卡文本。
import { describe, expect, it } from 'vitest';
import { eventCardText, projectionActive, regionActivities, regionOf } from './brain';
import type { WireEvent } from '../types/domain';

function ev(id: number, type: string, extra?: Record<string, unknown>): WireEvent {
  return {
    id, type, level: 'info', session_id: 's', payload: extra ?? {},
    occurred_at: '2026-10-05T10:00:00Z',
  } as unknown as WireEvent;
}

describe('brain 脑区映射与活跃度', () => {
  it('精确与前缀映射落对脑区；未知类型丢弃', () => {
    expect(regionOf('verdict_judged')?.key).toBe('orbitofrontal');
    expect(regionOf('memory_recalled')?.key).toBe('hippocampus');
    expect(regionOf('memory_atom_created')?.key).toBe('hippocampus'); // memory_* 前缀
    expect(regionOf('tool_result')?.key).toBe('cerebellum');
    expect(regionOf('chain_parallel')).toBeNull();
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

  it('事件卡文本：时间+类型+摘要位（preview 优先，tool_call 取 tool）', () => {
    expect(eventCardText(ev(1, 'memory_recalled', { preview: '患者档案…' }))).toContain('memory_recalled — 患者档案…');
    expect(eventCardText(ev(2, 'tool_call', { tool: 'get_logs' }))).toContain('— get_logs');
    expect(eventCardText(ev(3, 'reasoning'))).toMatch(/^10:00:00 reasoning$/);
  });
});
