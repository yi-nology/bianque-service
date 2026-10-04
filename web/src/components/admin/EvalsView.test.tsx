// EvalsView 组件测试（jsdom）：案例集/运行矩阵双表渲染 + 进度与 footer 计数
// （2026-10-04 装载骨架收敛批重写后的回归门——此前该页零测试保护）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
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
    ]),
  };
});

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
});
