// expertsStore：启停乐观更新 + 失败回滚；名册排序分组依赖服务端（store 只透传）。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useExpertsStore } from './expertsStore';
import type { ExpertView } from '../types/api';
import { expertUIRegistry } from '../components/experts/registry';
import { GROUP_NAMES } from '../components/experts/registry';

const base: ExpertView = {
  slug: 'specialists/io-analysis',
  name: 'IO与存储分析Agent',
  pack: 'os-basics',
  layer: 'expert',
  kind: 'llm',
  route_priority: 'P6',
  route_group: 'storage',
  route_keywords: [],
  domain: [],
  symptoms: [],
  route_desc: '',
  enabled: true,
  locked: false,
  extras: {},
  skills: [],
  file_skills: [],
  overridden: false,
  grants: [],
  grant_tools: [],
  runs: 0,
  success_rate: 0,
  chain_refs: [],
};

describe('expertsStore', () => {
  beforeEach(() => {
    useExpertsStore.setState({ experts: [], groups: [], loading: false, loaded: false, reloadWarnings: [] });
    vi.restoreAllMocks();
  });

  it('toggle 乐观更新成功后无需回拉', async () => {
    useExpertsStore.setState({ experts: [{ ...base }] });
    const spy = vi.spyOn(await import('../api/experts'), 'setExpertEnabled').mockResolvedValue({ slug: base.slug, enabled: false });
    const fetchSpy = vi.spyOn(await import('../api/experts'), 'listExperts');
    const ok = await useExpertsStore.getState().toggle(base.slug, false);
    expect(ok).toBe(true);
    expect(useExpertsStore.getState().experts[0].enabled).toBe(false);
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(spy).toHaveBeenCalledWith(base.slug, false);
  });

  it('toggle 失败回滚（重拉服务端真值）', async () => {
    useExpertsStore.setState({ experts: [{ ...base }] });
    vi.spyOn(await import('../api/experts'), 'setExpertEnabled').mockRejectedValue(new Error('403'));
    vi.spyOn(await import('../api/experts'), 'listExperts').mockResolvedValue({
      experts: [{ ...base, enabled: true }],
      groups: [],
      all_skills: [],
    });
    const ok = await useExpertsStore.getState().toggle(base.slug, false);
    expect(ok).toBe(false);
    expect(useExpertsStore.getState().experts[0].enabled).toBe(true);
  });

  it('registry 未登记专家回退通用卡片（语义契约：空注册表）', () => {
    expect(Object.keys(expertUIRegistry)).toHaveLength(0);
    expect(GROUP_NAMES.storage).toBe('存储');
  });
});
