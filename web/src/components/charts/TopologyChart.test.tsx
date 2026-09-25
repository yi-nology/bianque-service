// TopologyChart 组件冒烟（jsdom）：分组列排/箭头边/状态高亮/无 NaN 坐标。
// 纯 SVG 组件无 antd 依赖，不需要 matchMedia 桩。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/react';
import { TopologyChart } from './TopologyChart';
import type { ChartSpecVM } from '../../types/domain';

const spec: Extract<ChartSpecVM, { kind: 'topo' }> = {
  kind: 'topo',
  title: '服务部署拓扑',
  nodes: [
    { id: 'lb', label: 'Nginx', status: 'ok', group: '接入层' },
    { id: 'app', label: 'app-01', status: 'down', group: '应用层' },
    { id: 'db', label: 'MySQL', group: '数据层' },
    { id: 'lonely', label: '孤儿节点' }, // 未分组：归「未分组」列
  ],
  edges: [
    { from: 'lb', to: 'app' },
    { from: 'app', to: 'db', label: '3306', status: 'down' },
  ],
};

afterEach(() => cleanup());

describe('TopologyChart', () => {
  it('渲染节点矩形与标签、组标题、未分组归列', () => {
    const { container } = render(<TopologyChart spec={spec} />);
    const svg = container.querySelector('svg');
    expect(svg).toBeTruthy();
    // 4 节点=4 矩形；text = 节点标签 4 + 组标题 4（接入层/应用层/数据层/未分组）+ 边标签 1（3306）
    expect(container.querySelectorAll('rect')).toHaveLength(4);
    expect(container.querySelectorAll('text')).toHaveLength(9);
    expect(svg?.textContent).toContain('接入层');
    expect(svg?.textContent).toContain('未分组');
    expect(svg?.textContent).toContain('app-01');
  });

  it('每条边一条贝塞尔路径 + 一个箭头三角；带标签边渲染边标签', () => {
    const { container } = render(<TopologyChart spec={spec} />);
    const paths = [...container.querySelectorAll('path')].filter((p) => p.getAttribute('d')?.includes('C'));
    const polygons = container.querySelectorAll('polygon');
    expect(paths).toHaveLength(2);
    expect(polygons).toHaveLength(2);
    expect(svgText(container)).toContain('3306');
  });

  it('warn/down 节点状态描边高亮，未知态用次级色', () => {
    const { container } = render(<TopologyChart spec={spec} />);
    const rects = [...container.querySelectorAll('rect')];
    const app = rects.find((r) => r.getAttribute('stroke') === '#ff7a45');
    const db = rects.find((r) => r.getAttribute('stroke') === 'var(--border)');
    expect(app).toBeTruthy();
    expect(db).toBeTruthy();
  });

  it('无 group 时省去组标题行；坐标不出现 NaN', () => {
    const bare = { ...spec, nodes: spec.nodes.map((n) => ({ ...n, group: undefined })), edges: spec.edges };
    const { container } = render(<TopologyChart spec={bare} />);
    expect(svgText(container)).not.toContain('未分组');
    expect(container.innerHTML).not.toContain('NaN');
  });
});

function svgText(container: HTMLElement): string {
  return container.querySelector('svg')?.textContent ?? '';
}

describe('TopologyChart hover 邻接高亮（报告内图表体验批次）', () => {
  it('悬停节点：邻接边强调、无关节点淡出；移出恢复', () => {
    const { container } = render(<TopologyChart spec={spec} />);
    const groups = [...container.querySelectorAll('svg > g')].filter(
      (g) => g.querySelector('rect') && g.querySelector('circle'),
    );
    expect(groups).toHaveLength(4);
    const appGroup = groups.find((g) => g.querySelector('text')?.textContent === 'app-01');
    expect(appGroup).toBeTruthy();
    // hover app-01：两条边都邻接 app → 全强调（无 0.12 淡出）；无关节点（Nginx/MySQL 相对
    // app 而言 Nginx/MySQL 都是邻接——改断言孤儿节点淡出）
    fireEvent.mouseEnter(appGroup!);
    await0();
    const paths = [...container.querySelectorAll('path')].filter((p) => p.getAttribute('d')?.includes('C'));
    expect(paths.every((p) => p.getAttribute('stroke-opacity') === '0.95')).toBe(true);
    // 孤儿节点（无边连接）淡出
    const lonely = groups.find((g) => g.querySelector('text')?.textContent === '孤儿节点');
    expect(lonely?.getAttribute('style')).toContain('opacity: 0.3');
    // 移出恢复
    fireEvent.mouseLeave(appGroup!);
    await0();
    expect(
      [...container.querySelectorAll('path')].filter((p) => p.getAttribute('d')?.includes('C')).every(
        (p) => p.getAttribute('stroke-opacity') !== '0.12',
      ),
    ).toBe(true);
  });
});

function await0() { /* React 18 act 内同步 setState——无需等待 */ }
