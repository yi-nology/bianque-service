// MarketListView 组件测试（批598 A）：卡片徽标渲染（已安装/可升级/自带链）、按钮三态
//（批599 C 起 stale 卡「升级」可点走市场升级端点）、市场搜索过滤、分段切换
//（setMarketView）、hub 不可达页内 Alert、安装按钮走市场端点、升级披露闭环。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { MarketEntryView } from '../../types/api';
import { MarketListView } from './MarketListView';

const entry = (over: Partial<MarketEntryView>): MarketEntryView => ({
  id: 'demo',
  name: 'demo',
  category: '',
  installable: true,
  version: '1.2.0',
  api_version: 1,
  description: '演示包',
  experts: ['io-analysis'],
  requires_credentials: [],
  user_config: 0,
  skills: 0,
  changes: 0,
  chain: false,
  installed: false,
  installed_version: '',
  ...over,
});

function resetStore(entries: MarketEntryView[], extra: Record<string, unknown> = {}) {
  usePluginManagementStore.setState({
    plugins: [],
    components: [],
    loading: false,
    fetchError: null,
    marketEntries: entries,
    marketLoading: false,
    marketFetchError: null,
    marketHubUrl: '',
    marketView: 'market',
    marketQuery: '',
    ...extra,
  });
}

async function mockListMarket(entries: MarketEntryView[]) {
  return vi.spyOn(await import('../../api/plugins'), 'listMarket').mockResolvedValue({
    entries,
    hub_url: 'https://hub.example',
    generated_at: '',
  });
}

function mount() {
  return render(
    <AntApp>
      <MarketListView />
    </AntApp>,
  );
}

// antd Button 会对两字汉语动词插空格（「安装」→「安 装」），按压缩空白后的文案取按钮内
// span（Tag 也是 span，靠 closest('button') 排除；Segmented 词面是 div，同样排除）。
function buttonSpan(text: string): HTMLButtonElement {
  return screen.getByText((_content, el) => {
    if (el?.tagName !== 'SPAN' || el.closest('button') === null) return false;
    return (el.textContent ?? '').replace(/\s+/g, '') === text;
  }).closest('button') as HTMLButtonElement;
}

beforeAll(() => {
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 PluginListView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  resetStore([]);
});

