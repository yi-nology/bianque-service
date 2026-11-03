// 工作台停靠面板状态（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §4）。
//
// 为什么是 store 而不是组件内 state：**会话头的「工作台」入口按钮**与**面板本体**
// 是两处不相邻的组件，必须共享同一份开关状态（house style：zustand，同
// sessionStore / assetNavStore / pageHeaderStore）。
//
// ⭐ keepAlive 纪律：关闭面板**不卸载**子面板（切 tab / 关面板不 remount）——
// 终端会话、编辑器状态因此跨开关存活。
import { create } from 'zustand';
import { lsGetString, lsSetString } from '../utils/localStorage';
import type { WorkbenchDockMode, WorkbenchTabKind } from '../components/workbench/types';

const KEY_OPEN = 'bianque:workbench:open';
const KEY_MODE = 'bianque:workbench:mode';
const KEY_SIZE = 'bianque:workbench:size';
const KEY_TABS = 'bianque:workbench:tabs';
/** 各 tab 各自的右侧栏宽度（JSON）。批次四百六十一新增。 */
const KEY_TAB_WIDTHS = 'bianque:workbench:tab-widths';

/** 面板最小尺寸（px）。right 模式是宽、bottom 模式是高。 */
export const MIN_DOCK_SIZE = 280;
/** right 模式占视口宽上限比例。 */
export const MAX_DOCK_WIDTH_RATIO = 0.7;
/** bottom 模式占视口高上限比例。 */
export const MAX_DOCK_HEIGHT_RATIO = 0.75;
/** 移动端断点（与本仓 styles.css 的 @media (max-width: 767px) 同口径）。 */
export const MOBILE_BREAKPOINT = 767;

/**
 * ⭐ 主区保底宽（批次四百七十）：会话内容轨（报告卡/表格/代码块）低于此宽就不可读。
 *
 * 缺陷本体：内嵌态工作台面板通过 `display: contents` **参与父级 flex 布局**
 * （WorkbenchDock.tsx:176），面板 300px 会把主区从 804px 压到 468px
 * ⇒ 会话内容轨只剩 332px ⇒ 报告卡内的表格被迫横滚、行长过窄。
 * 而面板自身的宽度**完全合规**（workspace tab 的最小可用宽就是 300px）
 * ⇒ 「面板最小宽」与「主区保底宽」两个约束在窄视口下互相打架。
 *
 * ⇒ 裁决：**主区保底宽优先**——视口容不下「侧栏 + 主区保底 + 面板最小宽」时，
 *   内嵌面板降级为浮窗态（覆盖在上层，不挤占主区）。浮窗态是本仓已有的第三形态
 *   （用户可手动切），此处只做**窄视口自动降级**，不改用户的持久化偏好。
 */
export const MAIN_CONTENT_MIN_WIDTH = 560;

/**
 * 视口是否容得下「侧栏 + 主区保底 + 面板最小宽」。
 *
 * @param viewportWidth 视口宽（px）
 * @param siderWidth 左侧导航栏宽（折叠时取折叠宽）
 * @param panelMinWidth 当前 tab 的最小可用宽
 */
export function fitsInlineDock(
  viewportWidth: number,
  siderWidth: number,
  panelMinWidth: number,
): boolean {
  return viewportWidth - siderWidth - panelMinWidth >= MAIN_CONTENT_MIN_WIDTH;
}

/**
 * ⭐ 各 tab 的**最小可用宽**（批次四百六十一）。
 *
 * 理由：三个面板的需求宽度差一个量级——工作区目录树 300px 就够，终端要放下 80 列
 * 字符、产物 diff 要放下两侧对照 ⇒ 共用一个宽度就是「两者互相将就」。
 * ⇒ 切 tab 时若当前宽度低于该 tab 的最小宽，自动放大到最小宽；
 * **用户手动拖过的宽度按 tab 记**（切回来时还原），不是全局一个值。
 */
