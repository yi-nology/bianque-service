// 耗时构成判据（批次四百四十七）。
//
// 钉住的是**语义**（端到端 = 执行 + 审批等待）与**边界**（无时间数据不显 0 /
// 运行中算到此刻 / 未决审批仍在累计）——这三条是「耗时可见」不误导运维的全部依据。
import { describe, expect, it } from 'vitest';
import { computeSessionTiming, formatElapsed } from './elapsed';

const T0 = Date.parse('2026-10-25T10:00:00Z');
const at = (offsetSec: number) => new Date(T0 + offsetSec * 1000).toISOString();
const ms = (offsetSec: number) => T0 + offsetSec * 1000;

describe('computeSessionTiming', () => {
  it('无环节 ⇒ 无时间数据（不显 0，避免「0 秒」误导）', () => {
    const t = computeSessionTiming([], [], T0);
    expect(t.hasTiming).toBe(false);
    const t2 = computeSessionTiming(undefined, undefined, T0);
    expect(t2.hasTiming).toBe(false);
  });

  it('端到端 = 执行 + 审批等待（审批等待单列，不混进执行）', () => {
    // 执行 0→60s，审批提审于 10s、决策于 50s（等待 40s）。
    const t = computeSessionTiming(
      [{ started_at: at(0), finished_at: at(60) }],
      [{ session_id: 's1', created_at: at(10), decided_at: at(50) }],
      ms(60),
    );
    expect(t.hasTiming).toBe(true);
    expect(t.totalMs).toBe(60_000);
    expect(t.waitingMs).toBe(40_000);
    expect(t.activeMs).toBe(20_000);
    expect(t.pendingApprovals).toBe(0);
  });

  it('运行中（环节未收尾）⇒ 端到端算到此刻', () => {
    const t = computeSessionTiming([{ started_at: at(0) }], [], ms(90));
    expect(t.totalMs).toBe(90_000);
    expect(t.hasTiming).toBe(true);
  });

  it('未决审批 ⇒ 等待累计到此刻且计入未决数', () => {
    const t = computeSessionTiming(
      [{ started_at: at(0), finished_at: at(30) }],
      [{ session_id: 's1', created_at: at(20) }],
      ms(30),
    );
    expect(t.pendingApprovals).toBe(1);
    expect(t.waitingMs).toBe(10_000);
  });

  it('多环节取首末（不是逐环节相加）', () => {
    const t = computeSessionTiming(
      [
        { started_at: at(5), finished_at: at(20) },
        { started_at: at(0), finished_at: at(60) },
      ],
      [],
      ms(60),
    );
    expect(t.totalMs).toBe(60_000);
  });

  it('等待超过端到端时执行额不为负（钳 0）', () => {
    const t = computeSessionTiming(
      [{ started_at: at(0), finished_at: at(10) }],
      [{ created_at: at(0), decided_at: at(120) }],
      ms(120),
    );
    expect(t.activeMs).toBe(0);
    expect(t.waitingMs).toBe(120_000);
  });

  it('时间字段非法/缺失 ⇒ 忽略该环节（不产出假数据）', () => {
    const t = computeSessionTiming([{ started_at: 'not-a-date' }], [], T0);
    expect(t.hasTiming).toBe(false);
  });
});

describe('formatElapsed', () => {
  it('秒 / 分 / 时 / 天四档', () => {
    expect(formatElapsed(47_000)).toBe('47s');
    expect(formatElapsed(8 * 60_000 + 2_000)).toBe('8m02s');
    expect(formatElapsed(63 * 60_000 + 5_000)).toBe('1h03m');
    expect(formatElapsed(50 * 3600_000)).toBe('2d02h');
  });
  it('不足 1 秒 ⇒ 「<1s」（不显「0s」——像故障）', () => {
    expect(formatElapsed(0)).toBe('<1s');
    expect(formatElapsed(999)).toBe('<1s');
    expect(formatElapsed(1000)).toBe('1s');
  });
  it('非法/负值 ⇒ 破折号（不显 0 秒）', () => {
    expect(formatElapsed(-1)).toBe('—');
    expect(formatElapsed(Number.NaN)).toBe('—');
  });
});
