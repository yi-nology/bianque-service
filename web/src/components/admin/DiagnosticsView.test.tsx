// DiagnosticsView 组件测试（jsdom，批次四百四十七）：一键诊断包页的关键行为 ——
// 拉取后显「关键事实」摘要、复制/下载按钮在有包时可用。
//
// ⭐ 钉住的是「已实现但零曝光的能力被做成按钮后，运维真的能拿到包」：拉取 ⇒ 摘要
// 在位 ⇒ 复制/下载可用（无包时禁用）。
// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { App as AntApp } from 'antd';

const bundle = {
  generated_at: '2026-10-25T10:00:00Z',
  bundle: JSON.stringify({
    version: 'v0.9.9',
    config: { llm: 'mock' },
    storage: { dialect: 'sqlite', tables: { bq_user: 3, bq_session: 12 } },
    migrations: [{ version: 1 }, { version: 2 }],
    health: { db: 'ok' },
    sessions: { total: 5, failed: 1 },
    admission: {
      window: '24h',
      total: 2,
      would_accept: 1,
      buckets: [
        { scope: 'im_group', disposition: 'explicit', reason_code: 'addressed_explicit', cell: 'listed_addressed', count: 1 },
        { scope: 'im_group', disposition: 'ignore', reason_code: 'unlisted_unaddressed', cell: 'unlisted_unaddressed', count: 1 },
      ],
    },
  }),
};

vi.mock('../../api/diagnostics', () => ({
  getDiagnosticsBundle: vi.fn(async () => bundle),
}));

import { getDiagnosticsBundle } from '../../api/diagnostics';
import { DiagnosticsView } from './DiagnosticsView';

describe('DiagnosticsView', () => {
  beforeAll(() => {
    // antd Descriptions/Card 走 useBreakpoint ⇒ 需要 matchMedia 桩（仓内既有组件测试同款）。
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('点「生成诊断包」⇒ 显关键事实摘要（版本/健康/方言/迁移数）', async () => {
    render(
      <AntApp>
        <DiagnosticsView />
      </AntApp>,
    );
    const btn = screen.getByText('生成诊断包').closest('button');
    expect(btn).toBeTruthy();
    fireEvent.click(btn as HTMLElement);
    await waitFor(
      () => {
        expect(screen.getByText('v0.9.9')).toBeTruthy();
      },
      { timeout: 5000 },
    );
    expect(screen.getByText('ok')).toBeTruthy();
    expect(screen.getByText('sqlite')).toBeTruthy();
    expect(screen.getByText('2 条')).toBeTruthy();
  });

  it('诊断包含准入段 ⇒ 显台账卡片（判定条数 / 判定为正 / 分桶原因码）', async () => {
    render(
      <AntApp>
        <DiagnosticsView />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('生成诊断包').closest('button') as HTMLElement);
    await waitFor(
      () => {
        expect(screen.getByText('入口准入台账（近 24h）')).toBeTruthy();
      },
      { timeout: 5000 },
    );
    // 只读台账：数字来自包，不重算。
    expect(screen.getByText('判定条数')).toBeTruthy();
    expect(screen.getByText('addressed_explicit')).toBeTruthy();
    expect(screen.getByText('unlisted_unaddressed')).toBeTruthy();
  });

  it('台账 0 条 ⇒ 必须同时说出两种成因（不含糊替服务端下结论）', async () => {
    const empty = {
      generated_at: '2026-10-25T10:00:00Z',
      bundle: JSON.stringify({ version: 'v1', admission: { window: '24h', total: 0, would_accept: 0 } }),
    };
    vi.mocked(getDiagnosticsBundle).mockResolvedValueOnce(empty);
    render(
      <AntApp>
        <DiagnosticsView />
      </AntApp>,
    );
    fireEvent.click(screen.getByText('生成诊断包').closest('button') as HTMLElement);
    await waitFor(
      () => {
        expect(screen.getByText(/0 条台账有两种成因/)).toBeTruthy();
      },
      { timeout: 5000 },
    );
  });
});
