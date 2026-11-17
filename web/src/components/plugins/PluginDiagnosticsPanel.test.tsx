// PluginDiagnosticsPanel 三形态组件测试（批597）：chips（warning=orange /
// informational=已自愈前缀 + tooltip=detail）、section（标题+chips）、banner
// （store 聚合摘要，无 warning 时返回 null）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginAdminView, PluginDiagnosticView } from '../../types/api';
import { PluginDiagnosticsPanel } from './PluginDiagnosticsPanel';

const diag = (over: Partial<PluginDiagnosticView>): PluginDiagnosticView => ({
  code: 'dir_missing',
  severity: 'warning',
  detail: '登记在册但 experts/ 目录缺失',
  ...over,
});

const admin = (over: Partial<PluginAdminView>): PluginAdminView => ({
  name: 'os-basics',
  source: 'market',
  origin: '',
  version: '1.0.0',
  description: '基础运维包',
  disabled: false,
  experts: [],
  fingerprint: 'deadbeef',
  installed_at: '2026-11-18T00:00:00Z',
  dir_present: true,
  diagnostics: [],
  ...over,
});

beforeAll(() => {
  // antd 响应式观察器在 jsdom 无 matchMedia（仓内组件测试通用垫法，同 McpView.test）。
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  usePluginManagementStore.setState({ plugins: [] });
});

describe('PluginDiagnosticsPanel', () => {
  it('chips：warning 码橙色呈现，informational 带「已自愈」前缀且不着橙色', () => {
    render(
      <PluginDiagnosticsPanel
        variant="chips"
        diagnostics={[
          diag({ code: 'dir_missing', severity: 'warning', detail: '登记在册但 experts/ 目录缺失' }),
          diag({ code: 'fingerprint_drift', severity: 'informational', detail: '行指纹已刷新' }),
        ]}
      />,
    );
    const warningTag = screen.getByText('dir_missing');
    expect(warningTag.className).toContain('ant-tag-orange');
    const infoTag = screen.getByText('已自愈 fingerprint_drift');
    expect(infoTag.className).not.toContain('ant-tag-orange');
  });

  it('chips：tooltip 呈现 detail（服务端诊断原话）', async () => {
    render(
      <PluginDiagnosticsPanel
        variant="chips"
        diagnostics={[diag({ code: 'pack_manifest_missing', severity: 'warning', detail: '目录在位但 pack.yaml 缺失' })]}
      />,
    );
    fireEvent.mouseEnter(screen.getByText('pack_manifest_missing'));
    expect(await screen.findByText('目录在位但 pack.yaml 缺失')).toBeTruthy();
  });

  it('chips：diagnostics 为空返回 null（卡片零噪声）', () => {
    const { container } = render(<PluginDiagnosticsPanel variant="chips" diagnostics={[]} />);
    expect(container.textContent).toBe('');
  });

  it('section：strong 标题 + chips（抽屉分节形态）', () => {
    render(
      <PluginDiagnosticsPanel
        variant="section"
        title="诊断"
        diagnostics={[diag({ code: 'dir_missing', severity: 'warning' })]}
      />,
    );
    expect(screen.getByText('诊断')).toBeTruthy();
    expect(screen.getByText('dir_missing')).toBeTruthy();
  });

  it('banner：有 warning 诊断时呈现聚合摘要（code ×count 形态）', () => {
    usePluginManagementStore.setState({
      plugins: [
        admin({ name: 'a', diagnostics: [diag({ code: 'fingerprint_drift', severity: 'warning' }), diag({ code: 'fingerprint_drift', severity: 'warning' })] }),
        admin({ name: 'b', diagnostics: [diag({ code: 'dir_missing', severity: 'warning' }), diag({ code: 'source_mismatch', severity: 'informational' })] }),
      ],
    });
    render(<PluginDiagnosticsPanel variant="banner" />);
    // informational 不进需人工摘要（selectDiagnosticsSummary 只聚 warning）
    expect(screen.getByText('部分插件登记与 experts/ 实盘不一致（需人工处理）')).toBeTruthy();
    expect(screen.getByText('fingerprint_drift ×2、dir_missing ×1')).toBeTruthy();
  });

  it('banner：无 warning 诊断时返回 null', () => {
    usePluginManagementStore.setState({
      plugins: [admin({ name: 'a', diagnostics: [diag({ code: 'register_missing', severity: 'informational' })] })],
    });
    const { container } = render(<PluginDiagnosticsPanel variant="banner" />);
    expect(container.querySelector('.ant-alert-warning')).toBeNull();
  });
});
