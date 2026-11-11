// EvalsView 组件测试（jsdom）：案例集/运行矩阵双表渲染 + 进度与 footer 计数
// （2026-10-04 装载骨架收敛批重写后的回归门——此前该页零测试保护）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/evals', async (orig) => {
  const actual = await orig<typeof import('../../api/evals')>();
  return {
    ...actual,
    listEvalSets: vi.fn(async () => [
      { id: 1, name: 'golden 集', case_count: 19, created_by: 'admin', created_at: '2026-10-04T10:00:00Z' },
    ]),
    listEvalRuns: vi.fn(async () => [
      {
        id: 7, set_id: 1, set_name: 'golden 集', status: 'succeeded', total: 19, done: 19,
        route_hits: 17, note: '回归', created_at: '2026-10-04T10:00:00Z', updated_at: '2026-10-04T10:05:00Z',
      },
      // 在途运行（批次五百五十六 B）：只有 running 的运行才出现「停止」按钮。
      {
        id: 8, set_id: 1, set_name: 'golden 集', status: 'running', total: 19, done: 3,
        route_hits: 2, note: '在途', created_by: 'admin', created_at: '2026-10-04T11:00:00Z', updated_at: '2026-10-04T11:01:00Z',
      },
    ]),
    cancelEvalRun: vi.fn(async () => undefined),
  };
});

import { cancelEvalRun } from '../../api/evals';
import { EvalsView } from './EvalsView';

describe('EvalsView', () => {
  // antd Table 的 useBreakpoint 依赖 matchMedia，jsdom 缺省无（SettingsView 测试同款垫片）。
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('案例集与运行矩阵渲染（名称/进度/footer 计数）', async () => {
    render(<AntApp><EvalsView /></AntApp>);
    // set_name 与案例集名称同文 → findAllByText 容多匹配
    expect((await screen.findAllByText('golden 集')).length).toBeGreaterThanOrEqual(1);
    expect(await screen.findByText('19/19')).toBeTruthy(); // 进度列 done/total
    expect(screen.getByText('共 1 个案例集')).toBeTruthy(); // footer 计数
    expect(screen.getByText('导入案例集（TSV）')).toBeTruthy(); // 操作入口在位
  });

  it('在途运行出现「停止」入口，确认后调用取消端点（批次五百五十六 B）', async () => {
    vi.mocked(cancelEvalRun).mockClear();
    render(<AntApp><EvalsView /></AntApp>);

    // 只有 running 的运行有「停止」按钮（succeeded 的那行没有）。
    // ⚠️ antd 会在两字按钮里插空格（「停 止」）⇒ 用正则匹配，别写死整句。
    const stopBtn = await screen.findByRole('button', { name: /停\s*止/ });
    expect(stopBtn).toBeTruthy();
    expect(screen.getAllByRole('button', { name: /停\s*止/ }).length).toBe(1);

    fireEvent.click(stopBtn);

    // 二次确认：措辞必须体现后端语义（当前案例跑完即停），不能写「立即终止」。
    // ⚠️ 断言写法：antd 确认框标题被拆成多个文本节点 ⇒ 用容器 textContent 匹配。
    const confirmBox = await waitFor(() => {
      const el = document.querySelector('.ant-modal-confirm');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(confirmBox.textContent ?? '').toContain('当前案例跑完即停');
    expect(confirmBox.textContent ?? '').not.toContain('立即终止');

    // 点确认 → 调后端取消端点，参数是运行 id。
    const okBtn = confirmBox.querySelector('.ant-btn-primary') as HTMLElement;
    expect(okBtn).toBeTruthy();
    fireEvent.click(okBtn);

    await waitFor(() => expect(vi.mocked(cancelEvalRun)).toHaveBeenCalledWith(8));
    expect(vi.mocked(cancelEvalRun)).toHaveBeenCalledTimes(1);
  });
});