describe('MarketListView', () => {
  it('卡片徽标渲染：experts/skills/changes 计数、自带链、已安装灰徽标、可升级橙徽标', async () => {
    // 三卡片的计数/版本词面互相错开（fixture 默认值全 0）：断言用唯一词面锚点。
    await mockListMarket([
      entry({ name: 'demo', experts: ['a', 'b'], skills: 3, changes: 2, chain: true }),
      entry({ name: 'os-basics', skills: 1, installed: true, installed_version: '1.1.0' }),
      entry({ name: 'web-ops', skills: 5, installed: true, installed_version: '1.0.0', version_stale: true, version: '2.0.0' }),
    ]);
    mount();
    // 挂载 effect 会 fetchMarket 重拉（同 spy 返回同数据）
    await waitFor(() => expect(screen.getByText('web-ops')).toBeTruthy());
    expect(screen.getByText('自带链')).toBeTruthy();
    expect(screen.getByText('已安装 v1.1.0')).toBeTruthy();
    expect(screen.getByText('可升级 → v2.0.0')).toBeTruthy();
    expect(screen.getByText('2 专家')).toBeTruthy();
    expect(screen.getByText('3 技能')).toBeTruthy();
    expect(screen.getByText('2 变更')).toBeTruthy();
  });

  it('按钮三态：未装=可点「安装」；已装同版=disabled「已安装」；version_stale=可点「升级」（批599C 激活）', async () => {
    await mockListMarket([
      entry({ name: 'fresh' }),
      entry({ name: 'same', installed: true, installed_version: '1.2.0' }),
      entry({ name: 'stale', installed: true, installed_version: '1.0.0', version_stale: true }),
    ]);
    mount();
    await waitFor(() => expect(screen.getByText('stale')).toBeTruthy());
    expect(buttonSpan('安装').disabled).toBe(false);
    expect(buttonSpan('已安装').disabled).toBe(true);
    expect(buttonSpan('升级').disabled).toBe(false);
  });

  it('点「升级」走市场升级端点（upgradeMarketPlugin 被调）；成功双刷后卡片回到「已安装」disabled', async () => {
    // 首次目录 stale，升级成功后的 fetchMarket 重拉返回同版 ⇒ 卡片按钮态翻转
    //（installed/version_stale 徽标随之刷新——双刷的可见效果）。
    const listMarketSpy = vi
      .spyOn(await import('../../api/plugins'), 'listMarket')
      .mockResolvedValueOnce({
        entries: [entry({ name: 'stale', installed: true, installed_version: '1.0.0', version_stale: true })],
        hub_url: 'https://hub.example',
        generated_at: '',
      })
      .mockResolvedValue({
        entries: [entry({ name: 'stale', installed: true, installed_version: '2.0.0' })],
        hub_url: 'https://hub.example',
        generated_at: '',
      });
    const upgradeSpy = vi
      .spyOn(await import('../../api/plugins'), 'upgradeMarketPlugin')
      .mockResolvedValue({ ok: true, name: 'stale', plugin: {
        name: 'stale', source: 'market', origin: '', version: '2.0.0', description: '', disabled: false,
        experts: [], fingerprint: '', installed_at: '', dir_present: true, diagnostics: [],
      } });
    vi.spyOn(await import('../../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    mount();
    await waitFor(() => expect(buttonSpan('升级')).toBeTruthy());
    expect(listMarketSpy).toHaveBeenCalledTimes(1);
    fireEvent.click(buttonSpan('升级'));
    await waitFor(() => expect(upgradeSpy).toHaveBeenCalledWith('stale', false));
    // fetchAll + fetchMarket 双刷（目录重拉一次）
    await waitFor(() => expect(listMarketSpy).toHaveBeenCalledTimes(2));
    // 点击后的按钮态：stale 徽标消失，卡片回到「已安装」disabled
    await waitFor(() => expect(buttonSpan('已安装')).toBeTruthy());
    expect(buttonSpan('已安装').disabled).toBe(true);
    expect(screen.queryByText('可升级 → v2.0.0')).toBeNull();
  });

  it('破坏性拒绝弹披露 Modal（词面同款），知情确认后带 allow 标志重试', async () => {
    await mockListMarket([
      entry({ name: 'stale', installed: true, installed_version: '1.0.0', version_stale: true }),
    ]);
    const upgradeSpy = vi
      .spyOn(await import('../../api/plugins'), 'upgradeMarketPlugin')
      .mockRejectedValueOnce(new Error('包 stale 带入变更面（破坏性）工具授权：browser-ops/browser_eval'))
      .mockResolvedValue({ ok: true, name: 'stale', plugin: {
        name: 'stale', source: 'market', origin: '', version: '2.0.0', description: '', disabled: false,
        experts: [], fingerprint: '', installed_at: '', dir_present: true, diagnostics: [],
      } });
    vi.spyOn(await import('../../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    mount();
    await waitFor(() => expect(buttonSpan('升级')).toBeTruthy());
    fireEvent.click(buttonSpan('升级'));
    // 披露 Modal（title/okText 与 marketInstall 逐字同款）在 portal 里渲染。
    // ⚠️ 断言写法（UsersView.test 同款）：antd Modal.confirm 标题被拆成多个文本节点 ⇒
    //   整句 findByText 匹配不到 ⇒ 改「确认框容器存在 + 容器内含关键片段」。
    const confirmBox = await waitFor(() => {
      const el = document.querySelector('.ant-modal-confirm');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(confirmBox.textContent ?? '').toContain('该包带入了变更面（破坏性）工具授权');
    expect(confirmBox.textContent ?? '').toContain('知情确认，继续安装');
    // 知情确认（容器内主按钮）→ 重试带 allowDestructiveTools=true（闸门词面↔req 字段成对）
    fireEvent.click(confirmBox.querySelector('.ant-btn-primary') as HTMLElement);
    await waitFor(() => expect(upgradeSpy).toHaveBeenNthCalledWith(2, 'stale', true));
  });

  it('点「安装」走市场端点（installMarketPlugin 被调，allow 标志缺省 false）', async () => {
    await mockListMarket([entry({ name: 'demo' })]);
    const installSpy = vi
      .spyOn(await import('../../api/plugins'), 'installMarketPlugin')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: {
        name: 'demo', source: 'market', origin: '', version: '1.2.0', description: '', disabled: false,
        experts: [], fingerprint: '', installed_at: '', dir_present: true, diagnostics: [],
      } });
    vi.spyOn(await import('../../api/plugins'), 'listPluginAdmin').mockResolvedValue({ plugins: [] });
    vi.spyOn(await import('../../api/plugins'), 'listPlugins').mockResolvedValue({ plugins: [] });
    mount();
    await waitFor(() => expect(buttonSpan('安装')).toBeTruthy());
    fireEvent.click(buttonSpan('安装'));
    await waitFor(() => expect(installSpy).toHaveBeenCalledWith('demo', false));
  });

  it('市场搜索过滤：命中 experts 词面只留对应卡片，计数同步；无命中出空态词面', async () => {
    await mockListMarket([
      entry({ name: 'os-basics', experts: ['io-analysis'] }),
      entry({ name: 'web-ops', experts: [] }),
    ]);
    mount();
    await waitFor(() => expect(screen.getByText('os-basics')).toBeTruthy());
    expect(screen.getByText('web-ops')).toBeTruthy();
    expect(screen.getByText('2/2 个市场包')).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText('搜索市场插件：名称 / 描述 / 专家'), {
      target: { value: 'io-analysis' },
    });
    expect(screen.getByText('os-basics')).toBeTruthy();
    expect(screen.queryByText('web-ops')).toBeNull();
    expect(screen.getByText('1/2 个市场包')).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText('搜索市场插件：名称 / 描述 / 专家'), {
      target: { value: 'zzz-无匹配' },
    });
    expect(screen.getByText('没有匹配「zzz-无匹配」的市场包')).toBeTruthy();
  });

  it('分段切换：点「已安装」落 store marketView=installed，再点「市场」切回', async () => {
    await mockListMarket([]);
    mount();
    expect(usePluginManagementStore.getState().marketView).toBe('market');
    // 空目录无卡片 ⇒ 「已安装」词面只在分段控制里，直接点词面元素
    fireEvent.click(screen.getByText('已安装'));
    expect(usePluginManagementStore.getState().marketView).toBe('installed');
    fireEvent.click(screen.getByText('市场'));
    expect(usePluginManagementStore.getState().marketView).toBe('market');
  });

  it('hub 不可达：页内 warning Alert 显形（文案含 errMsg，不弹 toast）', async () => {
    vi.spyOn(await import('../../api/plugins'), 'listMarket').mockRejectedValue(new Error('502 市场来源不可用'));
    mount();
    expect(await screen.findByText('市场目录不可达：502 市场来源不可用')).toBeTruthy();
    // 空目录 + 失败态不出「市场暂无可用包」空态（失败已由 Alert 显形，Spin 期间不落空态词面）
  });
});
