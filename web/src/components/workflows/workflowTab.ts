// 工作流页 Tab 工具（批次一百七十二建，一百七十四扩第三 Tab；批六百一十扩 edit 深链）：
// tab 事实源=hash ?tab=，编辑态事实源=hash &edit=<automationId>（定时任务编辑页深链，
// 会话轮尾 cron 结果卡/巡检建议卡直达）。独立小模块防循环引用（ChainsView 的内置流卡
// 要跳 schedules，不经 WorkflowsView）。
import { useEffect, useState } from 'react';

export type WorkflowTab = 'flows' | 'schedules' | 'runs';

export function readWorkflowTab(): WorkflowTab {
  try {
    const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
    if (m && (m[1] === 'schedules' || m[1] === 'runs')) return m[1];
  } catch {
    /* hash 不可读落缺省 */
  }
  return 'flows';
}

// edit 深链读：#/workflows?tab=schedules&edit=<automationId>。返回 automationId；无则 null。
// 新建态不占用 edit 参（EditView 内部区分 editingId===null → 新建）。
export function readWorkflowEditId(): string | null {
  try {
    const m = window.location.hash.match(/[?&]edit=([^&]+)/);
    if (m && m[1]) return decodeURIComponent(m[1]);
  } catch {
    /* hash 不可读落缺省 */
  }
  return null;
}

// 写 edit 进地址（同值不动防 hashchange 抖动）；editId=null 清除编辑态（回列表）。
export function switchWorkflowEdit(editId: string | null, tab: WorkflowTab = 'schedules'): void {
  const base = tab === 'flows' ? '#/workflows' : `#/workflows?tab=${tab}`;
  const target = editId ? `${base}${base.includes('?') ? '&' : '?'}edit=${encodeURIComponent(editId)}` : base;
  if (window.location.hash !== target) window.location.hash = target;
}

// 写 tab 进地址（同值不动防 hashchange 抖动）；hashchange 由页组件监听回读，
// 前进/后退/命令面板深链同一事实源。
export function switchWorkflowTab(tab: WorkflowTab): void {
  const target = tab === 'flows' ? '#/workflows' : `#/workflows?tab=${tab}`;
  if (window.location.hash !== target) window.location.hash = target;
}

// hash ?tab= 单源 hook（hashchange 回读，前进/后退可用）。
export function useWorkflowTab(): [WorkflowTab, (t: WorkflowTab) => void] {
  const [tab, setTab] = useState<WorkflowTab>(readWorkflowTab);
  useEffect(() => {
    const onHash = () => setTab(readWorkflowTab());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  return [tab, switchWorkflowTab];
}

// edit 深链单源 hook（与 useWorkflowTab 同构；hashchange 回读，直达/前进/后退可用）。
export function useWorkflowEditId(): [string | null, (id: string | null) => void] {
  const [editId, setEditId] = useState<string | null>(readWorkflowEditId);
  useEffect(() => {
    const onHash = () => setEditId(readWorkflowEditId());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  return [editId, switchWorkflowEdit];
}
