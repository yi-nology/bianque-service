// 工作流触发器聚合纯函数直测（批次一百七十二）：定时触发=entry=chain 且 expert_slug=链 slug；
// 事件触发=告警路由 chain=链 slug。其余入口/其余目标的规则不串。
import { describe, expect, it } from 'vitest';
import { collectWorkflowTriggers, sourceTagOf } from './workflowTriggers';
import type { AutomationView, ChainAlertRouteView } from '../types/api';

const auto = (over: Partial<AutomationView>): AutomationView =>
  ({ id: 'a1', title: 't', enabled: true, trigger_type: 'cron', cron_expr: '0 9 * * *', entry: 'patrol', expert_slug: '', ...over }) as AutomationView;

const route = (over: Partial<ChainAlertRouteView>): ChainAlertRouteView =>
  ({ chain: 'workflow/custom/a', status: 'enabled', ...over }) as ChainAlertRouteView;

describe('collectWorkflowTriggers', () => {
  it('命中 entry=chain 且 expert_slug 匹配的定时规则', () => {
    const r = collectWorkflowTriggers('workflow/custom/a', [
      auto({ id: 'a1', entry: 'chain', expert_slug: 'workflow/custom/a' }),
      auto({ id: 'a2', entry: 'patrol' }),
      auto({ id: 'a3', entry: 'chain', expert_slug: 'workflow/custom/b' }),
    ], []);
    expect(r.schedules).toHaveLength(1);
    expect(r.schedules[0].id).toBe('a1');
  });

  it('命中 chain 字段匹配的告警路由，状态不过滤（停用/缺失也计入由 UI 标色）', () => {
    const r = collectWorkflowTriggers('workflow/custom/a', [], [
      route({ chain: 'workflow/custom/a' }),
      route({ chain: 'workflow/custom/b' }),
      route({ chain: 'workflow/custom/a', status: 'missing' }),
    ]);
    expect(r.alertRoutes).toHaveLength(2);
  });

  it('空入参返回双空', () => {
    expect(collectWorkflowTriggers('x', [], [])).toEqual({ schedules: [], alertRoutes: [] });
  });
});

describe('sourceTagOf', () => {
  it('三族现实值域映射（手动/定时/告警）+ 机器前缀兜底 + 空值', () => {
    expect(sourceTagOf('user:alice')).toEqual({ kind: 'manual', label: '手动', color: 'green', ref: 'alice' });
    expect(sourceTagOf('automation:auto-1')).toEqual({ kind: 'automation', label: '定时', color: 'geekblue', ref: 'auto-1' });
    expect(sourceTagOf('alerts:webhook')).toEqual({ kind: 'alert', label: '告警', color: 'orange' });
    expect(sourceTagOf('im:loopback').label).toBe('机器');
    expect(sourceTagOf('')).toEqual({ kind: 'other', label: '', color: 'default' });
    expect(sourceTagOf(undefined).label).toBe('');
  });
});
