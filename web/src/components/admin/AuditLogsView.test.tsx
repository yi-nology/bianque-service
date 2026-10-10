// AuditLogsView 组件测试（jsdom，批次二百七十一）：列表渲染 + 链校验按钮流
//（成功档 Alert 文案含 checked 计数与创世锚语义）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/audit', async (orig) => {
  const actual = await orig<typeof import('../../api/audit')>();
  return {
    ...actual,
    listAuditLogs: vi.fn(async () => ({
      items: [
        {
          id: 2, ts: '2026-10-10T09:00:00Z', actor: 'admin', role: '', action: 'team.create',
          resource_type: 'team', resource_id: 't1', ip: '10.0.0.1',
          detail: '{"name":"平台组"}', prev_hash: '00'.repeat(32), hash: 'aa'.repeat(32),
        },
        {
          id: 1, ts: '2026-10-10T08:00:00Z', actor: 'alice', role: '', action: 'auth.login',
          resource_type: 'user', resource_id: 'alice', ip: '',
          detail: '{}', prev_hash: '00'.repeat(32), hash: 'bb'.repeat(32),
        },
      ],
    })),
    verifyAuditLog: vi.fn(async () => ({
      ok: true, checked: 2, first_broken_id: 0, reason: '', genesis_anchored: true,
    })),
  };
});

import { AuditLogsView } from './AuditLogsView';

describe('AuditLogsView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('审计行渲染（动作/操作者/资源归因）', async () => {
    render(<AntApp><AuditLogsView /></AntApp>);
    expect(await screen.findByText('team.create')).toBeTruthy();
    expect(screen.getByText('auth.login')).toBeTruthy();
    expect(screen.getByText('team:t1')).toBeTruthy(); // 资源 type:id 拼接
    expect(screen.getByText('链校验')).toBeTruthy(); // 防篡改入口在位
  });

  it('链校验按钮 → 完整证明 Alert（checked 计数+创世锚语义）', async () => {
    render(<AntApp><AuditLogsView /></AntApp>);
    fireEvent.click(await screen.findByText('链校验'));
    expect(await screen.findByText(/链完整：2 行全数通过/)).toBeTruthy();
    expect(screen.getByText(/含创世锚，完整证明/)).toBeTruthy();
  });
});