export const TAB_MIN_WIDTH: Record<WorkbenchTabKind, number> = {
  // xterm 80 列 ≈ 8px/列 + 内边距 ⇒ 520px 起步；低于此终端会折行/错行。
  terminal: 520,
  // 远端文件树：目录名 + 大小/时间列 ⇒ 300px 够用，窄栏反而省横向滚动。
  workspace: 300,
  // 产物 diff 两侧对照 ⇒ 每侧至少一行完整内容 + 行号列。
  changes: 640,
};

export const WORKBENCH_TABS: readonly WorkbenchTabKind[] = [
  'terminal',
  'workspace',
  'changes',
];

/**
 * 缺省 tab（面板从「工作台」总开关打开时落哪个）。
 *
 * 选 `workspace` 而非 `terminal`：终端面是 admin 专属 + 缺省硬关
 * （`console.terminal.enabled` 缺省 false），多数人打开面板时它根本不可用。
 */
const DEFAULT_TAB: WorkbenchTabKind = 'workspace';

/** 该模式下尺寸的上限（视口相关，故为函数而非常量）。 */
export function resolveDockMaxSize(mode: WorkbenchDockMode): number {
  const w = typeof window === 'undefined' ? 1280 : window.innerWidth;
  const h = typeof window === 'undefined' ? 800 : window.innerHeight;
  const raw = mode === 'right' ? w * MAX_DOCK_WIDTH_RATIO : h * MAX_DOCK_HEIGHT_RATIO;
  return Math.max(MIN_DOCK_SIZE, Math.floor(raw));
}

/**
 * 尺寸夹取（读回持久化值时也要夹——旧值可能来自更大的视口）。
 *
 * @param min 下限（默认全局最小；每 tab 的最小可用宽由调用方传入）。
 */
export function clampDockSize(
  size: number,
  mode: WorkbenchDockMode,
  min: number = MIN_DOCK_SIZE,
): number {
  const floor = Math.max(MIN_DOCK_SIZE, min);
  if (!Number.isFinite(size) || size <= 0) return floor;
  return Math.min(Math.max(Math.round(size), floor), resolveDockMaxSize(mode));
}

function readOpen(): boolean {
  return lsGetString(KEY_OPEN) === '1';
}

function readMode(): WorkbenchDockMode {
  const raw = lsGetString(KEY_MODE);
  if (raw === 'bottom' || raw === 'popup') return raw;
  return 'right';
}

function readSize(mode: WorkbenchDockMode): number {
  const raw = lsGetString(KEY_SIZE);
  const n = raw ? Number(raw) : NaN;
  return clampDockSize(n, mode);
}

/**
 * 从持久化读出**各 tab 各自的右侧栏宽度**（批次四百六十一）。
 *
 * 迁移：老版本只有一个全局宽度（KEY_SIZE）⇒ 用它给每个 tab 播种，再各自夹到
 * 该 tab 的最小可用宽（`TAB_MIN_WIDTH`）。用户当年手动拉宽过的宽度因此不会丢。
 */
export function readTabWidths(): Record<WorkbenchTabKind, number> {
  const legacy = clampDockSize(readSize('right'), 'right');
  let parsed: Record<string, unknown> = {};
  try {
    const raw = lsGetString(KEY_TAB_WIDTHS);
    if (raw) parsed = JSON.parse(raw) as Record<string, unknown>;
  } catch {
    /* 坏 JSON ⇒ 当作没有，按 legacy 播种 */
  }
  const out = {} as Record<WorkbenchTabKind, number>;
  for (const k of WORKBENCH_TABS) {
    const v = Number(parsed[k]);
    out[k] = Number.isFinite(v) && v > 0
      ? clampDockSize(v, 'right', TAB_MIN_WIDTH[k])
      : clampDockSize(legacy, 'right', TAB_MIN_WIDTH[k]);
  }
  return out;
}

/**
 * 从持久化读出 tab 集合（**导出供判据直接打**——迁移行为必须能被单测看见，
 * 不能只靠「初始化时顺带发生」）。
 */
