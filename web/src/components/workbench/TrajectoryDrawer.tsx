// 运行轨迹抽屉（批次四百六十，spec docs/CONSOLE_WORKBENCH_DESIGN.md §12）。
//
// ⭐ **为什么轨迹不进停靠面板**：轨迹正文是「泳道时间轴 + 账本 | 检视」三栏，
// 最小可用宽约 900px；停靠面板右侧栏缺省 280px、上限 70% 视口 ⇒ 三栏塞进去
// 必然被横向压扁（检视面按 38% 分栏 ⇒ 280px 里只剩约 106px）。
// ⇒ 轨迹改走**独立宽抽屉**：抽屉是叠加层，停靠面板保持挂载、终端会话不中断。
//
// 对标：octop 同样把 trajectory 从 dock 撤出（`useChatDockPanel.ts:44` 的
// `ensureNoTrajectoryTab` 显式丢弃旧 tab，注释写明「pre-drawer trajectory」），
// 改走 `TrajectoryDrawer`（antd Drawer，width 80vw）。本仓取 72vw——
// octop 的 80vw 在 1440px 屏上是 1152px，右侧几乎不留对话；
// 72vw 仍足够放下三栏，且左侧始终能看到对话在跑。
//
// ⭐ **不重建数据源**：正文（TrajectoryPanel）消费 sessionStore.events，
// 与左侧对话流**同源同游标**（spec §5.1 纪律）。
import { Drawer } from 'antd';
import { useWorkbenchStore } from '../../store/workbenchStore';
import { TrajectoryPanel } from './trajectory/TrajectoryPanel';
import { useIsMobileViewport } from './useIsMobileViewport';

/** 桌面端抽屉宽度（视口宽占比）。窄屏走全屏。 */
const TRAJECTORY_DRAWER_WIDTH = '72vw';

export function TrajectoryDrawer({ sessionId }: { sessionId: string }) {
  const open = useWorkbenchStore((s) => s.trajectoryOpen);
  const setOpen = useWorkbenchStore((s) => s.setTrajectoryOpen);
  const mobile = useIsMobileViewport();

  return (
    <Drawer
      title="运行轨迹"
      open={open}
      onClose={() => setOpen(false)}
      width={mobile ? '100%' : TRAJECTORY_DRAWER_WIDTH}
      // 关闭即释放：轨迹正文订阅事件流，长驻不关会持续重算行与指标。
      destroyOnHidden
      styles={{
        body: {
          padding: 0,
          display: 'flex',
          flexDirection: 'column',
          overflow: 'hidden',
        },
      }}
    >
      <TrajectoryPanel sessionId={sessionId} />
    </Drawer>
  );
}
