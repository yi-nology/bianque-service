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

// ── 触发来源徽标（批次一百七十七）──
// Creator 值族对齐 model/status.go 前缀常量（alerts:/automation:/im:/webhook:/ticket:/
// mcp:/eval:；人工= user:<identity>）。链会话现实值域=手动(user:)/定时(automation:)/
// 告警(alerts:)三族，其余机器前缀兜底显形防裸串。
export interface WorkflowSourceTag {
  kind: 'manual' | 'automation' | 'alert' | 'machine' | 'other';
  label: string;
  color: string;
  // automation:<id> / user:<identity> 的引用段（自动化 id 供 join 规则名）
  ref?: string;
}

export function sourceTagOf(source?: string | null): WorkflowSourceTag {
  const v = source ?? '';
  if (v.startsWith('automation:')) return { kind: 'automation', label: '定时', color: 'geekblue', ref: v.slice('automation:'.length) };
  if (v.startsWith('alerts:')) return { kind: 'alert', label: '告警', color: 'orange' };
  if (v.startsWith('user:')) return { kind: 'manual', label: '手动', color: 'green', ref: v.slice('user:'.length) };
  if (v.startsWith('im:') || v.startsWith('webhook:') || v.startsWith('ticket:') || v.startsWith('mcp:') || v.startsWith('eval:')) {
    return { kind: 'machine', label: '机器', color: 'default' };
  }
  if (!v) return { kind: 'other', label: '', color: 'default' };
  return { kind: 'other', label: v, color: 'default' };
}