export function readPersistedTabs(): WorkbenchTabKind[] {
  const raw = lsGetString(KEY_TABS);
  if (!raw) return [DEFAULT_TAB];
  const parsed = raw
    .split(',')
    .map((s) => s.trim())
    .filter((s): s is WorkbenchTabKind => (WORKBENCH_TABS as readonly string[]).includes(s));
  // ⭐ 迁移（批次四百六十）：旧版本把「运行轨迹」持久化成停靠面板里的一个 tab。
  // 轨迹已移出侧栏（改走独立宽抽屉，见 TrajectoryDrawer）⇒ 上面的 includes
  // 过滤**天然**把遗留的 'trajectory' 剔掉 ⇒ 这里只剩「过滤后为空」的兜底。
  // （迁移不写回：下次 setActiveTab/openTab 会以新集合覆盖落盘。）
  return parsed.length > 0 ? parsed : [DEFAULT_TAB];
}

interface WorkbenchState {
  open: boolean;
  mode: WorkbenchDockMode;
  /** 当前尺寸（px；right=宽、bottom=高；popup 态由浮窗几何自管，此值不参与）。 */
  size: number;
  activeTab: WorkbenchTabKind;
  openedTabs: WorkbenchTabKind[];
  /**
   * 各 tab 各自的右侧栏宽度（px，批次四百六十一）。
   *
   * ⭐ **不共用一个宽度**：三个面板的需求宽度差一个量级（工作区 300 / 终端 520 /
   * 产物 diff 640）⇒ 共用即互相将就。切 tab 时用该 tab 记的宽度，
   * 低于其最小可用宽则自动放大。
   */
  tabWidths: Record<WorkbenchTabKind, number>;
  /**
   * 运行轨迹抽屉的开关（批次四百六十）。
   *
   * ⭐ **不持久化**：它是「临时审阅面」的开关，不是工作台的形态偏好
   * （形态偏好=位置/尺寸/开哪些 tab，那些才落盘）。
   */
  trajectoryOpen: boolean;
  setOpen: (v: boolean) => void;
  toggle: () => void;
  /** 用户显式切换位置：写持久化。 */
  setMode: (m: WorkbenchDockMode) => void;
  /** 移动端强制 bottom：**不写**持久化（回桌面端仍按用户上次选的走）。 */
  forceMode: (m: WorkbenchDockMode) => void;
  setActiveTab: (k: WorkbenchTabKind) => void;
  openTab: (k: WorkbenchTabKind) => void;
  closeTab: (k: WorkbenchTabKind) => void;
  /** 拖拽结束时提交最终尺寸（右侧栏按 tab 记，底部栏记共享高度）。 */
  commitSize: (n: number) => void;
  setTrajectoryOpen: (v: boolean) => void;
  toggleTrajectory: () => void;
}

