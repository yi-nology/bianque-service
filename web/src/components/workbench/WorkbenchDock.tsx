// 工作台停靠面板宿主（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §4；
// 批次四百六十增补：keep-alive 修复 + 浮动能力栏 + 轨迹抽屉）。
//
// 形态对标 octop 的 ChatDockPanels：**同一面板体系的不同 tab**，而不是四个页面。
// 关键纪律（octop 实弹教训）：
//   · 关闭面板**不卸载**（display:none）——切 tab / 关面板不 remount 子面板；
//   · 拖拽期只改 DOM，pointerup 才进 state（避免整棵会话树重渲染）；
//   · 移动端强制 bottom。
//
// ⭐ **keep-alive 是硬约束，不是优化**（批次四百六十实弹）：关闭面板会 unmount
// 终端组件 ⇒ WebSocket 断开 ⇒ 服务端 `defer m.Close(sessionID)` ⇒ **杀 PTY 进程**
// ⇒ 正在跑的命令被打断、scrollback 丢失、再开是全新 shell。
// octop 正是用「关闭只 display:none」避开这一条（ChatDockPanels 的 keepAlive）。
//
// ⭐ 但**「从未打开过」不挂载**：否则首屏就要背 xterm 实例的开销。
// 两者不冲突——everOpened 闸住「首屏别挂」，display:none 闸住「打开过就别卸」。
import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import {
  BorderBottomOutlined,
  BorderRightOutlined,
  CloseOutlined,
  CodeOutlined,
  DeploymentUnitOutlined,
  DiffOutlined,
  LayoutOutlined,
  PictureOutlined,
} from '@ant-design/icons';
import { Dropdown, Tooltip } from 'antd';
import { useDockResize } from './useDockResize';
import { useWorkbenchStore } from '../../store/workbenchStore';
import type { WorkbenchDockMode, WorkbenchTabKind } from './types';
import { TerminalTab } from './tabs/TerminalTab';
import { WorkspaceTab } from './tabs/WorkspaceTab';
import { ChangesTab } from './tabs/ChangesTab';
import { WorkbenchRail } from './WorkbenchRail';
import { TrajectoryDrawer } from './TrajectoryDrawer';
import { useIsMobileViewport } from './useIsMobileViewport';
import { useFitsInlineDock } from './useFitsInlineDock';
import { usePopupGeometry } from './usePopupGeometry';

