// 画布框选（Shift+拖拽多选）测试：整块落在框内才算选中；端点胶囊不算。
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/react';
import { ChainCanvas } from './ChainCanvas';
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
