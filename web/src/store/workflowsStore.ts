// 工作流域共享 store（批610，对标 ZCode automationManagementStore 的列表/CRUD/失效协同）：
// 把 WorkflowsView 三 Tab（flows/schedules/runs）各自 useState+useListResource 的分散拉取，
// 收敛成单一 store——chains/automations/alertRoutes 三清单同载，写操作后全量重拉（ZCode 同款），
// 触发器 join（collectWorkflowTriggers 视图层合并）下沉为 store 选择器。
//
// 为什么不直接用 useListResource：它需要 mount 拉一次 + 操作后 refetch；三 Tab 各自一份会让
// ChainsView/AutomationsView/WorkflowRunsTab 拉 4 个端点各自为政、无失效协同（批次六百一十
// 痛点 4「触发器聚合在视图层、无共享 store、无轮询」）。store 化后：任一写操作（建链/启停/
// 建定时/裁决路由）调 refreshAll() 三清单一起重拉，跨 Tab 看同一份真值。
import { errMsg } from '../api/client';
import { create } from 'zustand';
import * as autoApi from '../api/automations';
import * as chainsApi from '../api/chains';
import type { AutomationRunView, AutomationView, ChainAlertRouteView, ChainTemplateView } from '../types/api';

// 触发器视图（collectWorkflowTriggers 的 store 形态）：单链的定时触发 + 告警路由。
export interface ChainTriggers {
  schedules: AutomationView[];
  alertRoutes: ChainAlertRouteView[];
}

export interface WorkflowsState {
  chains: ChainTemplateView[];
  automations: AutomationView[];
  alertRoutes: ChainAlertRouteView[];
  loading: boolean;
  loaded: boolean;
  error: string | null;
  /** 装载（mount 调一次；loaded 后不再重复拉——写操作用 refreshAll 失效重拉） */
  loadAll: () => Promise<void>;
  /** 写操作后全量重拉（ZCode「每次写成功后全量重拉」同款；失败保留旧值只标 error） */
  refreshAll: () => Promise<void>;
  /** 单链触发器视图（join 下沉：schedule entry=chain+expert_slug=slug / alertRoutes chain=slug） */
  triggersFor: (slug: string) => ChainTriggers;
  /** 定时任务运行历史（automationId 空=全局簿记） */
  loadRuns: (automationId?: string, limit?: number, offset?: number) => Promise<AutomationRunView[]>;
}

async function fetchAll(): Promise<Pick<WorkflowsState, 'chains' | 'automations' | 'alertRoutes'>> {
  const [chainsRes, autosRes, routesRes] = await Promise.all([
    chainsApi.listChains().catch(() => ({ chains: [] as ChainTemplateView[] })),
    autoApi.listAutomations().catch(() => ({ automations: [] as AutomationView[] })),
    chainsApi.getChainAlertRoutes().catch(() => ({ routes: [] as ChainAlertRouteView[] })),
  ]);
  return {
    chains: chainsRes.chains ?? [],
    automations: autosRes.automations ?? [],
    alertRoutes: routesRes.routes ?? [],
  };
}

export const useWorkflowsStore = create<WorkflowsState>((set, get) => ({
  chains: [],
  automations: [],
  alertRoutes: [],
  loading: false,
  loaded: false,
  error: null,

  loadAll: async () => {
    if (get().loading || get().loaded) return; // 已在拉/已载：防 mount 抖动双拉
    set({ loading: true, error: null });
    try {
      set({ ...(await fetchAll()), loading: false, loaded: true });
    } catch (e) {
      // fetchAll 内部已逐端点 catch 兜底成空数组——此处仅兜编程期异常；保留旧值。
      set({ loading: false, error: errMsg(e, '工作流清单加载失败') });
    }
  },

  refreshAll: async () => {
    set({ loading: true });
    try {
      set({ ...(await fetchAll()), loading: false, loaded: true, error: null });
    } catch (e) {
      set({ loading: false, error: errMsg(e, '工作流清单刷新失败') });
    }
  },

  triggersFor: (slug) => {
    const { automations, alertRoutes } = get();
    return {
      schedules: automations.filter((a) => a.entry === 'chain' && a.expert_slug === slug),
      alertRoutes: alertRoutes.filter((r) => r.chain === slug),
    };
  },

  loadRuns: async (automationId = '', limit = 50, offset = 0) => {
    const res = await autoApi.listAutomationRuns(automationId, limit, offset);
    return res.runs ?? [];
  },
}));
