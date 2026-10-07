// assetNavStore 路由直测：初始从 hash 解析与回落 / navigate 写 hash / hashchange 同步（前进
// 后退、手改 URL）/ 旧深链形态不动 view / focus+seq 语义（重复跳转可触发、无 focus 清空）。
// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest';

// 每个用例重置模块：store 初始 view 在模块加载时从 location.hash 解析，须先摆好 hash 再 import。
const load = () => import('./assetNavStore');
const flush = () => new Promise((r) => setTimeout(r, 0));

beforeEach(() => {
  vi.resetModules();
  window.location.hash = '';
});

describe('初始解析', () => {
  it('资产键深链 #/experts 翻译为设置页 tab（批次一百二十五）', async () => {
    window.location.hash = '#/experts';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('settings');
    // 地址同步重写：SettingsView 的 readTab 才能读到 ?tab= 定位对应段
    expect(window.location.hash).toBe('#/settings?tab=experts');
  });

  it('设置页 tab 深链原样保留（query 不被规范化抹掉）', async () => {
    window.location.hash = '#/settings?tab=model';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('settings');
    expect(window.location.hash).toBe('#/settings?tab=model');
  });

  it('空 hash 回落会话页', async () => {
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
  });

  it('未知页面键回落会话页', async () => {
    window.location.hash = '#/nope';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
  });

  it('旧深链形态（#session=）不当作页面', async () => {
    window.location.hash = '#session=abc';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
  });

  it('已撤并键 #/chains 不再翻译，回落会话页（2026-10-07 兼容清扫撤旧深链翻译）', async () => {
    window.location.hash = '#/chains';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
  });

  it('已撤并键 #/automation 不再翻译，回落会话页（2026-10-07 兼容清扫撤旧深链翻译）', async () => {
    window.location.hash = '#/automation';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
  });
});

describe('navigate 与 hashchange', () => {
  it('navigate 工作台键写 hash 并切页', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('overview');
    expect(window.location.hash).toBe('#/overview');
    expect(useAssetNav.getState().view).toBe('overview');
  });

  it('navigate 资产键翻译为设置页 tab', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('experts');
    expect(window.location.hash).toBe('#/settings?tab=experts');
    expect(useAssetNav.getState().view).toBe('settings');
  });

  it('navigate 工作台键带 tab 参写 query（批次一百七十二）', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('workflows', undefined, 'schedules');
    expect(window.location.hash).toBe('#/workflows?tab=schedules');
    expect(useAssetNav.getState().view).toBe('workflows');
  });

  it('外部 hash 变更（前进/后退/手改）同步回 store', async () => {
    const { useAssetNav } = await load();
    window.location.hash = '#/skills';
    await flush(); // jsdom 的 hashchange 异步派发
    expect(useAssetNav.getState().view).toBe('skills');
  });

  it('非页面 hash（#approval= 深链）不改变 view', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('experts');
    window.location.hash = '#approval=x1';
    await flush();
    expect(useAssetNav.getState().view).toBe('settings');
  });

  it('hashchange 同步不抹掉设置页 tab query', async () => {
    const { useAssetNav } = await load();
    window.location.hash = '#/settings?tab=model';
    await flush();
    expect(useAssetNav.getState().view).toBe('settings');
    expect(window.location.hash).toBe('#/settings?tab=model');
  });

  it('navigate 同页幂等：不误触发 hashchange 副作用', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('mcp');
    useAssetNav.getState().navigate('mcp');
    expect(window.location.hash).toBe('#/mcp');
    expect(useAssetNav.getState().view).toBe('mcp');
  });
});

describe('focus 语义', () => {
  it('focus 入栈带 seq 自增，可重复触发同目标', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('experts', 'os-basics/disk');
    expect(useAssetNav.getState().focus).toBe('os-basics/disk');
    const seq1 = useAssetNav.getState().focusSeq;
    useAssetNav.getState().navigate('experts', 'os-basics/disk');
    expect(useAssetNav.getState().focusSeq).toBe(seq1 + 1);
  });

  it('无 focus 的 navigate 清空 focus 且 seq 不变', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('experts', 'os-basics/disk');
    const seq = useAssetNav.getState().focusSeq;
    useAssetNav.getState().navigate('skills');
    expect(useAssetNav.getState().focus).toBeNull();
    expect(useAssetNav.getState().focusSeq).toBe(seq);
  });

  it('hashchange 同步 view 不触碰 focus', async () => {
    const { useAssetNav } = await load();
    useAssetNav.getState().navigate('experts', 'os-basics/disk');
    window.location.hash = '#/mcp';
    await flush();
    expect(useAssetNav.getState().view).toBe('mcp');
    expect(useAssetNav.getState().focus).toBe('os-basics/disk');
  });
});

describe('openSession 会话选择进 URL（批次二百追加二）', () => {
  it('openSession 写 #/sessions/<id> 路径形态并选中会话（可刷新/分享）', async () => {
    window.location.hash = '#/overview';
    const { useAssetNav } = await load();
    const { useSessionStore } = await import('./sessionStore');
    const selectSpy = vi.spyOn(useSessionStore.getState(), 'selectSession').mockImplementation(() => {});
    useAssetNav.getState().openSession('sess-1007-abc');
    expect(window.location.hash).toBe('#/sessions/sess-1007-abc');
    expect(useAssetNav.getState().view).toBe('sessions');
    expect(selectSpy).toHaveBeenCalledWith('sess-1007-abc');
    selectSpy.mockRestore();
  });

  it('深链 #/sessions/<id> 不被当作页面键（view 回落会话页，hash 保留给 App 深链 handler）', async () => {
    window.location.hash = '#/sessions/sess-1007-abc';
    const { useAssetNav } = await load();
    expect(useAssetNav.getState().view).toBe('sessions');
    expect(window.location.hash).toBe('#/sessions/sess-1007-abc');
  });
});

describe('openWelcome 新会话空态直发（批次二百一十三）', () => {
  it('清会话选中回会话页，URL 抹掉会话深链（空态刷新不被拉回旧会话）', async () => {
    window.location.hash = '#/sessions/sess-1007-abc';
    const { useAssetNav } = await load();
    const { useSessionStore } = await import('./sessionStore');
    const selectSpy = vi.spyOn(useSessionStore.getState(), 'selectSession').mockImplementation(() => {});
    useAssetNav.getState().openWelcome();
    expect(window.location.hash).toBe('#/sessions');
    expect(useAssetNav.getState().view).toBe('sessions');
    expect(selectSpy).toHaveBeenCalledWith(null);
    selectSpy.mockRestore();
  });

  it('从资产页发起同样落会话页空态（发起类入口统一收敛）', async () => {
    window.location.hash = '#/approvals';
    const { useAssetNav } = await load();
    const { useSessionStore } = await import('./sessionStore');
    const selectSpy = vi.spyOn(useSessionStore.getState(), 'selectSession').mockImplementation(() => {});
    useAssetNav.getState().openWelcome();
    expect(window.location.hash).toBe('#/sessions');
    expect(useAssetNav.getState().view).toBe('sessions');
    selectSpy.mockRestore();
  });
});
