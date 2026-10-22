// 工作流统一页（批次一百七十二，对标 ZCode 工作流/自动化 IA）：诊断链（编排定义）与
// 定时任务（调度触发）收敛为一个侧栏面。Tab 事实源 = hash ?tab=（flows 缺省 | schedules
// | runs），深链可定位。两个 Tab 体是原 ChainsView/AutomationsView 原地演化（内部组件名
// 不动=改名分层纪律）；运行 Tab=批次一百七十四挂账清偿的跨工作流统一运行视图。
import { Segmented } from 'antd';
import { useEffect } from 'react';
import { ApartmentOutlined, ClockCircleOutlined, HistoryOutlined } from '@ant-design/icons';
import { ChainsView } from '../chains/ChainsView';
import { AutomationsView } from '../automation/AutomationsView';
import { WorkflowRunsTab } from './WorkflowRunsTab';
import { useWorkflowTab, switchWorkflowTab } from './workflowTab';
import type { WorkflowTab } from './workflowTab';
import { usePageHeaderStore } from '../../store/pageHeaderStore';

export { switchWorkflowTab };
export type { WorkflowTab };

// 标题行槽的 owner 令牌（本视图独占；换视图时旧 owner 的清理不碰新 owner 的内容）。
const HEADER_OWNER = 'workflows';

export function WorkflowsView() {
  const [tab] = useWorkflowTab();
  const publish = usePageHeaderStore((s) => s.publish);
  const clear = usePageHeaderStore((s) => s.clear);

  // Tab 切换器发布到**页面标题行右侧**（octop PageShell 的 pathTabs 槽：桌面端页头
  // 就是「标题 + 右侧 Tab/动作」一行）——此前它长在内容区顶上，多占一行且层级不对。
  useEffect(() => {
    publish(
      HEADER_OWNER,
      <Segmented
        size="small"
        value={tab}
        onChange={(v) => switchWorkflowTab(v as WorkflowTab)}
        options={[
          { label: '工作流', value: 'flows', icon: <ApartmentOutlined /> },
          { label: '定时任务', value: 'schedules', icon: <ClockCircleOutlined /> },
          { label: '运行', value: 'runs', icon: <HistoryOutlined /> },
        ]}
      />,
    );
    return () => clear(HEADER_OWNER);
  }, [tab, publish, clear]);

  return (
    <div className="page page--column">
      <div className="page--column-body">
        {tab === 'flows' ? <ChainsView /> : tab === 'schedules' ? <AutomationsView /> : <WorkflowRunsTab />}
      </div>
    </div>
  );
}
