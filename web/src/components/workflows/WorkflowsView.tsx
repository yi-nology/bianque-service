// 工作流统一页（批次一百七十二，对标 ZCode 工作流/自动化 IA）：诊断链（编排定义）与
// 定时任务（调度触发）收敛为一个侧栏面。Tab 事实源 = hash ?tab=（flows 缺省 | schedules
// | runs），深链可定位（#/chains、#/automation 旧键经 assetNavStore LEGACY_VIEW_HASH
// 翻译进来）。两个 Tab 体是原 ChainsView/AutomationsView 原地演化（内部组件名不动=
// 改名分层纪律）；运行 Tab=批次一百七十四挂账清偿的跨工作流统一运行视图。
import { Segmented } from 'antd';
import { ApartmentOutlined, ClockCircleOutlined, HistoryOutlined } from '@ant-design/icons';
import { ChainsView } from '../chains/ChainsView';
import { AutomationsView } from '../automation/AutomationsView';
import { WorkflowRunsTab } from './WorkflowRunsTab';
import { useWorkflowTab, switchWorkflowTab } from './workflowTab';
import type { WorkflowTab } from './workflowTab';

export { switchWorkflowTab };
export type { WorkflowTab };

export function WorkflowsView() {
  const [tab] = useWorkflowTab();

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      <div style={{ padding: '10px 16px 0' }}>
        <Segmented
          value={tab}
          onChange={(v) => switchWorkflowTab(v as WorkflowTab)}
          options={[
            { label: '工作流', value: 'flows', icon: <ApartmentOutlined /> },
            { label: '定时任务', value: 'schedules', icon: <ClockCircleOutlined /> },
            { label: '运行', value: 'runs', icon: <HistoryOutlined /> },
          ]}
        />
      </div>
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
        {tab === 'flows' ? <ChainsView /> : tab === 'schedules' ? <AutomationsView /> : <WorkflowRunsTab />}
      </div>
    </div>
  );
}
