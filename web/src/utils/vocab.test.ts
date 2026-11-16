// 术语人话化映射直测：四档全覆盖 / 未知回落 null / 选项表与映射档位一致（防两表漂移）
// + entry 三型/request_type 开放枚举兜底/运行状态与合议立场词表（批次三十三）。
import { describe, expect, it } from 'vitest';
import {
  ENTRY_PLAIN,
  POLICY_MODE_OPTIONS,
  POLICY_MODE_PLAIN,
  REQUEST_TYPE_PLAIN,
  RUN_STATUS_TAG,
  VERDICT_STANCE_META,
  entryPlain,
  policyModePlain,
  requestTypePlain,
} from './vocab';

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

describe('entryPlain', () => {
  it('三型+工作流全覆盖（查询为唯一译名，消除查询/问询漂移）', () => {
    expect(entryPlain('incident')).toBe('报障');
    expect(entryPlain('patrol')).toBe('巡检');
    expect(entryPlain('query')).toBe('查询');
    expect(entryPlain('chain')).toBe('工作流');
    expect(Object.keys(ENTRY_PLAIN).sort()).toEqual(['chain', 'incident', 'patrol', 'query']);
  });

  it('未知值回落原值，空值回落 fallback', () => {
    expect(entryPlain('nope')).toBe('nope');
    expect(entryPlain('', '—')).toBe('—');
    expect(entryPlain(undefined, '—')).toBe('—');
    expect(entryPlain(null)).toBe('');
  });
});

describe('requestTypePlain', () => {
  it('已知值映射（heal-plan 词面：kill/restart/tune 等）', () => {
    expect(requestTypePlain('tune')).toBe('参数调优');
    expect(requestTypePlain('kill')).toBe('终止进程');
    expect(requestTypePlain('package_install')).toBe('安装软件包');
    expect(requestTypePlain('mcp_tool')).toBe('Agent 工具调用');
  });

  it('开放枚举：未知值回落原值（L4 短语依赖原值口径）', () => {
    expect(requestTypePlain('some_custom_op')).toBe('some_custom_op');
    expect(requestTypePlain('')).toBe('');
    expect(requestTypePlain(undefined, '-')).toBe('-');
  });
});

describe('RUN_STATUS_TAG / VERDICT_STANCE_META', () => {
  it('运行状态四值齐全且语义件齐全', () => {
    for (const k of ['created', 'skipped_overlap', 'failed_enqueue', 'run_pending']) {
      expect(RUN_STATUS_TAG[k].label.length).toBeGreaterThan(0);
      expect(RUN_STATUS_TAG[k].color.length).toBeGreaterThan(0);
    }
  });

  it('合议立场三值与既有展示词一致（采信/存疑/否决）', () => {
    expect(VERDICT_STANCE_META.adopt).toEqual({ color: 'green', label: '采信' });
    expect(VERDICT_STANCE_META.dispute).toEqual({ color: 'orange', label: '存疑' });
    expect(VERDICT_STANCE_META.reject).toEqual({ color: 'red', label: '否决' });
    expect(Object.keys(REQUEST_TYPE_PLAIN).length).toBeGreaterThanOrEqual(8);
  });
});
