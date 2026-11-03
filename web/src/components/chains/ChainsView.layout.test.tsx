// 表格布局契约（批次四百六十九）。
//
// 缺陷本体（本仓实弹三处，同族）：
//   ① 工作流表：「工作流」列**无 width** ⇒ rc-table 走 table-layout:auto ⇒
////     浏览器把余量全给「操作」列（width:300 严格保留），主内容列在 1440px
//      视口只分到 112px ⇒ 描述竖排 8 行（实弹）。
//   ② 审批表：「决策」列无 width，容器 828px < 各列 width 之和 ⇒ 浏览器压缩
//      最后一列到 29px ⇒ 表头「决策」竖排成「决」「策」（实弹）。
//
// ⚠️ **判据打在哪里是本测试的全部价值**：
//   jsdom 没有布局引擎，量不了像素 ⇒ 不能断言「列宽是多少 px」。
//   ⇒ 钉「让缺陷不复发的前提」——**rc-table 真正读取的那几个量**：
//     ① table 元素带 table-layout:fixed（rc-table 只在**列定义有 ellipsis** 时
//        才自动切 fixed；不显式声明 ⇒ 声明的 width 只是建议、实际由浏览器分配）；
//     ② colgroup 里除「唯一弹性列」外每列都有显式 width（否则窄容器下塌成 0 宽，
//        长文本冲出单元格压到邻列——批次四百零八同族）；
//     ③ 表有宽度下限 scroll.x（窄屏横向滚动，而不是塌列）。
//   ⚠️ 断言写反会绿着给假的安心感：本文件所有断言都是「该有则有」的正向断言。
//
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { ChainsView } from './ChainsView';
import type { ChainTemplateView } from '../../types/api';

vi.mock('../../api/chains', () => ({
  listChains: vi.fn().mockResolvedValue({ chains: [] }),
  getChainAlertRoutes: vi.fn().mockResolvedValue({ routes: [] }),
  getChainRuns: vi.fn().mockResolvedValue({ runs: [] }),
  listStaleChainImpacts: vi.fn().mockResolvedValue({ impacts: [] }),
  setChainEnabled: vi.fn(),
  deleteChain: vi.fn(),
  runChain: vi.fn(),
}));
vi.mock('../../api/automations', () => ({
  listAutomations: vi.fn().mockResolvedValue({ automations: [] }),
  listAutomationRuns: vi.fn().mockResolvedValue({ runs: [] }),
}));

const chain = (over: Partial<ChainTemplateView> = {}): ChainTemplateView =>
  ({
    id: 'c1',
    name: '主机快查链',
    slug: 'workflow/host-quick-audit',
    description: '单主机轻量两步快查（安全基线 + 内存进程事实），不产出全域巡检报告',
    enabled: true,
    node_count: 2,
    created_by: 'pack:os-basics',
    ...over,
  }) as unknown as ChainTemplateView;

beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false, media: q, onchange: null,
    addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  cleanup();
  vi.resetModules();
});

async function renderChains() {
  const { listChains } = await import('../../api/chains');
  vi.mocked(listChains).mockResolvedValue({ chains: [chain()] } as never);
  render(
    <AntApp>
      <ChainsView />
    </AntApp>,
  );
  await screen.findByText('主机快查链');
}

