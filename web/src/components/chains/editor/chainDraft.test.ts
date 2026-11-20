// @vitest-environment jsdom
// 画布草稿存取（批620）：round-trip、v 不符拒载、键空间隔离。
import { beforeEach, describe, expect, it } from 'vitest';
import { chainDraftKey, clearChainDraft, loadChainDraft, saveChainDraft } from './chainDraft';

beforeEach(() => {
  clearChainDraft(chainDraftKey('c1'));
  clearChainDraft(chainDraftKey(null));
});

describe('chainDraft', () => {
  it('round-trip 保存与读回（含 teamId）', () => {
    saveChainDraft(chainDraftKey('c1'), {
      v: 1, savedAt: 123, slug: 'workflow/custom/a', name: 'A', description: 'd', teamId: 't1', yaml: 'version: 3\n',
    });
    const d = loadChainDraft(chainDraftKey('c1'));
    expect(d?.slug).toBe('workflow/custom/a');
    expect(d?.teamId).toBe('t1');
    expect(d?.yaml).toBe('version: 3\n');
    expect(d?.savedAt).toBe(123);
  });

  it('版本不符/形状破损拒载（不产生半截恢复）', () => {
    localStorage.setItem(chainDraftKey('c1'), JSON.stringify({ v: 2, slug: 'x', yaml: '' }));
    expect(loadChainDraft(chainDraftKey('c1'))).toBeNull();
    localStorage.setItem(chainDraftKey('c1'), 'not-json');
    expect(loadChainDraft(chainDraftKey('c1'))).toBeNull();
  });

  it('键空间：编辑链与新建互不串', () => {
    saveChainDraft(chainDraftKey('c1'), { v: 1, savedAt: 1, slug: 's1', name: '', description: '', yaml: 'a' });
    saveChainDraft(chainDraftKey(null), { v: 1, savedAt: 2, slug: 's2', name: '', description: '', yaml: 'b' });
    expect(loadChainDraft(chainDraftKey('c1'))?.yaml).toBe('a');
    expect(loadChainDraft(chainDraftKey(null))?.yaml).toBe('b');
    clearChainDraft(chainDraftKey('c1'));
    expect(loadChainDraft(chainDraftKey('c1'))).toBeNull();
  });
});