const TAB_META: Record<WorkbenchTabKind, { label: string; icon: ReactNode }> = {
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
  // ⚠️ 逐字段订阅（不用 `useWorkbenchStore()` 全量订阅）：抽屉开关也在这个 store
  // 里，全量订阅会让「开关抽屉」把整棵会话树重渲染一遍（会话树里有 markdown
  // 预览 / iframe / 图表，代价是数量级的）。
  const open = useWorkbenchStore((s) => s.open);
  const mode = useWorkbenchStore((s) => s.mode);
  const size = useWorkbenchStore((s) => s.size);
  const activeTab = useWorkbenchStore((s) => s.activeTab);
  const openedTabs = useWorkbenchStore((s) => s.openedTabs);
  const setActiveTab = useWorkbenchStore((s) => s.setActiveTab);
  const closeTab = useWorkbenchStore((s) => s.closeTab);
  const setMode = useWorkbenchStore((s) => s.setMode);
  const setOpen = useWorkbenchStore((s) => s.setOpen);
  const commitSize = useWorkbenchStore((s) => s.commitSize);
  const forceMode = useWorkbenchStore((s) => s.forceMode);

  const { onPointerDown, isResizing } = useDockResize(mode, commitSize);
  // 浮窗几何（位置/尺寸/拖动/缩放）。停靠态不用它，但 hook 必须无条件调用。
  const popup = usePopupGeometry();

  // 移动端强制 bottom：模式切换是**布局事实**不是用户偏好 ⇒ 不写持久化
  //（回桌面端仍按用户上次选的 right 走）。
  useEffect(() => {
    if (mobile) forceMode('bottom');
  }, [mobile, forceMode]);

  // 窄视口降级为浮窗态（批次四百七十）：内嵌面板经 `display: contents` 参与父级
  // flex，面板 300px 会把主区压到 468px ⇒ 会话内容轨只剩 332px（报告卡内表格
  // 被迫横滚）。⇒ 视口放不下「侧栏 + 主区保底 + 面板最小宽」时改走浮窗态
  //（覆盖在上层，不挤占主区）。
  // ⚠️ 同样**不写持久化**（布局事实 ≠ 用户偏好）：回宽视口仍按用户上次选的形态。
  const fitsInline = useFitsInlineDock(activeTab);
  const effectiveMode: WorkbenchDockMode = fitsInline ? mode : 'popup';

  // ⭐ 「曾经打开过」闸：首屏不挂载面板（省 xterm/Monaco），打开过之后就一直挂着。
  const [everOpened, setEverOpened] = useState(open);
  useEffect(() => {
    if (open) setEverOpened(true);
  }, [open]);

  const sizeStyle = mode === 'right' ? { width: size } : { height: size };

  // ── 面板内容（停靠态与浮窗态共用同一棵子树 ⇒ 切模式不 remount 子面板）──
  const tabBar = (
    <div className="workbench-tabbar" role="tablist">
      {openedTabs.map((kind) => (
        <button
          key={kind}
          type="button"
          role="tab"
          aria-selected={activeTab === kind}
          className={`workbench-tab${activeTab === kind ? ' is-active' : ''}`}
          onClick={() => setActiveTab(kind)}
        >
          {TAB_META[kind].icon}
          <span>{TAB_META[kind].label}</span>
          {openedTabs.length > 1 && (
            <span
              className="workbench-tab-close"
              role="button"
              aria-label={`关闭${TAB_META[kind].label}`}
              onClick={(e) => {
                e.stopPropagation();
                closeTab(kind);
              }}
            >
              <CloseOutlined />
            </span>
          )}
        </button>
      ))}
      <span className="workbench-tabbar-spacer" />
      <Dropdown
        menu={{
          items: [
            { key: 'right', label: '右侧竖栏', icon: <BorderRightOutlined /> },
            { key: 'bottom', label: '底部横栏', icon: <BorderBottomOutlined /> },
            { key: 'popup', label: '浮窗（可拖动）', icon: <PictureOutlined /> },
          ],
          onClick: ({ key }) => setMode(key as WorkbenchDockMode),
        }}
        trigger={['click']}
        placement="bottomRight"
      >
        <Tooltip title="面板位置">
          <button type="button" className="workbench-icon-btn" aria-label="面板位置">
            <LayoutOutlined />
          </button>
        </Tooltip>
      </Dropdown>
      <Tooltip title="关闭工作台">
        <button
          type="button"
          className="workbench-icon-btn"
          onClick={() => setOpen(false)}
          aria-label="关闭工作台"
        >
          <CloseOutlined />
        </button>
      </Tooltip>
    </div>
  );

  const panelContent = (
    <div className="workbench-body">
      {/* ⭐ 所有 tab 同时挂载、靠 hidden 切换 ⇒ 切 tab 不 remount。 */}
      <div className="workbench-tabpane" hidden={activeTab !== 'terminal'}>
        <TerminalTab sessionId={sessionId} />
      </div>
      <div className="workbench-tabpane" hidden={activeTab !== 'workspace'}>
        <WorkspaceTab sessionId={sessionId} />
      </div>
      <div className="workbench-tabpane" hidden={activeTab !== 'changes'}>
        <ChangesTab sessionId={sessionId} />
      </div>
    </div>
  );

  return (
    <>
      <div className={`workbench-row${isResizing ? ' workbench-resizing' : ''}`}>
        <div className="workbench-main">{children}</div>
        {/* 浮动能力栏：逐能力直达（终端 / 工作区 / 改动 / 运行轨迹）。 */}
        <WorkbenchRail sessionId={sessionId} />
        {everOpened && (
          // ⭐ DOM 约定：``contents`` 让面板与把手保持与主内容同一层的 flex 布局；
          // ``none`` 隐藏但**不卸载** ⇒ 终端 WS 不断、PTY 进程不死。
          // 把手是面板的**前一个兄弟节点**（useDockResize 依赖 nextElementSibling）。
          <div
            className="workbench-dock-slot"
            style={{ display: open ? 'contents' : 'none' }}
            aria-hidden={!open}
          >
            {effectiveMode === 'popup' ? (
              // ── 浮窗态：fixed 卡片，可拖动 + 右下角缩放（octop ChatDockPanelShell 同款）──
              // ⭐ **不加遮罩**：浮窗的用途是「临时看一眼终端」，遮罩会把对话也挡掉
              // ⇒ 对话保持可交互，浮窗随时拖开。
              <div
                ref={popup.panelRef}
                className="workbench-popup"
                data-dock-panel=""
                style={{
                  left: popup.geom.x,
                  top: popup.geom.y,
                  width: popup.geom.w,
                  height: popup.geom.h,
                }}
              >
                <div
                  className="workbench-popup-head"
                  onPointerDown={popup.onDragStart}
                  role="presentation"
                >
                  {tabBar}
                </div>
                {panelContent}
                <div
                  className="workbench-popup-resize"
                  onPointerDown={popup.onResizeStart}
                  role="separator"
                  aria-label="调整浮窗大小"
                />
              </div>
            ) : (
              <>
                <div
                  className={`workbench-handle workbench-handle-${effectiveMode}`}
                  onPointerDown={onPointerDown}
                  role="separator"
                  aria-orientation={effectiveMode === 'right' ? 'vertical' : 'horizontal'}
                  aria-label={effectiveMode === 'right' ? '调整面板宽度' : '调整面板高度'}
                />
                <div
                  className={`workbench-panel workbench-panel-${effectiveMode}`}
                  data-dock-panel=""
                  style={sizeStyle}
                >
                  {tabBar}
                  {panelContent}
                </div>
              </>
            )}
          </div>
        )}
      </div>
      {/* 运行轨迹：独立宽抽屉（叠加层）——不在停靠面板里，见 TrajectoryDrawer。 */}
      <TrajectoryDrawer sessionId={sessionId} />
    </>
  );
}
