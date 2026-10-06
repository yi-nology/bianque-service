// MemoryView 组件测试（jsdom）：mock API 层，验证锚点聚合卡、锚点筛选重查与
// 状态化操作按钮（确认/驳回/作废）的渲染语义。弹层点击交互不在 jsdom 断言
// （antd Popconfirm 门户在 jsdom 不展开；真实交互由 e2e 真浏览器覆盖），
// 作废/裁决的服务端语义由 internal/service 单测覆盖。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { MemoryView } from './MemoryView';

vi.mock('../../api/memory', () => ({
  listMemoryAtoms: vi.fn(async () => ({ items: atomsFixture, total: atomsFixture.length })),
  listMemorySubjects: vi.fn(async () => ({ items: subjectsFixture })),
  createMemoryAtom: vi.fn(),
  deprecateMemoryAtom: vi.fn(async () => undefined),
  resolveMemoryAtom: vi.fn(async () => undefined),
}));

import { listMemoryAtoms } from '../../api/memory';

const mockListAtoms = vi.mocked(listMemoryAtoms);
import type { MemoryAtomView, MemorySubjectView } from '../../api/memory';

const subjectsFixture: MemorySubjectView[] = [
  { subject_kind: 'host', subject: 'node-1', active: 2, needs_review: 1, total: 3, updated_at: '2026-09-30T00:00:00+08:00' },
  { subject_kind: 'cluster', subject: 'prod-k8s', active: 1, needs_review: 0, total: 1, updated_at: '2026-09-29T00:00:00+08:00' },
];

const atomsFixture: MemoryAtomView[] = [
  {
    id: 1, subject_kind: 'host', subject: 'node-1',
    assertion: '该主机 /dev/sdb 已于 2026-09-28 更换为 NVMe 盘',
    quote: '已更换 sdb', kind: 'decision', importance: 'high', status: 'active',
    source_case_id: 'C-1024', source_session_id: 's1', created_by: 'distill',
    hits: 3, created_at: '2026-09-28T10:00:00+08:00', updated_at: '2026-09-29T10:00:00+08:00',
    superseded_by: 0, team_id: '',
  },
  {
    id: 2, subject_kind: 'host', subject: 'node-1',
    assertion: '该主机内核参数 vm.swappiness 已调回 60',
    quote: '', kind: 'fact', importance: 'high', status: 'needs_review',
    source_case_id: 'C-1025', source_session_id: 's2', created_by: 'distill',
    hits: 0, created_at: '2026-09-30T10:00:00+08:00', updated_at: '2026-09-30T10:00:00+08:00',
    superseded_by: 0, team_id: '',
  },
];

function renderView() {
  return render(
    <AntApp>
      <MemoryView />
    </AntApp>,
  );
}

describe('MemoryView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('锚点聚合卡 + 事实表渲染（断言/类别/状态标签/溯源）', async () => {
    renderView();
    expect((await screen.findAllByText('node-1')).length).toBeGreaterThanOrEqual(2); // 聚合卡+表行
    expect(screen.getByText('prod-k8s')).toBeTruthy();
    expect(screen.getByText('生效 2 · 待裁决 1 · 共 3')).toBeTruthy();
    expect(screen.getByText('该主机 /dev/sdb 已于 2026-09-28 更换为 NVMe 盘')).toBeTruthy();
    expect(screen.getAllByText('待裁决').length).toBeGreaterThanOrEqual(1); // Tab+行标签
    expect(screen.getByText('蒸馏 · C-1024')).toBeTruthy();
    expect(screen.getByText('补录事实')).toBeTruthy();
  });

  it('操作按钮按状态渲染：待裁决行有确认/驳回，生效与待裁决行有作废', async () => {
    renderView();
    await screen.findByText('该主机内核参数 vm.swappiness 已调回 60');
    expect(screen.getAllByText(/确\s*认/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText(/驳\s*回/).length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText(/作\s*废/).length).toBeGreaterThanOrEqual(2); // 两行各一
  });

  it('锚点卡点击设置筛选并带参重查；关掉筛选 Tag 恢复全量', async () => {
    renderView();
    await screen.findByText('prod-k8s');
    fireEvent.click(screen.getByText('prod-k8s'));
    await waitFor(() =>
      expect(mockListAtoms).toHaveBeenLastCalledWith(
        expect.objectContaining({ subject_kind: 'cluster', subject: 'prod-k8s' }),
      ),
    );
    expect(screen.getByText(/已按锚点筛选/)).toBeTruthy();
    fireEvent.click(document.querySelector('.ant-tag-close-icon')!);
    await waitFor(() => {
      const calls = mockListAtoms.mock.calls as unknown as Array<[Record<string, unknown>]>;
      const last = calls[calls.length - 1]?.[0];
      expect(last?.subject).toBeUndefined();
      expect(last?.subject_kind).toBeUndefined();
    });
  });
});
