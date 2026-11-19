// slugHintOf（批617 新建态引导）：名称→slug 片段。判据=产出必定落在 CUSTOM_SLUG_RE
// 的字符集（[a-z0-9-]）；中文/符号压成 '-'；无可保留字符返回空串（调用方不动 slug）。
import { describe, expect, it } from 'vitest';
import { slugHintOf } from './helpers';
import { CUSTOM_SLUG_RE } from './constants';

describe('slugHintOf', () => {
  it('常规名称：小写化、空白/符号压成单个 -、首尾剥除', () => {
    expect(slugHintOf('Disk Triage')).toBe('disk-triage');
    expect(slugHintOf('  Disk  Triage!! ')).toBe('disk-triage');
    expect(slugHintOf('oom--crash')).toBe('oom-crash');
  });

  it('中文名派生空串（不产出不可用 slug）；中英混合保留 ascii 段', () => {
    expect(slugHintOf('磁盘巡检')).toBe('');
    expect(slugHintOf('磁盘巡检 disk check')).toBe('disk-check');
  });

  it('截断 40 字符且截断点不留尾 -', () => {
    const s = slugHintOf('a'.repeat(50));
    expect(s.length).toBe(40);
    const t = slugHintOf('a'.repeat(39) + ' b');
    expect(t.length).toBeLessThanOrEqual(40);
    expect(t.endsWith('-')).toBe(false);
  });

  it('产出恒满足 CUSTOM_SLUG_RE 字符集（非空时）', () => {
    for (const name of ['Disk Triage', 'a_b.c', 'X 100%', '磁盘 disk']) {
      const s = slugHintOf(name);
      if (s) expect(CUSTOM_SLUG_RE.test(`workflow/custom/${s}`)).toBe(true);
    }
  });
});