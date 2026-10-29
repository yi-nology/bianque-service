// 浮动能力栏（批次四百六十，spec docs/CONSOLE_WORKBENCH_DESIGN.md §12）。
//
// ⭐ **它是什么**：对话区右缘的一列图标，每个能力**一步直达**——点「终端」直接
// 打开停靠面板并落到终端 tab，不必「先开面板 → 再找 tab」两步。
//
// 对标：octop 的 `chatFloatBtn` 列（`pages/Chat/index.tsx`）——同样的四个图标：
// 工作区 / 已修改文件 / 终端 / 运行轨迹（外加浏览器）。
//
// ⭐ **入口位置纪律**：这四个能力全是**当前会话的上下文**（终端连的是这个会话
// 正在诊断的主机、轨迹是这个会话的执行流水、改动是这个会话造成的）⇒ 入口跟着
// 会话走，放在对话右缘，不做全局入口、不收进设置页。
//
// ⭐ **会话头仍留一个「工作台」总开关**（WorkbenchButton）：它管的是「面板整体
// 开/关 + 位置切换」，与本栏的「逐能力直达」是两件事——两处入口分工明确，
// 不重复同一动作（octop 的头栏与浮动栏能力重复，本仓不跟）。
import { useMemo } from 'react';
import type { ReactNode } from 'react';
import { Tooltip } from 'antd';
import {
  CodeOutlined,
  DiffOutlined,
  FolderOpenOutlined,
  LineChartOutlined,
} from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import { useWorkbenchStore } from '../../store/workbenchStore';
import { isWorkspaceMutatingCall } from './workspace/workspaceEvents';
import type { WorkbenchTabKind } from './types';

interface RailButtonDef {
  key: string;
  label: string;
  icon: ReactNode;
  /** 打开停靠面板并落到该 tab。 */
  tab?: WorkbenchTabKind;
}

const BUTTONS: RailButtonDef[] = [
  { key: 'terminal', label: '终端', icon: <CodeOutlined />, tab: 'terminal' },
  { key: 'workspace', label: '工作区', icon: <FolderOpenOutlined />, tab: 'workspace' },
  { key: 'changes', label: '改动', icon: <DiffOutlined />, tab: 'changes' },
  // 轨迹走独立宽抽屉（不进停靠面板——见 TrajectoryDrawer 的理由）。
  { key: 'trajectory', label: '运行轨迹', icon: <LineChartOutlined /> },
];

export function WorkbenchRail({ sessionId }: { sessionId: string }) {
  const openTab = useWorkbenchStore((s) => s.openTab);
  const toggleTrajectory = useWorkbenchStore((s) => s.toggleTrajectory);
  const dockOpen = useWorkbenchStore((s) => s.open);
  const activeTab = useWorkbenchStore((s) => s.activeTab);
  const trajectoryOpen = useWorkbenchStore((s) => s.trajectoryOpen);
  const events = useSessionStore((s) => s.events);

  // ⭐ 改动角标：**与轨迹同源**（sessionStore.events），不额外发 HTTP。
  // 口径 = 会改写目标机文件系统的工具调用次数（判定面收在
  // `workspaceEvents.ts` 的单一集合里，与工作区失效信号同一个判据）。
  // 报「次数」而不是「文件数」——事件面只有调用，没有文件维度，
  // 报一个推算出来的文件数会是**编的**。
  const changeCount = useMemo(
    () => events.filter(isWorkspaceMutatingCall).length,
    [events],
  );

  return (
    <div className="workbench-rail" role="toolbar" aria-label="会话能力">
      {BUTTONS.map((b) => {
        const isTrajectory = b.key === 'trajectory';
        const active = isTrajectory
          ? trajectoryOpen
          : dockOpen && activeTab === b.tab;
        const disabled = isTrajectory && !sessionId;
        const hint = isTrajectory
          ? disabled
            ? '运行轨迹（需先选择一个会话）'
            : '运行轨迹（独立宽抽屉）'
          : b.label;
        return (
          <Tooltip key={b.key} title={hint} placement="left" mouseEnterDelay={0.3}>
            <button
              type="button"
              className={`workbench-rail-btn${active ? ' is-active' : ''}`}
              disabled={disabled}
              aria-label={b.label}
              aria-pressed={active}
              onClick={() => {
                if (isTrajectory) toggleTrajectory();
                else if (b.tab) openTab(b.tab);
              }}
            >
              {b.icon}
              {!isTrajectory && changeCount > 0 && b.key === 'changes' && (
                <span className="workbench-rail-badge">
                  {changeCount > 99 ? '99+' : changeCount}
                </span>
              )}
            </button>
          </Tooltip>
        );
      })}
    </div>
  );
}
