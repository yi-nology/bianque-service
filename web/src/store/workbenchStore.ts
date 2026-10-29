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

/** 面板最小尺寸（px）。right 模式是宽、bottom 模式是高。 */
export const MIN_DOCK_SIZE = 280;
/** right 模式占视口宽上限比例。 */
export const MAX_DOCK_WIDTH_RATIO = 0.7;
/** bottom 模式占视口高上限比例。 */
export const MAX_DOCK_HEIGHT_RATIO = 0.75;
/** 移动端断点（与本仓 styles.css 的 @media (max-width: 767px) 同口径）。 */
export const MOBILE_BREAKPOINT = 767;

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

/** 尺寸夹取（读回持久化值时也要夹——旧值可能来自更大的视口）。 */
export function clampDockSize(size: number, mode: WorkbenchDockMode): number {
  if (!Number.isFinite(size) || size <= 0) return MIN_DOCK_SIZE;
  return Math.min(Math.max(Math.round(size), MIN_DOCK_SIZE), resolveDockMaxSize(mode));
}

function readOpen(): boolean {
  return lsGetString(KEY_OPEN) === '1';
}

function readMode(): WorkbenchDockMode {
  return lsGetString(KEY_MODE) === 'bottom' ? 'bottom' : 'right';
}

function readSize(mode: WorkbenchDockMode): number {
  const raw = lsGetString(KEY_SIZE);
  const n = raw ? Number(raw) : NaN;
  return clampDockSize(n, mode);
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
  /** 当前尺寸（px；right=宽，bottom=高）。 */
  size: number;
  activeTab: WorkbenchTabKind;
  openedTabs: WorkbenchTabKind[];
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
  /** 拖拽结束时提交最终尺寸。 */
  commitSize: (n: number) => void;
  setTrajectoryOpen: (v: boolean) => void;
  toggleTrajectory: () => void;
}

export const useWorkbenchStore = create<WorkbenchState>((set, get) => {
  // 一次性读出，避免同一份持久化被读多次（读三次会让「读到一半被改」不可能，
  // 但也让初始化的三个字段来自同一次快照——判据更干净）。
  const initialTabs = readPersistedTabs();
  return {
    open: readOpen(),
    mode: readMode(),
    size: readSize(readMode()),
    activeTab: initialTabs[0] ?? DEFAULT_TAB,
    openedTabs: initialTabs,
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
    const size = clampDockSize(get().size, m);
    lsSetString(KEY_SIZE, String(size));
    set({ mode: m, size });
  },

  forceMode: (m) => {
    if (get().mode === m) return;
    const size = clampDockSize(get().size, m);
    set({ mode: m, size });
  },

  setActiveTab: (k) => {
    set((s) => ({
      activeTab: k,
      openedTabs: s.openedTabs.includes(k) ? s.openedTabs : [...s.openedTabs, k],
    }));
  },

  openTab: (k) => {
    set((s) => {
      const openedTabs = s.openedTabs.includes(k) ? s.openedTabs : [...s.openedTabs, k];
      lsSetString(KEY_TABS, openedTabs.join(','));
      lsSetString(KEY_OPEN, '1');
      return { openedTabs, activeTab: k, open: true };
    });
  },

  closeTab: (k) => {
    set((s) => {
      if (!s.openedTabs.includes(k)) return s;
      const rest = s.openedTabs.filter((t) => t !== k);
      const openedTabs = rest.length > 0 ? rest : ([DEFAULT_TAB] as WorkbenchTabKind[]);
      lsSetString(KEY_TABS, openedTabs.join(','));
      return {
        openedTabs,
        activeTab: s.activeTab === k ? openedTabs[0] : s.activeTab,
      };
    });
  },

  commitSize: (n) => {
    const mode = get().mode;
    const size = clampDockSize(n, mode);
    lsSetString(KEY_SIZE, String(size));
    set({ size });
  },

  setTrajectoryOpen: (v) => set({ trajectoryOpen: v }),

  toggleTrajectory: () => set((s) => ({ trajectoryOpen: !s.trajectoryOpen })),
  };
});
