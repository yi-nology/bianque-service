// workflowsStore：三清单同载/写后全量重拉/触发器 join 选择器下沉（批610）。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useWorkflowsStore } from './workflowsStore';
import type { AutomationView, ChainAlertRouteView, ChainTemplateView } from '../types/api';

// api 模块 mock（loadRuns 透传 listAutomationRuns 一并钉）。
vi.mock('../api/automations', () => ({
  listAutomations: vi.fn(),
  listAutomationRuns: vi.fn(),
}));
vi.mock('../api/chains', () => ({
  listChains: vi.fn(),
  getChainAlertRoutes: vi.fn(),
}));

import * as autoApi from '../api/automations';
import * as chainsApi from '../api/chains';

const chain = (slug: string): ChainTemplateView =>
  ({ slug, name: slug, enabled: true }) as unknown as ChainTemplateView;
const auto = (id: string, entry: string, expertSlug: string): AutomationView =>
  ({ id, entry, expert_slug: expertSlug, status: 'active' }) as unknown as AutomationView;
const route = (chainSlug: string): ChainAlertRouteView =>
  ({ chain: chainSlug }) as unknown as ChainAlertRouteView;

function reset() {
  useWorkflowsStore.setState({
    chains: [], automations: [], alertRoutes: [], loading: false, loaded: false, error: null,
  });
}

describe('workflowsStore', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    reset();
  });

  it('loadAll 三清单同载 + loaded 幂等（二次调不重拉）', async () => {
    vi.mocked(chainsApi.listChains).mockResolvedValue({ chains: [chain('a')] } as never);
    vi.mocked(autoApi.listAutomations).mockResolvedValue({ automations: [auto('x', 'chain', 'a')] } as never);
    vi.mocked(chainsApi.getChainAlertRoutes).mockResolvedValue({ routes: [route('a')] } as never);

    await useWorkflowsStore.getState().loadAll();
    const s = useWorkflowsStore.getState();
    expect(s.chains).toHaveLength(1);
    expect(s.automations).toHaveLength(1);
    expect(s.alertRoutes).toHaveLength(1);
    expect(s.loaded).toBe(true);

    await useWorkflowsStore.getState().loadAll(); // loaded → 不重拉
    expect(chainsApi.listChains).toHaveBeenCalledTimes(1);
  });

  it('refreshAll 写后全量重拉（重新拉三端点）', async () => {
    vi.mocked(chainsApi.listChains).mockResolvedValue({ chains: [] } as never);
    vi.mocked(autoApi.listAutomations).mockResolvedValue({ automations: [] } as never);
    vi.mocked(chainsApi.getChainAlertRoutes).mockResolvedValue({ routes: [] } as never);
    await useWorkflowsStore.getState().loadAll();
    vi.mocked(chainsApi.listChains).mockResolvedValue({ chains: [chain('b')] } as never);
    await useWorkflowsStore.getState().refreshAll();
    expect(useWorkflowsStore.getState().chains).toHaveLength(1);
    expect(chainsApi.listChains).toHaveBeenCalledTimes(2); // load + refresh
  });

  it('单端点失败兜底空数组（不炸整载）', async () => {
    vi.mocked(chainsApi.listChains).mockRejectedValue(new Error('boom') as never);
    vi.mocked(autoApi.listAutomations).mockResolvedValue({ automations: [auto('x', 'patrol', '')] } as never);
    vi.mocked(chainsApi.getChainAlertRoutes).mockResolvedValue({ routes: [] } as never);
    await useWorkflowsStore.getState().loadAll();
    const s = useWorkflowsStore.getState();
    expect(s.chains).toEqual([]); // 失败端点兜底空
    expect(s.automations).toHaveLength(1); // 其余照常有
    expect(s.error).toBeNull(); // 单端点 catch 在 fetchAll 内,不冒 error
  });

  it('triggersFor 只 join 本链的定时(entry=chain+slug 匹配)与告警路由', () => {
    useWorkflowsStore.setState({
      automations: [
        auto('m1', 'chain', 'web-ops'),   // 命中:entry=chain+slug
        auto('m2', 'chain', 'db-ops'),    // 不命中:别的链
        auto('m3', 'patrol', 'web-ops'),  // 不命中:entry≠chain
      ],
      alertRoutes: [route('web-ops'), route('db-ops')],
    });
    const t = useWorkflowsStore.getState().triggersFor('web-ops');
    expect(t.schedules.map((s) => s.id)).toEqual(['m1']);
    expect(t.alertRoutes).toHaveLength(1);
    expect(t.alertRoutes[0].chain).toBe('web-ops');
  });

  it('loadRuns 透传 automationId/limit/offset', async () => {
    vi.mocked(autoApi.listAutomationRuns).mockResolvedValue({ runs: [{ id: 1 }] } as never);
    const runs = await useWorkflowsStore.getState().loadRuns('auto-1', 20, 40);
    expect(autoApi.listAutomationRuns).toHaveBeenCalledWith('auto-1', 20, 40);
    expect(runs).toHaveLength(1);
  });
});
