// 术语人话化映射直测：四档全覆盖 / 未知回落 null / 选项表与映射档位一致（防两表漂移）。
import { describe, expect, it } from 'vitest';
import { POLICY_MODE_OPTIONS, POLICY_MODE_PLAIN, policyModePlain } from './vocab';

describe('policyModePlain', () => {
  it('四档全有映射且语义件齐全', () => {
    for (const m of ['confirm', 'auto', 'plan', 'full']) {
      const p = policyModePlain(m);
      expect(p).not.toBeNull();
      expect(p!.label.length).toBeGreaterThan(0);
      expect(p!.detail.length).toBeGreaterThan(0);
    }
  });

  it('未知/空档位返回 null（调用方回落原值展示）', () => {
    expect(policyModePlain('weird')).toBeNull();
    expect(policyModePlain('')).toBeNull();
    expect(policyModePlain(undefined)).toBeNull();
    expect(policyModePlain(null)).toBeNull();
  });

  it('选项表与映射表档位一致（防两表漂移）', () => {
    expect(POLICY_MODE_OPTIONS.map((o) => o.value)).toEqual(Object.keys(POLICY_MODE_PLAIN));
  });
});
