// ResourceGraphCard 组件测试（jsdom，批次四百四十八）：被诊断资源图谱卡的三个关键行为——
// ① 有数据 ⇒ 机器/集群与专家同图可见（拓扑渲染）+ 大盘事实（资源数/诊断组合数）；
// ② 无数据 ⇒ 显「暂无被诊断资源」而不是空图（**「没诊断过」与「图挂了」必须可区分**）；
// ③ 取数失败 ⇒ 显错误文案。
// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

// ⚠️ `vi.mock` 的工厂被**提升**到文件顶部 ⇒ 工厂里不能引用顶层 const（TDZ：
// "Cannot access 'getResourceGraph' before initialization"）⇒ 用 `vi.hoisted` 把
// mock 与夹具一起提到提升之前。
//
// ⚠️ mock 的签名要与被 mock 的导出**同型**（否则 `pnpm build` 的 tsc 报 TS2556
// 展开参数类型不匹配——`npx tsc -p tsconfig.json` 不含测试文件，**抓不到**这处）。
const { graph, getResourceGraph } = vi.hoisted(() => {
  const g = {
    nodes: [
      { id: 'host:web-01', kind: 'host', label: 'web-01', sessions: 3, failed: 1, last_at: '' },
      { id: 'cluster:k8s-a', kind: 'cluster', label: 'k8s-a', sessions: 1, failed: 0, last_at: '' },
      { id: 'agent:specialists/io-analysis', kind: 'agent', label: 'io-analysis', sessions: 3, failed: 0, last_at: '' },
    ],
    edges: [
      { from: 'host:web-01', to: 'agent:specialists/io-analysis', sessions: 3, failed: 1 },
      { from: 'cluster:k8s-a', to: 'agent:specialists/io-analysis', sessions: 1, failed: 0 },
    ],
    window_days: 7,
    resources: 2,
    sessions: 4,
    truncated: false,
  };
  return { graph: g, getResourceGraph: vi.fn(async (_days?: number) => g) };
});

vi.mock('../../api/resourceGraph', () => ({ getResourceGraph }));

import { ResourceGraphCard } from './ResourceGraphCard';

describe('ResourceGraphCard', () => {
  afterEach(() => {
    cleanup();
    vi.mocked(getResourceGraph).mockClear();
  });

  it('有数据 ⇒ 机器/集群与专家同图可见 + 大盘事实在位', async () => {
    render(<ResourceGraphCard days={7} />);
    await waitFor(() => {
      expect(screen.getByText('web-01')).toBeTruthy();
    });
    // 集群节点与专家节点同图。
    expect(screen.getByText('k8s-a')).toBeTruthy();
    expect(screen.getByText('io-analysis')).toBeTruthy();
    // 大盘事实：资源数 2 / 诊断组合 4。
    expect(screen.getByText('2')).toBeTruthy();
    expect(screen.getByText('4')).toBeTruthy();
    // 窗口标注。
    expect(screen.getByText(/近 7 天/)).toBeTruthy();
  });

  it('无数据 ⇒ 显「暂无被诊断资源」（不是空图）', async () => {
    vi.mocked(getResourceGraph).mockResolvedValueOnce({
      nodes: [],
      edges: [],
      window_days: 7,
      resources: 0,
      sessions: 0,
      truncated: false,
    } as never);
    render(<ResourceGraphCard days={7} />);
    await waitFor(() => {
      expect(screen.getByText(/暂无被诊断资源/)).toBeTruthy();
    });
  });

  it('取数失败 ⇒ 显错误文案（不静默）', async () => {
    vi.mocked(getResourceGraph).mockRejectedValueOnce(new Error('boom'));
    render(<ResourceGraphCard days={7} />);
    await waitFor(() => {
      // ⚠️ errMsg 优先透出**服务端原文**（"boom"），兜底文案只在无原文时用 ⇒
      // 断言按「有原文」写（这才是运维实际看到的）。
      expect(screen.getByText(/boom|被诊断资源图谱加载失败/)).toBeTruthy();
    });
  });
});
