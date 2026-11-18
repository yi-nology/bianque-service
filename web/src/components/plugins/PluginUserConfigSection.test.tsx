// PluginUserConfigSection 组件测试（批598E）：schema 驱动控件形态（string/bool/number/
// sensitive）、required 星标、__redacted__ 占位不预填、保存组装（整份替换语义：未改动
// 键 wire 原值回传/敏感键占位回传、改动键字符串化、清空的 optional 键缺席）、required
// 清空前端拦截。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginUserConfigOptionView, PluginUserConfigView } from '../../types/api';
import { PluginUserConfigSection } from './PluginUserConfigSection';

const schema: PluginUserConfigOptionView[] = [
  { key: 'endpoint', label: '服务地址', type: 'string', required: true, sensitive: false, default: '' },
  { key: 'region', label: '区域', type: 'string', required: false, sensitive: false, default: 'cn-north' },
  { key: 'insecure', label: '跳过校验', type: 'bool', required: false, sensitive: false, default: 'false' },
  { key: 'timeout', label: '超时秒数', type: 'number', required: false, sensitive: false, default: '30' },
  { key: 'token', label: '访问令牌', type: 'string', required: false, sensitive: true, default: '' },
];

const values: Record<string, string> = {
  endpoint: 'https://host',
  region: 'cn-south',
  insecure: 'true',
  timeout: '60',
  token: '__redacted__',
};

function configFixture(over?: Partial<PluginUserConfigView>): PluginUserConfigView {
  return { values, schema, config_incomplete: false, missing_required: [], ...over };
}

async function mockUserConfig(view: PluginUserConfigView) {
  return vi.spyOn(await import('../../api/plugins'), 'getPluginUserConfig').mockResolvedValue(view);
}

// 保存成功路径需要 store runOperation 的 fetchAll 重拉（admin/组成双视图）
function mockFetchAll() {
  return Promise.all([
    import('../../api/plugins').then((m) =>
      vi.spyOn(m, 'listPluginAdmin').mockResolvedValue({
        plugins: [
          {
            name: 'demo', source: 'market', origin: '', version: '1.0.0', description: '',
            disabled: false, experts: [], fingerprint: '', installed_at: '', dir_present: true,
            diagnostics: [], user_config_schema: schema, user_config_values: values,
          },
        ],
      }),
    ),
    import('../../api/plugins').then((m) => vi.spyOn(m, 'listPlugins').mockResolvedValue({ plugins: [] })),
  ]);
}

function mount() {
  return render(
    <AntApp>
      <PluginUserConfigSection name="demo" />
    </AntApp>,
  );
}

// antd Button 会对两字汉语动词插空格（「保存」→「保 存」，同 MarketListView.test 的
// buttonSpan 手法）：按压缩空白后的文案取按钮内 span。
function saveButton(): HTMLButtonElement {
  return screen.getByText((_content, el) => {
    if (el?.tagName !== 'SPAN' || el.closest('button') === null) return false;
    return (el.textContent ?? '').replace(/\s+/g, '') === '保存';
  }).closest('button') as HTMLButtonElement;
}

beforeAll(() => {
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 MarketListView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  usePluginManagementStore.setState({ plugins: [], components: [], operations: [] });
  vi.restoreAllMocks();
});