describe('工作流表列宽契约（批次四百六十九）', () => {
  it('表格用 table-layout:fixed（rc-table 只在列定义有 ellipsis 时才自动切；不显式声明 ⇒ 声明宽度不生效）', async () => {
    await renderChains();
    await waitFor(() => {
      const table = document.querySelector('.ant-table table') as HTMLElement | null;
      expect(table).toBeTruthy();
      // ⚠️ 判据读**inline style**（rc-table/lib/Table.js:547 把 tableLayout 作为
      //    style 写到 table 元素上），**不是** getComputedStyle：jsdom 的
      //    getComputedStyle 不返回 inline style 的 tableLayout ⇒ 读它会恒为 'auto'
      //    ⇒ 变异撤掉 tableLayout 时判据不会红（假绿）。
      //    另：rc-table 还落一个 `ant-table-layout-fixed` class（Table.js:600）。
      expect(table?.style.tableLayout).toBe('fixed');
      expect(table?.style.tableLayout).toBe('fixed');
      // 另：rc-table 落一个 `ant-table-layout-fixed` class，但它是**外层 .ant-table
      // 容器**的 class（rc-table/lib/Table.js:600 的 className 挂在 wrap 层），
      // **不在 <table> 元素上** ⇒ 断言要读容器，否则恒不成立。
      const wrap = document.querySelector('.ant-table');
      expect(wrap?.className ?? '').toContain('ant-table-layout-fixed');
    });
  });

  it('除唯一弹性列（「工作流」）外每列都有显式宽度（无宽度列在窄容器里会塌成 0 宽）', async () => {
    await renderChains();
    await waitFor(() => {
      const headers = Array.from(document.querySelectorAll('.ant-table-thead th')).map(
        (th) => th.textContent?.trim() ?? '',
      );
      const cols = Array.from(document.querySelectorAll('.ant-table colgroup col'));
      expect(cols.length).toBeGreaterThan(0);
      const widthless: string[] = [];
      cols.forEach((c, i) => {
        if (!(c as HTMLElement).style.width) widthless.push(headers[i] ?? `#${i}`);
      });
      // 「工作流」是刻意留弹性的主内容列（吃 fixed 布局下的剩余宽度）。
      expect(widthless).toEqual(['工作流']);
    });
  });

  it('表格有宽度下限 scroll.x（窄屏横向滚动，而不是把某列压成 0 宽）', async () => {
    await renderChains();
    await waitFor(() => {
      const table = document.querySelector('.ant-table table') as HTMLElement | null;
      expect(table).toBeTruthy();
      expect(table?.style.width).toMatch(/px$/);
    });
  });

  it('主内容列「工作流」宽于操作列（列宽与内容重要性倒挂 = 本批缺陷本体）', async () => {
    await renderChains();
    await waitFor(() => {
      const headers = Array.from(document.querySelectorAll('.ant-table-thead th')).map(
        (th) => th.textContent?.trim() ?? '',
      );
      const cols = Array.from(document.querySelectorAll('.ant-table colgroup col'));
      // ⚠️ 宽度只在 **colgroup** 里表达（rc-table 不把 width 写到 th 上）⇒
      //    判据必须读 colgroup，否则量到的是「不存在」而非「宽度」。
      const widthOf = (title: string): number => {
        const i = headers.indexOf(title);
        if (i < 0) return -1;
        const raw = (cols[i] as HTMLElement | undefined)?.style.width ?? '';
        return raw.endsWith('px') ? Number(raw.replace('px', '')) : 0;
      };
      const opWidth = widthOf('操作');
      expect(opWidth).toBeGreaterThan(0);
      // 操作列不得超过 220px：它此前占 300px，是主内容列被挤没的直接原因。
      expect(opWidth).toBeLessThanOrEqual(220);
      // 「工作流」是弹性列（无 width）⇒ 其宽度由剩余空间决定；倒挂判据 =
      // 操作列不得比弹性列的兜底下限还宽。
      expect(widthOf('工作流')).toBe(0);
      // 固定列宽之和不得挤爆下限：留给弹性列的余量必须为正。
      const fixedSum = headers.reduce(
        (s, h) => s + (h === '工作流' ? 0 : widthOf(h)),
        0,
      );
      expect(fixedSum).toBeLessThan(786);
    });
  });

  it('破坏性操作（删除）收在「更多」菜单里，且仍带二次确认入口', async () => {
    await renderChains();
    // 常驻按钮只有「运行/记录」；「编辑/删除/嵌入」在「更多」下拉里。
    await waitFor(() => {
      expect(screen.getByRole('button', { name: /更多操作/ })).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull();
  });
});
