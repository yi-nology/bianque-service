// SkillsView 表格布局契约（批次四百零八）。
//
// 缺陷本体：技能名列既无 width 也无 ellipsis，而同表「描述」列设了 ellipsis ⇒
// rc-table 整表切 table-layout:fixed（rc-table/lib/Table.js:467-472）⇒ 无宽度列在
// 窄容器里被分到 0 宽；技能名无任何裁剪 ⇒ 长名冲出单元格、压在描述文字上
// （实弹：窄容器 14/14 行重叠、最大 389px）。
//
// jsdom 没有布局引擎，量不了像素 ⇒ 这里钉「让缺陷不复发的前提」：
//   ① 长名渲染在省略号容器里（裁剪盒存在）；
//   ② 除有意留弹性的「描述」列外，每列都有显式宽度（否则窄容器下塌成 0 宽）；
//   ③ 表格有宽度下限 scroll.x（窄屏横向滚动，而不是塌列）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { SkillsView } from './SkillsView';
import type { SkillView } from '../../types/api';

const LONG_NAME = 'alicloud-database-通过OpenAPI/SDK血缘分析';
const SHORT_NAME = 'a6-plugin-skywalk';

const skill = (name: string, description: string): SkillView => ({
  name,
  description,
  mode: 'on_demand',
  source: 'oo-devops',
  used_by: [],
  version: '1.1.0',
  maturity: 'experimental',
  requires_mcp: [],
  deprecated: { replaced_by: '', remove_after: '' },
  provides: [],
});

vi.mock('../../api/inventory', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/inventory')>();
  return {
    ...actual,
    listSkills: vi.fn(async () => ({
      skills: [skill(LONG_NAME, '通过 OpenAPI/SDK 血缘分析'), skill(SHORT_NAME, '短描述')],
    })),
  };
});

afterEach(() => {
  cleanup();
});

// antd 的响应式观察器在 jsdom 下需要 matchMedia（仓内组件测试通用前置，见 ExpertCard.test.tsx）。
beforeAll(() => {
  window.matchMedia = ((q: string) => ({
    matches: false,
    media: q,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
});

function renderView() {
  return render(
    <AntApp>
      <SkillsView />
    </AntApp>,
  );
}

describe('SkillsView 表格布局契约（批次四百零八）', () => {
  it('长技能名渲染在省略号容器里（裁剪盒存在 ⇒ 不会冲出单元格压邻列）', async () => {
    renderView();
    await screen.findByText(new RegExp(SHORT_NAME));
    await waitFor(() => {
      const ells = Array.from(document.querySelectorAll('.ant-typography-ellipsis'));
      expect(ells.length).toBeGreaterThan(0);
      // 长名所在的那个单元格必须带省略号容器（短名本来就不超宽，不作数）
      expect(ells.some((e) => (e.textContent ?? '').includes(LONG_NAME))).toBe(true);
    });
  });

  it('除「描述」列外每列都有显式宽度（无宽度列在窄容器里会被分到 0 宽）', async () => {
    renderView();
    await screen.findByText(new RegExp(SHORT_NAME));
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
      expect(widthless).toEqual(['描述']);
    });
  });

  it('表格有宽度下限 scroll.x（窄屏横向滚动，而不是把列压成 0 宽）', async () => {
    renderView();
    await screen.findByText(new RegExp(SHORT_NAME));
    await waitFor(() => {
      const table = document.querySelector('.ant-table table') as HTMLElement | null;
      expect(table).toBeTruthy();
      expect(table?.style.width).toMatch(/px$/);
    });
  });
});
