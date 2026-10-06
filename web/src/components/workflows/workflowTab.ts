// 工作流页 Tab 工具（批次一百七十二建，一百七十四扩第三 Tab）：tab 事实源=hash ?tab=。
// 独立小模块防循环引用（ChainsView 的内置流卡要跳 schedules，不经 WorkflowsView）。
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