export const useWorkbenchStore = create<WorkbenchState>((set, get) => {
  // 一次性读出，避免同一份持久化被读多次（读三次会让「读到一半被改」不可能，
  // 但也让初始化的三个字段来自同一次快照——判据更干净）。
  const initialTabs = readPersistedTabs();
  const initialMode = readMode();
  const initialTabWidths = readTabWidths();
  return {
    open: readOpen(),
    mode: initialMode,
    size:
      initialMode === 'right'
        ? initialTabWidths[initialTabs[0] ?? DEFAULT_TAB]
        : readSize('bottom'),
    activeTab: initialTabs[0] ?? DEFAULT_TAB,
    openedTabs: initialTabs,
    tabWidths: initialTabWidths,
    trajectoryOpen: false,

  setOpen: (v) => {
    lsSetString(KEY_OPEN, v ? '1' : '0');
    set({ open: v });
  },

  toggle: () => {
    const next = !get().open;
    lsSetString(KEY_OPEN, next ? '1' : '0');
    set({ open: next });
  },

  setMode: (m) => {
    lsSetString(KEY_MODE, m);
    const s = get();
    // 换模式 ⇒ 尺寸按**新模式**重新解释：右侧栏取当前 tab 记的宽度（并夹到该
    // tab 的最小可用宽），底部栏取共享高度；popup 态的浮窗几何另有其主。
    const size =
      m === 'right'
        ? clampDockSize(s.tabWidths[s.activeTab], 'right', TAB_MIN_WIDTH[s.activeTab])
        : m === 'bottom'
          ? clampDockSize(s.size, 'bottom')
          : s.size;
    if (m === 'right') lsSetString(KEY_SIZE, String(size));
    set({ mode: m, size });
  },

  forceMode: (m) => {
    if (get().mode === m) return;
    const s = get();
    const size =
      m === 'right'
        ? clampDockSize(s.tabWidths[s.activeTab], 'right', TAB_MIN_WIDTH[s.activeTab])
        : clampDockSize(s.size, m);
    set({ mode: m, size });
  },

  setActiveTab: (k) => {
    set((s) => {
      const openedTabs = s.openedTabs.includes(k) ? s.openedTabs : [...s.openedTabs, k];
      // ⭐ 切 tab ⇒ 右侧栏宽度切到**该 tab 记的宽度**（低于其最小可用宽则放大）。
      const tabWidths = {
        ...s.tabWidths,
        [k]: clampDockSize(s.tabWidths[k], 'right', TAB_MIN_WIDTH[k]),
      };
      lsSetString(KEY_TAB_WIDTHS, JSON.stringify(tabWidths));
      return {
        openedTabs,
        activeTab: k,
        tabWidths,
        size: s.mode === 'right' ? tabWidths[k] : s.size,
      };
    });
  },

  openTab: (k) => {
    set((s) => {
      const openedTabs = s.openedTabs.includes(k) ? s.openedTabs : [...s.openedTabs, k];
      const tabWidths = {
        ...s.tabWidths,
        [k]: clampDockSize(s.tabWidths[k], 'right', TAB_MIN_WIDTH[k]),
      };
      lsSetString(KEY_TABS, openedTabs.join(','));
      lsSetString(KEY_TAB_WIDTHS, JSON.stringify(tabWidths));
      lsSetString(KEY_OPEN, '1');
      return {
        openedTabs,
        activeTab: k,
        open: true,
        tabWidths,
        size: s.mode === 'right' ? tabWidths[k] : s.size,
      };
    });
  },

  closeTab: (k) => {
    set((s) => {
      if (!s.openedTabs.includes(k)) return s;
      const rest = s.openedTabs.filter((t) => t !== k);
      const openedTabs = rest.length > 0 ? rest : ([DEFAULT_TAB] as WorkbenchTabKind[]);
      lsSetString(KEY_TABS, openedTabs.join(','));
      const activeTab = s.activeTab === k ? openedTabs[0] : s.activeTab;
      return {
        openedTabs,
        activeTab,
        size:
          s.mode === 'right'
            ? clampDockSize(s.tabWidths[activeTab], 'right', TAB_MIN_WIDTH[activeTab])
            : s.size,
      };
    });
  },

  commitSize: (n) => {
    const mode = get().mode;
    if (mode === 'right') {
      // 右侧栏：宽度按 **tab** 记（拖终端拉宽不牵连工作区树）。
      const s = get();
      const width = clampDockSize(n, 'right', TAB_MIN_WIDTH[s.activeTab]);
      const tabWidths = { ...s.tabWidths, [s.activeTab]: width };
      lsSetString(KEY_TAB_WIDTHS, JSON.stringify(tabWidths));
      lsSetString(KEY_SIZE, String(width));
      set({ tabWidths, size: width });
      return;
    }
    const size = clampDockSize(n, mode);
    lsSetString(KEY_SIZE, String(size));
    set({ size });
  },

  setTrajectoryOpen: (v) => set({ trajectoryOpen: v }),

  toggleTrajectory: () => set((s) => ({ trajectoryOpen: !s.trajectoryOpen })),
  };
});
