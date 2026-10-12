// McpView 组件测试（jsdom）：mock API 层，验证批次五十六 B 状态面——连接态徽标
// （failed 错误内联 / unknown 语义）/ 传输与目录工具数 / 两态启停标记。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { McpView } from './McpView';
import type { McpServerView } from '../../types/api';

beforeAll(() => {
  // antd 响应式栅格在 jsdom 无 matchMedia（同 OverviewView.test 约定）
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener: () => {}, removeListener: () => {},
    addEventListener: () => {}, removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

const baseRow: McpServerView = {
  name: 'sysprobe',
  command: '${BQ_TOOLS_BIN} sysprobe',
  enabled: true,
  tools: ['list_analyzers', 'run_analyzers'],
  granted_by: [],
  overridden: false,
  used_by_skills: [],
  manifest_version: '',
  declared_tools: [],
  undeclared_tools: [],
  transport: 'stdio',
  conf_enabled: true,
  runtime_enabled: true,
  status: 'connected',
  tool_count: 2,
  last_error: '',
  failure_kind: '',
  tool_risks: [
    { name: 'list_analyzers', level: 'low' },
    { name: 'run_analyzers', level: 'low' },
  ],
  auth_url: '',
  has_auth: false,
  from_pack: '',
  pack_activated: false,
  credentials: [],
  creds_overridden: false,
};

const failedRow: McpServerView = {
  ...baseRow,
  name: 'k8sgpt',
  command: 'k8sgpt serve --mcp',
  transport: 'http',
  status: 'failed',
  failure_kind: 'connection',
  last_error: 'connection refused 127.0.0.1:18089',
  tool_count: 0,
  tool_risks: [],
};

const rows = (extra: McpServerView[]) => Promise.resolve({ servers: [baseRow, failedRow, ...extra] });

vi.mock('../../api/inventory', () => ({
  listMcp: vi.fn(),
  setMcpEnabled: vi.fn(async () => ({})),
  setMcpGovernance: vi.fn(async () => ({ server: '', activated: false })),
  probeMcp: vi.fn(),
}));

vi.mock('../../api/lineage', () => ({
  getLineage: vi.fn(async (focus: string) => ({
    focus: { kind: 'server', name: focus },
    nodes: [
      { kind: 'server', name: focus },
      { kind: 'expert', name: 'specialists/io-analysis' },
    ],
    edges: [
      { from: { kind: 'server', name: focus }, to: { kind: 'expert', name: 'specialists/io-analysis' }, relation: 'grants' },
    ],
  })),
}));

vi.mock('../../api/credentials', () => ({
  listCredentials: vi.fn(async () => ({
    credentials: [
      { name: 'prod', type: 'gitlab', enabled: true },
      { name: 'bare', type: 'ssh', enabled: true },
      { name: 'dead', type: 'ssh', enabled: false },
    ],
  })),
}));

import * as invApi from '../../api/inventory';
import * as lineageApi from '../../api/lineage';
const mocked = vi.mocked(invApi.listMcp);
const mockedGov = vi.mocked(invApi.setMcpGovernance);
const mockedProbe = vi.mocked(invApi.probeMcp);
const mockedLineage = vi.mocked(lineageApi.getLineage);

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe('McpView 状态面（批次五十六 B）', () => {
  it('connected 徽标 + stdio 传输 + 目录工具数', async () => {
    mocked.mockImplementation(() => rows([]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getAllByText('已连接').length).toBeGreaterThan(0));
    expect(screen.getByText('stdio')).toBeTruthy();
    expect(screen.getByText('目录 2 工具')).toBeTruthy();
  });

  it('failed 徽标带失败归类且错误内联', async () => {
    mocked.mockImplementation(() => rows([]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getByText('探活失败·connection')).toBeTruthy());
    expect(screen.getByText(/connection refused 127\.0\.0\.1:18089/)).toBeTruthy();
    expect(screen.getByText('HTTP')).toBeTruthy();
  });

  it('off 状态（配置关闭）与 unknown（未建连）分别呈现', async () => {
    mocked.mockImplementation(() => rows([
      { ...baseRow, name: 'a2a', enabled: false, status: 'off', conf_enabled: false, runtime_enabled: true },
      { ...baseRow, name: 'lazy', status: 'unknown', tool_count: 0 },
    ]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getByText('配置关闭')).toBeTruthy());
    expect(screen.getByText('未连接')).toBeTruthy();
  });
});

describe('McpView 治理面（批次一百八十七）', () => {
  const packRow: McpServerView = {
    ...baseRow,
    name: 'gitlab-ops',
    from_pack: 'gitlab-ops',
    enabled: false,
    status: 'off',
  };

  it('包声明行渲染来源/未激活标记，激活经确认后调 governance', async () => {
    mocked.mockImplementation(() => rows([packRow]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getByText('包 gitlab-ops')).toBeTruthy());
    expect(screen.getByText('未激活')).toBeTruthy();
    // Popconfirm：点「激活」→ 确认弹层「确认激活」。（antd primary 两字 CJK 按钮
    // 自动插空格「激 活」——锚定正则只咬按钮 span，避开告警条与「未激活」Tag。）
    fireEvent.click(screen.getByText(/^\s*激\s*活\s*$/, { selector: 'span' }));
    await waitFor(() => expect(screen.getByText('确认激活')).toBeTruthy());
    fireEvent.click(screen.getByText('确认激活'));
    await waitFor(() =>
      expect(mockedGov).toHaveBeenCalledWith('gitlab-ops', { activated: true }),
    );
  });

  it('绑定弹层预载生效绑定，保存调 governance 整体替换', async () => {
    mocked.mockImplementation(() => rows([{ ...packRow, credentials: ['gitlab:prod'], creds_overridden: true, pack_activated: true }]));
    render(<AntApp><McpView /></AntApp>);
    // 作用域钉到 gitlab-ops 卡片——首卡 sysprobe 同样有「绑定」按钮，全局查询会点错卡
    const card = await waitFor(() => {
      const el = screen.getByText('包 gitlab-ops').closest('.ant-card');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    fireEvent.click(within(card).getByText('绑定'));
    await waitFor(() => expect(screen.getByText(/绑定凭证 → gitlab-ops/)).toBeTruthy());
    fireEvent.click(screen.getByText('保存绑定'));
    await waitFor(() =>
      expect(mockedGov).toHaveBeenCalledWith('gitlab-ops', { credentials: ['gitlab:prod'] }),
    );
  });

  it('清除覆盖直调 governance（回定义，无确认）', async () => {
    mocked.mockImplementation(() => rows([{ ...packRow, creds_overridden: true, pack_activated: true }]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getByText('清除覆盖')).toBeTruthy());
    fireEvent.click(screen.getByText('清除覆盖'));
    await waitFor(() =>
      expect(mockedGov).toHaveBeenCalledWith('gitlab-ops', { clear_credentials: true }),
    );
  });
});

describe('McpView 血缘入口（批次三百二十三）', () => {
  it('卡片「血缘」按钮开抽屉并按 server 焦点拉取子图', async () => {
    mocked.mockImplementation(() => rows([]));
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getAllByText('已连接').length).toBeGreaterThan(0));
    expect(mockedLineage).not.toHaveBeenCalled();
    // 每卡一个「血缘」（antd 双汉字按钮插空格「血 缘」）；首卡=baseRow sysprobe
    const btns = screen.getAllByText(/^\s*血\s*缘\s*$/, { selector: 'span' });
    fireEvent.click(btns[0]);
    await waitFor(() => expect(mockedLineage).toHaveBeenCalledWith('sysprobe', 1));
    // 抽屉内容显形：焦点子图的专家节点（清单按钮面）
    expect(await screen.findByRole('button', { name: 'specialists/io-analysis' })).toBeTruthy();
  });
});

describe('McpView 探测闭环（批次三百二十四）', () => {
  it('点「探测」调 probeMcp，结果面板就地展开工具明细（描述+schema 折叠）', async () => {
    mocked.mockImplementation(() => rows([]));
    mockedProbe.mockResolvedValue({
      name: 'sysprobe', status: 'connected', last_error: '', failure_kind: '',
      tool_count: 2, auth_url: '', elapsed_ms: 1234,
      tools: [
        { name: 'list_analyzers', description: '列出可用分析器', risk: 'low', input_schema: '{"type":"object"}' },
        { name: 'run_analyzers', description: '执行分析', risk: 'high', input_schema: '' },
      ],
    });
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getAllByText('已连接').length).toBeGreaterThan(0));
    // 每卡一个「探测」（antd 双汉字按钮插空格「探 测」）；首卡=baseRow sysprobe
    const btns = screen.getAllByRole('button', { name: /探\s*测/ });
    fireEvent.click(btns[0]);
    await waitFor(() => expect(mockedProbe).toHaveBeenCalledWith('sysprobe'));
    expect(await screen.findByText('探测结果')).toBeTruthy();
    expect(screen.getByText(/1234ms/)).toBeTruthy();
    expect(screen.getByText('列出可用分析器')).toBeTruthy();
    expect(screen.getByText('执行分析')).toBeTruthy();
    // schema 折叠面（原生 details/summary；仅有 input_schema 的工具出折叠）
    expect(screen.getAllByText('输入 schema')).toHaveLength(1);
    // 探测成功后清单 refetch（连接态随真实建连刷新）
    await waitFor(() => expect(mocked).toHaveBeenCalledTimes(2));
  });

  it('探测失败：面板显形错误与失败归类，不抛全局异常', async () => {
    mocked.mockImplementation(() => rows([]));
    mockedProbe.mockResolvedValue({
      name: 'sysprobe', status: 'failed', last_error: 'dial tcp 127.0.0.1:9999: connect: refused',
      failure_kind: 'connection', tool_count: 0, auth_url: '', elapsed_ms: 3021, tools: [],
    });
    render(<AntApp><McpView /></AntApp>);
    await waitFor(() => expect(screen.getAllByText('已连接').length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole('button', { name: /探\s*测/ })[0]);
    expect(await screen.findByText('探测结果')).toBeTruthy();
    expect(screen.getByText(/dial tcp 127\.0\.0\.1:9999/)).toBeTruthy();
    // 面板 Tag 与 failedRow（k8sgpt）卡片状态行同款「探活失败·connection」——双匹配为证
    expect(screen.getAllByText('探活失败·connection').length).toBeGreaterThanOrEqual(2);
  });
});
