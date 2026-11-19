// 工作流统一页（批次一百七十二建，批616 改形）：诊断链（编排定义）与定时任务（调度触发）
// 与统一运行视图收敛为一个侧栏面。Tab 事实源 = hash ?tab=（flows 缺省 | schedules | runs），
// 深链可定位。批616 两改：① Tab 标签「工作流/运行」→「编排链/运行记录」——此前第一个 Tab
// 也叫「工作流」，与页名、entry 选项三处同名不同义；② Tab 切换脏守卫——定时任务编辑中
// （含建议卡草稿预填）切 Tab 会直接卸载编辑树 ⇒ 静默丢修改，经 automationEditDirtyStore
// 弹「放弃未保存的修改？」确认（dirty 走 ref 镜像：Segmented 发布进页头槽后闭包固化）。
import { App as AntApp, Segmented } from 'antd';
import { useEffect, useRef } from 'react';
import { ApartmentOutlined, ClockCircleOutlined, HistoryOutlined } from '@ant-design/icons';
import { ChainsView } from '../chains/ChainsView';
import { AutomationsView } from '../automation/AutomationsView';
import { WorkflowRunsTab } from './WorkflowRunsTab';
import { useWorkflowTab, switchWorkflowTab } from './workflowTab';
import type { WorkflowTab } from './workflowTab';
import { usePageHeaderStore } from '../../store/pageHeaderStore';
import { useAutomationEditDirty } from '../../store/automationEditDirtyStore';

export { switchWorkflowTab };
export type { WorkflowTab };

// 标题行槽的 owner 令牌（本视图独占；换视图时旧 owner 的清理不碰新 owner 的内容）。
const HEADER_OWNER = 'workflows';

export function WorkflowsView() {
  const [tab] = useWorkflowTab();
  const publish = usePageHeaderStore((s) => s.publish);
  const clear = usePageHeaderStore((s) => s.clear);
  const dirty = useAutomationEditDirty((s) => s.dirty);
  const { modal } = AntApp.useApp();

  // dirty 走 ref：Segmented 发布进页头槽后闭包固化，ref 保变更可见（否则守卫永远读旧值）。
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;

  const changeTab = (v: WorkflowTab) => {
    if (!dirtyRef.current) {
      switchWorkflowTab(v);
      return;
    }
    modal.confirm({
      title: '放弃未保存的修改？',
      content: '你对定时任务的修改尚未保存，离开后修改将丢失。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: () => switchWorkflowTab(v),
    });
  };

  // Tab 切换器发布到**页面标题行右侧**（octop PageShell 的 pathTabs 槽：桌面端页头右侧）。
  useEffect(() => {
    publish(
      HEADER_OWNER,
      <Segmented
        size="small"
        value={tab}
        onChange={(v) => changeTab(v as WorkflowTab)}
        options={[
          { label: '编排链', value: 'flows', icon: <ApartmentOutlined /> },
          { label: '定时任务', value: 'schedules', icon: <ClockCircleOutlined /> },
          { label: '运行记录', value: 'runs', icon: <HistoryOutlined /> },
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
