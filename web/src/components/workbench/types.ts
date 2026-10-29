// 工作台自有类型（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §3.1）。
//
// ⚠️ 不放 web/src/types/api/：那个目录是 IDL 生成件（make ts-gen 产出，禁手编）。
// 工作台的 UI 形态类型（面板/tab/位置）**不是 wire 契约**，不入 IDL。

/**
 * 停靠面板的子面板种类。顺序即 tab 栏展示顺序。
 *
 * ⚠️ **运行轨迹不在此列**（批次四百六十）：轨迹已移出侧栏、改走独立宽抽屉
 * （`TrajectoryDrawer`）。理由：轨迹内部是「泳道时间轴 + 账本 + 检视」三栏，
 * 最小可用宽约 900px，塞进 280–640px 的侧栏必然被横向压扁
 * （`.traj-split` 的检视面按 38% 分栏 ⇒ 280px 侧栏里只剩约 106px）。
 * 对标：octop 同样把 trajectory 撤出了 dock（`ensureNoTrajectoryTab`）。
 */
export type WorkbenchTabKind = 'terminal' | 'workspace' | 'changes';

/**
 * 停靠位置：右侧竖栏 / 底部横栏 / **浮窗**（可拖动的浮动卡片）。
 *
 * 移动端强制 bottom（浮窗在窄屏没有意义）。
 * 浮窗态对标 octop 的 `ChatDockPanelShell` popup 模式（fixed 卡片 + 遮罩 + 角把手）。
 */
export type WorkbenchDockMode = 'right' | 'bottom' | 'popup';

export interface WorkbenchTabDef {
  kind: WorkbenchTabKind;
  /** 中文短标签（tab 栏文字）。 */
  label: string;
  /** 未实现时的占位说明——阶段一每个 tab 都是壳，标注清楚避免「点开是白的」。 */
  placeholder: string;
}
