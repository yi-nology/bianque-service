// MemoryView 组件测试（jsdom）：mock API 层，验证锚点聚合卡、锚点筛选重查与
// 状态化操作按钮（确认/驳回/作废）的渲染语义。弹层点击交互不在 jsdom 断言
// （antd Popconfirm 门户在 jsdom 不展开；真实交互由 e2e 真浏览器覆盖），
// 作废/裁决的服务端语义由 internal/service 单测覆盖。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { MemoryView, parseSubjectDeepLink } from './MemoryView';

vi.mock('../../api/memory', () => ({
  listMemoryAtoms: vi.fn(async () => ({ items: atomsFixture, total: atomsFixture.length })),
  listMemorySubjects: vi.fn(async () => ({ items: subjectsFixture })),
  createMemoryAtom: vi.fn(),
  deprecateMemoryAtom: vi.fn(async () => undefined),
  resolveMemoryAtom: vi.fn(async () => undefined),
  getSubjectPage: vi.fn(async (_kind: string, subject: string) => ({
    subject_kind: 'host',
    subject,
    content: '## 概况\n\n（测试画像）该主机病史一切如常。',
    user_notes: '',
    mock: false,
    dirty: false,
    generated_at: '2026-10-08T10:00:00+08:00',
  })),
  generateSubjectPage: vi.fn(),
  saveSubjectNotes: vi.fn(async () => undefined),
}));

import { listMemoryAtoms, getSubjectPage } from '../../api/memory';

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

// 深链解析纯函数（批次二百二十一）：会话页 SessionHeader「画像」入口的落地形态。
describe('parseSubjectDeepLink', () => {
  it('直访形态：host/cluster 与含冒号 subject（IPv6）', () => {
    expect(parseSubjectDeepLink('#/memory?subject=host:node-1')).toEqual({ subject_kind: 'host', subject: 'node-1' });
    expect(parseSubjectDeepLink('#/memory?subject=cluster:prod-k8s')).toEqual({ subject_kind: 'cluster', subject: 'prod-k8s' });
    expect(parseSubjectDeepLink('#/memory?subject=host:fd00%3A%3A1')).toEqual({ subject_kind: 'host', subject: 'fd00::1' });
  });
  it('翻译后落地形态（assetNav 把 memory 翻译为 settings?tab=memory，subject 透传）', () => {
    expect(parseSubjectDeepLink('#/settings?tab=memory&subject=host:node-1')).toEqual({ subject_kind: 'host', subject: 'node-1' });
    expect(parseSubjectDeepLink('#/settings?tab=memory&subject=cluster:c1')).toEqual({ subject_kind: 'cluster', subject: 'c1' });
  });
  it('非法形态返回 null：非画像页/无参数/kind 非法/空 subject', () => {
    expect(parseSubjectDeepLink('#/sessions')).toBeNull();
    expect(parseSubjectDeepLink('#/memory')).toBeNull();
    expect(parseSubjectDeepLink('#/settings?tab=memory')).toBeNull(); // 无 subject 不开抽屉
    expect(parseSubjectDeepLink('#/memory?subject=global:x')).toBeNull(); // global 无画像语义（与后端校验一致）
    expect(parseSubjectDeepLink('#/memory?subject=host:')).toBeNull();
    expect(parseSubjectDeepLink('#/memory?other=1')).toBeNull();
  });
});

// 深链消费（组件级）：挂载带深链 hash 直接开画像抽屉并抹 query。
describe('MemoryView 深链', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => {
    cleanup();
    window.location.hash = '';
  });

  it('#/memory?subject=host:node-1 自动开抽屉、抹 subject、补拉聚合卡数', async () => {
    const mockGetPage = vi.mocked(getSubjectPage);
    window.location.hash = '#/memory?subject=host:node-1';
    render(
      <AntApp>
        <MemoryView />
      </AntApp>,
    );
    expect(await screen.findByText('患者画像')).toBeTruthy(); // 抽屉标题
    expect(mockGetPage).toHaveBeenCalledWith('host', 'node-1');
    // assetNav 翻译层把 memory 归一为 settings?tab 形态（测试环境模块加载即注册），
    // 消费后 subject 参数被抹、tab 保留
    await waitFor(() => expect(window.location.hash).toBe('#/settings?tab=memory'));
    // 卡数补拉后头部元信息带真实生效数（subjectsFixture node-1 active=2）
    await screen.findByText(/2 条生效事实卡/);
    expect(window.location.hash).not.toContain('subject=');
  });

  it('非法深链不开抽屉', async () => {
    window.location.hash = '#/memory?subject=global:x';
    render(
      <AntApp>
        <MemoryView />
      </AntApp>,
    );
    await screen.findByText('补录事实'); // 页面正常渲染
    expect(screen.queryByText('患者画像')).toBeNull(); // 无抽屉
    // 不消费则不抹参：翻译后形态原样保留（subject 仍在，无抽屉）
    expect(window.location.hash).toContain('subject=');
  });
});
