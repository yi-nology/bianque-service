// 工作流触发器聚合（批次一百七十二）：定时触发 = automation(entry=chain, expert_slug=链 slug)；
// 事件触发 = 告警路由(chain=链 slug)。纯数据收拢——后端零变更，两张既有清单的视图层合并。
import type { AutomationView, ChainAlertRouteView } from '../types/api';

export interface WorkflowTriggers {
  schedules: AutomationView[];
  alertRoutes: ChainAlertRouteView[];
}

export function collectWorkflowTriggers(
  slug: string,
  automations: AutomationView[],
  alertRoutes: ChainAlertRouteView[],
): WorkflowTriggers {
  return {
    schedules: automations.filter((a) => a.entry === 'chain' && a.expert_slug === slug),
    alertRoutes: alertRoutes.filter((r) => r.chain === slug),
  };
}