describe('PluginUserConfigSection', () => {
  it('schema 渲染：四类控件形态落位（string=Input / bool=Switch / number=InputNumber / sensitive=密码框）', async () => {
    await mockUserConfig(configFixture());
    mount();
    await waitFor(() => expect(screen.getByText('服务地址')).toBeTruthy());
    expect(document.querySelector('.ant-switch')).not.toBeNull();
    expect(document.querySelector('.ant-input-number')).not.toBeNull();
    expect(document.querySelector('input[type="password"]')).not.toBeNull();
    // 现值落位（string 控件按 label 关联取到）
    expect((screen.getByLabelText('服务地址') as HTMLInputElement).value).toBe('https://host');
  });

  it('required 星标只落 required 项；default 有值出 placeholder 提示', async () => {
    await mockUserConfig(configFixture());
    mount();
    await waitFor(() => expect(screen.getByText('服务地址')).toBeTruthy());
    const requiredLabel = screen.getByText('服务地址').closest('label');
    expect(requiredLabel?.className).toContain('ant-form-item-required');
    const optionalLabel = screen.getByText('区域').closest('label');
    expect(optionalLabel?.className).not.toContain('ant-form-item-required');
    // default 提示（region 缺省 cn-north / timeout 缺省 30）
    expect(screen.getByPlaceholderText('缺省 cn-north')).toBeTruthy();
    expect(screen.getByPlaceholderText('缺省 30')).toBeTruthy();
  });

  it('__redacted__ 不预填表单：密码框空值 + placeholder「已设置（不回显）」', async () => {
    await mockUserConfig(configFixture());
    mount();
    const pwd = (await screen.findByPlaceholderText('已设置（不回显）')) as HTMLInputElement;
    expect(pwd.value).toBe('');
  });

  it('保存组装（整份替换）：未改动键 wire 原值回传（敏感=占位）、改动键字符串化（bool/number）', async () => {
    await mockUserConfig(configFixture());
    await mockFetchAll();
    const setSpy = vi
      .spyOn(await import('../../api/plugins'), 'setPluginUserConfig')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: { name: 'demo' } as never });

    mount();
    await waitFor(() => expect(screen.getByText('服务地址')).toBeTruthy());
    // 改动：string endpoint、bool 开→关、number 60→72；token/region 不动
    fireEvent.change(screen.getByLabelText('服务地址'), { target: { value: 'https://new' } });
    fireEvent.click(screen.getByRole('switch'));
    fireEvent.change(screen.getByPlaceholderText('缺省 30'), { target: { value: '72' } });
    fireEvent.click(saveButton());

    await waitFor(() => expect(setSpy).toHaveBeenCalledTimes(1));
    expect(setSpy).toHaveBeenCalledWith('demo', {
      endpoint: 'https://new', // 改动：string 直传
      region: 'cn-south', // 未改动：wire 原值回传（整份替换下不丢键）
      insecure: 'false', // 改动：bool → 'false'
      timeout: '72', // 改动：number → String(v)
      token: '__redacted__', // 未改动敏感键：占位原样回传（服务端回填现值）
    });
    // 成功消息 + 重拉打码回显
    expect(await screen.findByText('已保存配置')).toBeTruthy();
    const getSpy = (await import('../../api/plugins')).getPluginUserConfig as ReturnType<typeof vi.fn>;
    await waitFor(() => expect(getSpy).toHaveBeenCalledTimes(2));
  });

  it('required 清空=前端拦截提示，不发请求（与后端同判据）', async () => {
    await mockUserConfig(configFixture());
    const setSpy = vi
      .spyOn(await import('../../api/plugins'), 'setPluginUserConfig')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: { name: 'demo' } as never });
    mount();
    await waitFor(() => expect(screen.getByText('服务地址')).toBeTruthy());
    fireEvent.change(screen.getByLabelText('服务地址'), { target: { value: '' } });
    fireEvent.click(saveButton());
    expect(await screen.findByText('必填配置项未填写：服务地址')).toBeTruthy();
    expect(setSpy).not.toHaveBeenCalled();
  });

  it('sensitive 改动提交新值（非占位）；清空的 optional 键不进 payload（整份替换=显式清值）', async () => {
    await mockUserConfig(configFixture());
    await mockFetchAll();
    const setSpy = vi
      .spyOn(await import('../../api/plugins'), 'setPluginUserConfig')
      .mockResolvedValue({ ok: true, name: 'demo', plugin: { name: 'demo' } as never });
    mount();
    await waitFor(() => expect(screen.getByText('服务地址')).toBeTruthy());
    // optional string 清空 + 敏感键输入新值；其余不动
    fireEvent.change(screen.getByLabelText('区域'), { target: { value: '' } });
    fireEvent.change(screen.getByPlaceholderText('已设置（不回显）'), { target: { value: 'new-secret' } });
    fireEvent.click(saveButton());

    await waitFor(() => expect(setSpy).toHaveBeenCalledTimes(1));
    const payload = setSpy.mock.calls[0][1] as Record<string, string>;
    expect(payload.token).toBe('new-secret'); // 改动的敏感键=新值（不是占位）
    expect('region' in payload).toBe(false); // 清空的 optional 键缺席（显式清值）
    expect(payload.endpoint).toBe('https://host'); // 未改动 required：wire 原值保留
    expect(payload.timeout).toBe('60');
  });

  it('拉取失败：页内 error Alert 显形（不伪装空表单）', async () => {
    vi.spyOn(await import('../../api/plugins'), 'getPluginUserConfig').mockRejectedValue(new Error('503 down'));
    mount();
    expect(await screen.findByText('读包用户配置失败：503 down')).toBeTruthy();
    // 失败态不出表单（配置表单是抽屉里唯一的 ant-form）
    expect(document.querySelector('.ant-form')).toBeNull();
  });
});
