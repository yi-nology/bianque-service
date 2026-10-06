// McpView 组件测试（jsdom）：mock API 层，验证批次五十六 B 状态面——连接态徽标
// （failed 错误内联 / unknown 语义）/ 传输与目录工具数 / 两态启停标记。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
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
}));

import * as invApi from '../../api/inventory';
const mocked = vi.mocked(invApi.listMcp);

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
