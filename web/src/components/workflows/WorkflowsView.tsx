// 工作流统一页（批次一百七十二，对标 ZCode 工作流/自动化 IA）：诊断链（编排定义）与
// 定时任务（调度触发）收敛为一个侧栏面。Tab 事实源 = hash ?tab=（flows 缺省 | schedules），
// 深链可定位（#/chains、#/automation 旧键经 assetNavStore LEGACY_VIEW_HASH 翻译进来）。
// 两个 Tab 体是原 ChainsView/AutomationsView 原地演化（内部组件名不动=改名分层纪律）。
import { useEffect, useState } from 'react';
import { Segmented } from 'antd';
import { ApartmentOutlined, ClockCircleOutlined } from '@ant-design/icons';
import { ChainsView } from '../chains/ChainsView';
import { AutomationsView } from '../automation/AutomationsView';

export type WorkflowTab = 'flows' | 'schedules';

function readTab(): WorkflowTab {
  try {
    const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
    if (m && m[1] === 'schedules') return 'schedules';
  } catch {
    /* hash 不可读落缺省 */
  }
  return 'flows';
}

// 写 tab 进地址（同值不动防 hashchange 抖动）；hashchange 由本组件监听回读，
// 前进/后退/命令面板深链同一事实源。
export function switchWorkflowTab(tab: WorkflowTab): void {
  const target = tab === 'schedules' ? '#/workflows?tab=schedules' : '#/workflows';
  if (window.location.hash !== target) window.location.hash = target;
}

export function WorkflowsView() {
  const [tab, setTab] = useState<WorkflowTab>(readTab);

  useEffect(() => {
    const onHash = () => setTab(readTab());
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      <div style={{ padding: '10px 16px 0' }}>
        <Segmented
          value={tab}
          onChange={(v) => switchWorkflowTab(v as WorkflowTab)}
          options={[
            { label: '工作流', value: 'flows', icon: <ApartmentOutlined /> },
            { label: '定时任务', value: 'schedules', icon: <ClockCircleOutlined /> },
          ]}
        />
      </div>
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
        {tab === 'flows' ? <ChainsView /> : <AutomationsView />}
      </div>
    </div>
  );
}
