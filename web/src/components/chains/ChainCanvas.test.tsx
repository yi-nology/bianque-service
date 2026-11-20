// 画布框选（Shift+拖拽多选）测试：整块落在框内才算选中；端点胶囊不算。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/react';
import { ChainCanvas, nodeAtPoint } from './ChainCanvas';
import type { DagNodeVM } from '../../utils/chainGraph';
import type { ChainSpecVM } from '../../utils/chainGraph';

afterEach(cleanup);

// 单节点图：节点 n1 在图坐标 (24,114)-(232,178)；画布初始变换 x=40,y=24,k=1。
const spec: ChainSpecVM = {
  slug: 'workflow/custom/x',
  name: 'x',
  description: '',
  version: 3,
  nodes: [{ id: 'n1', type: 'agent', agent: 'specialists/io', instruction: 'x' }],
  edges: [],
  steps: [],
};

// 图坐标 → 屏幕坐标 = 图 + (40,24)（画布初始变换 x=40,y=24,k=1）
const graphToScreen = (x: number, y: number): { x: number; y: number } => ({ x: x + 40, y: y + 24 });

function boxSelect(from: { x: number; y: number }, to: { x: number; y: number }): string[] {
  const onBoxSelect = vi.fn();
  const { container } = render(<ChainCanvas spec={spec} onBoxSelect={onBoxSelect} />);
  const canvas = container.querySelector('.dag-canvas') as HTMLElement;
  fireEvent.mouseDown(canvas, { clientX: from.x, clientY: from.y, shiftKey: true });
  fireEvent.mouseUp(window, { clientX: to.x, clientY: to.y, shiftKey: true });
  return onBoxSelect.mock.calls[0]?.[0] ?? [];
}

describe('画布框选（Shift+拖拽）', () => {
  it('整块落在框内的节点被选中', () => {
    // 图坐标框 (-30,-14)→(240,186) ⇒ 覆盖 n1 全块
    const ids = boxSelect(graphToScreen(-30, -14), graphToScreen(240, 186));
    expect(ids).toEqual(['n1']);
  });

  it('只盖住一半的节点不算选中（框选要整块在框内）', () => {
    // 框的上边界切在节点中间
    const ids = boxSelect(graphToScreen(-30, -14), graphToScreen(240, 100));
    expect(ids).toEqual([]);
  });

  it('端点胶囊（触发输入/链终）不参与框选', () => {
    const ids = boxSelect(graphToScreen(-2000, -2000), graphToScreen(2000, 2000));
    expect(ids).toEqual(['n1']);
  });
});

// 拖拽连线（批620）：节点底部手柄 mousedown 起拖，松手命中节点=目标、空白=null。
describe('拖拽连线（批620）', () => {
  it('nodeAtPoint：命中可编辑节点；端点胶囊不参与；空白 null', () => {
    const nodes = [
      { id: 'a', kind: 'agent', x: 0, y: 0, w: 100, h: 40 },
      { id: 's', kind: 'start', x: 0, y: 0, w: 10, h: 10 },
      { id: 'e', kind: 'end', x: 0, y: 0, w: 10, h: 10 },
    ] as unknown as DagNodeVM[];
    expect(nodeAtPoint(nodes, { x: 50, y: 20 })).toBe('a');
    expect(nodeAtPoint(nodes, { x: 5, y: 5 })).toBe('a'); // 同区有 agent ⇒ 先命中 a，端点不参与
    expect(nodeAtPoint(nodes, { x: 500, y: 500 })).toBeNull();
  });

  it('手柄起拖 → 松手在节点上回调目标 id；松手空白回调 null', () => {
    const onStart = vi.fn();
    const onEnd = vi.fn();
    const { container } = render(
      <ChainCanvas spec={spec} connectable onConnectDragStart={onStart} onConnectDragEnd={onEnd} />,
    );
    const port = container.querySelector('[aria-label="从 n1 拖拽连线"]') as HTMLElement;
    expect(port).toBeTruthy();
    fireEvent.mouseDown(port);
    expect(onStart).toHaveBeenCalledWith('n1');
    // 节点中心（图坐标 128,146 ⇒ 屏幕 168,170）
    fireEvent.mouseMove(window, { clientX: 168, clientY: 170 });
    fireEvent.mouseUp(window, { clientX: 168, clientY: 170 });
    expect(onEnd).toHaveBeenLastCalledWith('n1');
    // 空白处松手
    fireEvent.mouseDown(port);
    fireEvent.mouseUp(window, { clientX: 4000, clientY: 4000 });
    expect(onEnd).toHaveBeenLastCalledWith(null);
  });

  it('非编辑态不渲染手柄', () => {
    const { container } = render(<ChainCanvas spec={spec} />);
    expect(container.querySelector('[aria-label="从 n1 拖拽连线"]')).toBeNull();
  });
});
