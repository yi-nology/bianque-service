// noticeText 单测：操作审计门文案——裁决类走「工具调用 → 裁决」模板；切换类（权限档/
// 模型档案）按 from → to 人话化。真机 sess-1009-g4mhfrxy 实弹：切换类曾落进
// 「操作审计：工具调用 policy_mode_switch → 未知」，此文件钉住不再回退。
import { describe, expect, it } from 'vitest';
import { turnNotice } from './noticeText';
import { auditNotice } from './noticeText';
import type { WireEvent } from '../types/domain';

function ev(payload: Record<string, unknown>, level: WireEvent['level'] = 'info'): WireEvent {
  return { id: 1, type: 'operation_audited', level, session_id: 's1', occurred_at: '2026-10-09T17:12:58Z', payload };
}

describe('auditNotice 切换类', () => {
  it('权限档切换按档位人话 from → to，不再出「工具调用 … → 未知」', () => {
    const n = auditNotice(ev({ op_type: 'policy_mode_switch', from: 'confirm', to: 'plan' }));
    expect(n.text).toContain('权限档切换');
    expect(n.text).toContain('只出方案不执行'); // plan 档 POLICY_MODE_PLAIN 词表
    expect(n.text).toContain('→');
    expect(n.text).not.toContain('未知');
    expect(n.text).not.toContain('工具调用');
    expect(n.subtle).toBe(false);
    expect(n.level).toBe('info');
  });

  it('切 full 档继承事件 warn 级（全免档必须醒目）', () => {
    const n = auditNotice(ev({ op_type: 'policy_mode_switch', from: 'confirm', to: 'full' }, 'warn'));
    expect(n.level).toBe('warn');
    expect(n.subtle).toBe(false);
  });

  it('模型档案切换带 reason 附注；空档案显示「平台缺省」', () => {
    const n = auditNotice(ev({ op_type: 'model_profile_switch', from: '', to: 'qwen3.8-flash', reason: 'plan_handoff' }));
    expect(n.text).toBe('模型档案切换：平台缺省 → qwen3.8-flash（plan_handoff）');
    expect(n.subtle).toBe(false);
  });

  it('from==to 原地操作弱化成一行（真机空→空蓝卡噪音）', () => {
    const n = auditNotice(ev({ op_type: 'model_profile_switch', from: '', to: '' }));
    expect(n.text).toBe('模型档案：平台缺省（未变更）');
    expect(n.subtle).toBe(true);
  });
});

describe('auditNotice 裁决类（既有语义不回归）', () => {
  it('白名单自动放行 subtle 弱化', () => {
    const n = auditNotice(
      ev({ op_type: 'tool_call', tool: 'get_performance_snapshot', verdict: 'auto_proceed', rule_id: 'readonly_allowlist', reason: '白名单内只读采集工具' }),
    );
    expect(n.text).toBe('操作审计：工具调用 get_performance_snapshot → 自动放行（readonly_allowlist） 白名单内只读采集工具');
    expect(n.subtle).toBe(true);
    expect(n.level).toBe('info');
  });

  it('need_human 升 warn；deny 升 error', () => {
    expect(auditNotice(ev({ op_type: 'tool_call', tool: 'rm', verdict: 'need_human' })).level).toBe('warn');
    expect(auditNotice(ev({ op_type: 'tool_call', tool: 'rm', verdict: 'deny' })).level).toBe('error');
    expect(auditNotice(ev({ op_type: 'tool_call', tool: 'rm', verdict: 'deny' })).subtle).toBe(false);
  });

  it('方案提审渲染风险等级而非工具调用', () => {
    const n = auditNotice(ev({ op_type: 'plan_submit', verdict: 'plan_only', risk_level: '3' }));
    expect(n.text).toContain('方案提审（风险 L3）');
    expect(n.text).toContain('只审不执行');
  });
});

describe('turnNotice 轮次括号（批三百零一显形）', () => {
  const tev = (type: string, payload: Record<string, unknown>) => ({ type, payload }) as never;

  it('turn_started 开括号 subtle 低噪', () => {
    const n = turnNotice(tev('turn_started', { entry: 'incident' }));
    expect(n).toMatchObject({ level: 'info', subtle: true, text: '轮次开始' });
  });

  it('loop 正常收口 subtle 带状态', () => {
    const n = turnNotice(tev('turn_ended', { status: 'succeeded', closed_by: 'loop' }));
    expect(n).toMatchObject({ level: 'info', subtle: true });
    expect(n.text).toContain('轮次收口');
    expect(n.text).toContain('succeeded');
  });

  it('panic 异常收口 warn 带 error 原文', () => {
    const n = turnNotice(tev('turn_ended', { status: 'failed', closed_by: 'panic', error: 'boom' }));
    expect(n.level).toBe('warn');
    expect(n.subtle).toBe(false);
    expect(n.text).toContain('panic');
    expect(n.text).toContain('boom');
  });

  it('recovery 恢复机制收口 warn', () => {
    const n = turnNotice(tev('turn_ended', { status: 'failed', closed_by: 'recovery' }));
    expect(n.level).toBe('warn');
    expect(n.text).toContain('恢复机制收口');
  });

  it('boot-reconcile=进程停机后启动对账补记（中断轮显形）', () => {
    const n = turnNotice(tev('turn_ended', { status: 'failed', closed_by: 'boot-reconcile' }));
    expect(n.level).toBe('warn');
    expect(n.text).toContain('启动对账补记');
  });
});
