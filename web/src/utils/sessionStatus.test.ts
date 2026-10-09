import { describe, expect, it } from 'vitest';
import { isTerminalStatus } from './sessionStatus';

describe('isTerminalStatus 终态判定单源（批次二百六十一）', () => {
  it('四终态为真', () => {
    for (const s of ['succeeded', 'failed', 'cancelled', 'timed_out']) {
      expect(isTerminalStatus(s)).toBe(true);
    }
  });

  it('活动态与挂起态为假', () => {
    for (const s of ['running', 'queued', 'pending_input', 'awaiting_approval', '']) {
      expect(isTerminalStatus(s)).toBe(false);
    }
    expect(isTerminalStatus(undefined)).toBe(false);
  });
});
