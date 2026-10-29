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
  clampDockSize,
  readPersistedTabs,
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

  it('commitSize 落盘且夹取', () => {
    useWorkbenchStore.getState().commitSize(5);
    expect(useWorkbenchStore.getState().size).toBe(MIN_DOCK_SIZE);
    expect(localStorage.getItem('bianque:workbench:size')).toBe(String(MIN_DOCK_SIZE));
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
