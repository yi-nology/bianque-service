// 工作台 store 判据（批次四百五十五；批次四百六十增补：轨迹退役的迁移 + 抽屉开关）。
//
// 判据面打在**真正被读取的量**上：
//   · 尺寸夹取（clampDockSize）——上下限与非法值；
//   · tab 集合的增删与「关到空不塌」；
//   · 模式切换时尺寸语义换算（宽↔高）重新夹取；
//   · 移动端强制 bottom **不写持久化**（forceMode 与 setMode 的区别）；
//   · ⭐ 迁移：旧版本持久化的 'trajectory' tab 必须被剔掉（轨迹已移出侧栏）。
// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest';
import {
  MIN_DOCK_SIZE,
  TAB_MIN_WIDTH,
  clampDockSize,
  readPersistedTabs,
  readTabWidths,
  resolveDockMaxSize,
  useWorkbenchStore,
} from './workbenchStore';

describe('workbenchStore', () => {
  beforeEach(() => {
    localStorage.clear();
    useWorkbenchStore.setState({
      open: false,
      mode: 'right',
      size: MIN_DOCK_SIZE,
      activeTab: 'workspace',
      openedTabs: ['workspace'],
      tabWidths: { terminal: TAB_MIN_WIDTH.terminal, workspace: TAB_MIN_WIDTH.workspace, changes: TAB_MIN_WIDTH.changes },
      trajectoryOpen: false,
    });
  });

  it('clampDockSize 夹住下限与上限，非法值回落缺省', () => {
    expect(clampDockSize(10, 'right')).toBe(MIN_DOCK_SIZE);
    expect(clampDockSize(-5, 'right')).toBe(MIN_DOCK_SIZE);
    expect(clampDockSize(NaN, 'right')).toBe(MIN_DOCK_SIZE);
    const max = resolveDockMaxSize('right');
    expect(clampDockSize(max + 9999, 'right')).toBe(max);
    expect(clampDockSize(500, 'right')).toBe(500);
  });

  it('openTab 开面板并把 tab 并入集合', () => {
    useWorkbenchStore.getState().openTab('terminal');
    const s = useWorkbenchStore.getState();
    expect(s.open).toBe(true);
    expect(s.activeTab).toBe('terminal');
    expect(s.openedTabs).toContain('terminal');
  });

  it('closeTab 关到只剩一个时回落缺省 tab，不塌成空集合', () => {
    useWorkbenchStore.setState({ openedTabs: ['workspace'], activeTab: 'workspace' });
    useWorkbenchStore.getState().closeTab('workspace');
    const s = useWorkbenchStore.getState();
    expect(s.openedTabs).toEqual(['workspace']);
    expect(s.activeTab).toBe('workspace');
  });

  it('closeTab 关掉非当前 tab 时不抢当前选中', () => {
    useWorkbenchStore.setState({ openedTabs: ['workspace', 'terminal'], activeTab: 'workspace' });
    useWorkbenchStore.getState().closeTab('terminal');
    expect(useWorkbenchStore.getState().activeTab).toBe('workspace');
  });

  it('setMode 写持久化，forceMode 不写（移动端强制 bottom 不覆盖用户选择）', () => {
    useWorkbenchStore.getState().setMode('bottom');
    expect(localStorage.getItem('bianque:workbench:mode')).toBe('bottom');

    useWorkbenchStore.getState().setMode('right');
    localStorage.removeItem('bianque:workbench:mode');
    useWorkbenchStore.getState().forceMode('bottom');
    expect(useWorkbenchStore.getState().mode).toBe('bottom');
    expect(localStorage.getItem('bianque:workbench:mode')).toBeNull();
  });

  it('commitSize 落盘且夹取（**夹到该 tab 的最小可用宽**，不是全局下限）', () => {
    useWorkbenchStore.getState().commitSize(5);
    // ⭐ 判据打在「真正被读取的量」上：右侧栏宽度有**每 tab 的下限**
    // （工作区 300 / 终端 520 / 产物 diff 640）⇒ 拖到 5px 也只能到该 tab 的下限。
    expect(useWorkbenchStore.getState().size).toBe(TAB_MIN_WIDTH.workspace);
    expect(localStorage.getItem('bianque:workbench:size')).toBe(String(TAB_MIN_WIDTH.workspace));
  });

  // ── 批次四百六十一：每 tab 各自的宽度 ──

  it('commitSize 的宽度按 tab 记：拖终端不牵连工作区', () => {
    const s = useWorkbenchStore.getState();
    s.setActiveTab('terminal');
    // ⚠️ 取值必须落在视口上限内（jsdom innerWidth=1024 ⇒ 上限 716），
    // 否则断言的是「视口夹取」而不是「按 tab 记」。
    const W = 600;
    useWorkbenchStore.getState().commitSize(W);
    expect(useWorkbenchStore.getState().tabWidths.terminal).toBe(W);

    // 切回工作区 ⇒ 宽度是工作区自己记的值，不被终端的 600 带走。
    useWorkbenchStore.getState().setActiveTab('workspace');
    expect(useWorkbenchStore.getState().size).toBe(TAB_MIN_WIDTH.workspace);

    // 切回终端 ⇒ 还原成 600（用户拖过的宽度按 tab 记）。
    useWorkbenchStore.getState().setActiveTab('terminal');
    expect(useWorkbenchStore.getState().size).toBe(W);
  });

  it('切 tab 时宽度低于该 tab 最小可用宽则自动放大', () => {
    useWorkbenchStore.setState({
      tabWidths: { terminal: 100, workspace: 100, changes: 100 },
    });
    useWorkbenchStore.getState().setActiveTab('terminal');
    expect(useWorkbenchStore.getState().size).toBe(TAB_MIN_WIDTH.terminal);
  });

  it('每 tab 宽度落盘，读回时仍按各 tab 的下限夹取', () => {
    useWorkbenchStore.getState().setActiveTab('terminal');
    useWorkbenchStore.getState().commitSize(600);
    const raw = localStorage.getItem('bianque:workbench:tab-widths');
    expect(raw).toBeTruthy();
    const widths = readTabWidths();
    expect(widths.terminal).toBe(600);
    // 工作区没被拖过 ⇒ 落回它自己的最小可用宽。
    expect(widths.workspace).toBe(TAB_MIN_WIDTH.workspace);
  });

  it('迁移：旧的全局宽度给每个 tab 播种（各 tab 各自夹取）', () => {
    // 660 ≥ 三个 tab 的最大下限（changes=640）且 ≤ 视口上限（716）⇒ 三者都取 660。
    localStorage.setItem('bianque:workbench:size', '660');
    const widths = readTabWidths();
    // 播种值高于各 tab 下限 ⇒ 都取 660（用户当年拉宽过，不丢）。
    expect(widths.terminal).toBe(660);
    expect(widths.workspace).toBe(660);
    expect(widths.changes).toBe(660);
  });

  it('迁移：播种值超出视口上限时按上限夹取（不越界）', () => {
    localStorage.setItem('bianque:workbench:size', '5000');
    const widths = readTabWidths();
    const max = resolveDockMaxSize('right');
    expect(widths.terminal).toBe(max);
    expect(widths.changes).toBe(max);
  });

  it('迁移：旧全局宽度低于某 tab 下限时，该 tab 抬到自己的下限', () => {
    localStorage.setItem('bianque:workbench:size', '300');
    const widths = readTabWidths();
    expect(widths.workspace).toBe(300); // 300 恰是工作区下限 ⇒ 不动
    expect(widths.terminal).toBe(TAB_MIN_WIDTH.terminal); // 300 < 520 ⇒ 抬到 520
    expect(widths.changes).toBe(TAB_MIN_WIDTH.changes); // 300 < 640 ⇒ 抬到 640
  });

  // ── 批次四百六十一：浮窗态 ──

  it('面板位置支持浮窗态且写持久化', () => {
    useWorkbenchStore.getState().setMode('popup');
    expect(useWorkbenchStore.getState().mode).toBe('popup');
    expect(localStorage.getItem('bianque:workbench:mode')).toBe('popup');
  });

  it('setOpen 写持久化开关', () => {
    useWorkbenchStore.getState().setOpen(true);
    expect(localStorage.getItem('bianque:workbench:open')).toBe('1');
    useWorkbenchStore.getState().toggle();
    expect(useWorkbenchStore.getState().open).toBe(false);
  });

  // ── 批次四百六十：轨迹退役的迁移 ──

  it('迁移：旧版本持久化的 trajectory tab 被剔掉，不留在侧栏里', () => {
    localStorage.setItem('bianque:workbench:tabs', 'trajectory');
    expect(readPersistedTabs()).not.toContain('trajectory');
    expect(readPersistedTabs()).toEqual(['workspace']);
  });

  it('迁移：遗留 trajectory 与新 tab 混存时，只留下新 tab', () => {
    localStorage.setItem('bianque:workbench:tabs', 'trajectory,terminal');
    expect(readPersistedTabs()).toEqual(['terminal']);
  });

  it('迁移：无非法的持久化集合回落缺省 tab，不塌成空', () => {
    localStorage.setItem('bianque:workbench:tabs', 'trajectory');
    expect(readPersistedTabs().length).toBeGreaterThan(0);
    localStorage.removeItem('bianque:workbench:tabs');
    expect(readPersistedTabs()).toEqual(['workspace']);
  });

  it('轨迹抽屉开关是临时态：不写持久化', () => {
    useWorkbenchStore.getState().setTrajectoryOpen(true);
    expect(useWorkbenchStore.getState().trajectoryOpen).toBe(true);
    expect(localStorage.getItem('bianque:workbench:trajectory')).toBeNull();
    useWorkbenchStore.getState().toggleTrajectory();
    expect(useWorkbenchStore.getState().trajectoryOpen).toBe(false);
  });
});
