// 工作台停靠面板宿主（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §4）。
//
// 形态对标 octop 的 ChatDockPanels：**同一面板体系的不同 tab**，而不是四个页面。
// 关键纪律（octop 实弹教训）：
//   · 关闭面板**不卸载**（display:none）——切 tab / 关面板不 remount 子面板；
//   · 拖拽期只改 DOM，pointerup 才进 state（避免整棵会话树重渲染）；
//   · 移动端强制 bottom。
import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import {
  CloseOutlined,
  CodeOutlined,
  DeploymentUnitOutlined,
  DiffOutlined,
  ProfileOutlined,
} from '@ant-design/icons';
import { Tooltip } from 'antd';
import { useDockResize } from './useDockResize';
import { MOBILE_BREAKPOINT, useWorkbenchStore } from '../../store/workbenchStore';
import type { WorkbenchTabKind } from './types';
import { TrajectoryTab } from './tabs/TrajectoryTab';
import { TerminalTab } from './tabs/TerminalTab';
import { WorkspaceTab } from './tabs/WorkspaceTab';
import { ChangesTab } from './tabs/ChangesTab';

/** 视口宽度判定（移动端强制 bottom）。 */
function useIsMobileViewport(): boolean {
  const [mobile, setMobile] = useState(
    () => typeof window !== 'undefined' && window.innerWidth <= MOBILE_BREAKPOINT,
  );
  useEffect(() => {
    const onResize = () => setMobile(window.innerWidth <= MOBILE_BREAKPOINT);
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);
  return mobile;
}

const TAB_META: Record<WorkbenchTabKind, { label: string; icon: ReactNode }> = {
  trajectory: { label: '轨迹', icon: <ProfileOutlined /> },
  terminal: { label: '终端', icon: <CodeOutlined /> },
  workspace: { label: '工作区', icon: <DeploymentUnitOutlined /> },
  changes: { label: '改动', icon: <DiffOutlined /> },
};

export interface WorkbenchDockProps {
  /** 主内容（会话页主体）。 */
  children: ReactNode;
  /** 当前会话 id——各 tab 按会话取自己的数据（空=无会话，tab 内容降级）。 */
  sessionId: string;
}

export function WorkbenchDock({ children, sessionId }: WorkbenchDockProps) {
  const mobile = useIsMobileViewport();
  const dock = useWorkbenchStore();
  const { onPointerDown, isResizing } = useDockResize(dock.mode, dock.commitSize);

  // 移动端强制 bottom：模式切换是**布局事实**不是用户偏好 ⇒ 不写持久化
  //（回桌面端仍按用户上次选的 right 走）。
  useEffect(() => {
    if (mobile) dock.forceMode('bottom');
  }, [mobile, dock]);

  if (!dock.open) {
    // 关闭态：只渲染主内容，**不挂载面板**（省掉 xterm/Monaco 实例）。
    // 与「打开但隐藏」的区别在这里——关闭是真的不占资源。
    return <>{children}</>;
  }

  const mode = dock.mode;
  const sizeStyle = mode === 'right' ? { width: dock.size } : { height: dock.size };

  return (
    <div className={`workbench-row${isResizing ? ' workbench-resizing' : ''}`}>
      <div className="workbench-main">{children}</div>
      {/* ⭐ DOM 约定：把手是面板的**前一个兄弟节点**（useDockResize 依赖 nextElementSibling）。 */}
      <div
        className={`workbench-handle workbench-handle-${mode}`}
        onPointerDown={onPointerDown}
        role="separator"
        aria-orientation={mode === 'right' ? 'vertical' : 'horizontal'}
        aria-label={mode === 'right' ? '调整面板宽度' : '调整面板高度'}
      />
      <div
        className={`workbench-panel workbench-panel-${mode}`}
        data-dock-panel=""
        style={sizeStyle}
      >
        <div className="workbench-tabbar" role="tablist">
          {dock.openedTabs.map((kind) => (
            <button
              key={kind}
              type="button"
              role="tab"
              aria-selected={dock.activeTab === kind}
              className={`workbench-tab${dock.activeTab === kind ? ' is-active' : ''}`}
              onClick={() => dock.setActiveTab(kind)}
            >
              {TAB_META[kind].icon}
              <span>{TAB_META[kind].label}</span>
              {dock.openedTabs.length > 1 && (
                <span
                  className="workbench-tab-close"
                  role="button"
                  aria-label={`关闭${TAB_META[kind].label}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    dock.closeTab(kind);
                  }}
                >
                  <CloseOutlined />
                </span>
              )}
            </button>
          ))}
          <span className="workbench-tabbar-spacer" />
          <Tooltip title={mode === 'right' ? '切到底部' : '切到右侧'}>
            <button
              type="button"
              className="workbench-icon-btn"
              onClick={() => dock.setMode(mode === 'right' ? 'bottom' : 'right')}
              aria-label="切换面板位置"
            >
              {mode === 'right' ? '⇲' : '⇱'}
            </button>
          </Tooltip>
          <Tooltip title="关闭工作台">
            <button
              type="button"
              className="workbench-icon-btn"
              onClick={() => dock.setOpen(false)}
              aria-label="关闭工作台"
            >
              <CloseOutlined />
            </button>
          </Tooltip>
        </div>
        <div className="workbench-body">
          {/* ⭐ 所有 tab 同时挂载、靠 hidden 切换 ⇒ 切 tab 不 remount。 */}
          <div className="workbench-tabpane" hidden={dock.activeTab !== 'trajectory'}>
            <TrajectoryTab sessionId={sessionId} />
          </div>
          <div className="workbench-tabpane" hidden={dock.activeTab !== 'terminal'}>
            <TerminalTab sessionId={sessionId} />
          </div>
          <div className="workbench-tabpane" hidden={dock.activeTab !== 'workspace'}>
            <WorkspaceTab sessionId={sessionId} />
          </div>
          <div className="workbench-tabpane" hidden={dock.activeTab !== 'changes'}>
            <ChangesTab sessionId={sessionId} />
          </div>
        </div>
      </div>
    </div>
  );
}
