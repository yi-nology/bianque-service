// 血缘布局契约测试（批次三百二十三）：钉死两条 wire 契约坑——
// ① 边方向=BFS 遍历序（焦点换位即反向），语义方向必须按 relation+kind 归一；
// ② 无向邻接把同一边发两次，归一后必须去重。
// 另钉：三列 kind 布局、列内字典序、确定性（同输入同输出）、焦点标记、hot 边。
import { describe, expect, it } from 'vitest';
import { layoutLineage, semanticEdge, truncateLabel } from './lineageLayout';
import type { LineageView } from '../types/api';

const n = (kind: string, name: string) => ({ kind, name });

// 典型焦点=技能的 wire 形态：BFS 从技能出发，边方向全部反语义（skill 边 From=skill）。
const skillFocusView: LineageView = {
  focus: n('skill', 'log-analysis'),
  nodes: [n('skill', 'log-analysis'), n('expert', 'specialists/io-analysis'), n('server', 'sysprobe')],
  edges: [
    // BFS 序：焦点→邻居（方向反语义）
    { from: n('skill', 'log-analysis'), to: n('expert', 'specialists/io-analysis'), relation: 'skill' },
    { from: n('skill', 'log-analysis'), to: n('server', 'sysprobe'), relation: 'requires_mcp' },
    // 深度2 跨层再遇：同一 requires_mcp 边从专家侧再发一次（且 expert→server grants）
    { from: n('expert', 'specialists/io-analysis'), to: n('server', 'sysprobe'), relation: 'grants' },
  ],
};

describe('semanticEdge 方向归一（契约①）', () => {
  it('skill 边 wire 反向 → 归一为 expert→skill', () => {
    const se = semanticEdge({
      from: n('skill', 'log-analysis'),
      to: n('expert', 'specialists/io-analysis'),
      relation: 'skill',
    });
    expect(se.from).toEqual(n('expert', 'specialists/io-analysis'));
    expect(se.to).toEqual(n('skill', 'log-analysis'));
  });

  it('skill 边 wire 正向 → 保持不变（归一幂等）', () => {
    const se = semanticEdge({
      from: n('expert', 'e1'),
      to: n('skill', 's1'),
      relation: 'skill',
    });
    expect(se.from).toEqual(n('expert', 'e1'));
    expect(se.to).toEqual(n('skill', 's1'));
  });

  it('grants 边恒 expert→server；requires_mcp 边恒 skill→server', () => {
    const g = semanticEdge({ from: n('server', 'm1'), to: n('expert', 'e1'), relation: 'grants' });
    expect(g.from).toEqual(n('expert', 'e1'));
    expect(g.to).toEqual(n('server', 'm1'));
    const r = semanticEdge({ from: n('server', 'm1'), to: n('skill', 's1'), relation: 'requires_mcp' });
    expect(r.from).toEqual(n('skill', 's1'));
    expect(r.to).toEqual(n('server', 'm1'));
  });

  it('未知 relation 按 wire 原样透传（不猜方向）', () => {
    const se = semanticEdge({ from: n('skill', 's1'), to: n('expert', 'e1'), relation: 'mystery' });
    expect(se.from).toEqual(n('skill', 's1'));
    expect(se.relation).toBe('mystery');
  });
});

describe('layoutLineage 布局与去重', () => {
  it('双向重复边去重（契约②）：wire 3 条 → 语义 3 条唯一边，无叠加', () => {
    const dupView: LineageView = {
      focus: n('expert', 'e1'),
      nodes: [n('expert', 'e1'), n('skill', 's1')],
      edges: [
        { from: n('expert', 'e1'), to: n('skill', 's1'), relation: 'skill' },
        { from: n('skill', 's1'), to: n('expert', 'e1'), relation: 'skill' }, // 无向再遇
      ],
    };
    const l = layoutLineage(dupView);
    expect(l.edges).toHaveLength(1);
  });

  it('三列 kind 布局：expert 左列 / skill 中列 / server 右列，x 严格递增', () => {
    const l = layoutLineage(skillFocusView);
    const byKind = Object.fromEntries(l.nodes.map((p) => [p.kind, p]));
    expect(byKind.expert.x).toBeLessThan(byKind.skill.x);
    expect(byKind.skill.x).toBeLessThan(byKind.server.x);
  });

  it('焦点标记 + hot 边：焦点节点 isFocus，触及焦点的边 hot=true', () => {
    const l = layoutLineage(skillFocusView);
    const focusNodes = l.nodes.filter((p) => p.isFocus);
    expect(focusNodes).toHaveLength(1);
    expect(focusNodes[0].name).toBe('log-analysis');
    // skill 边与 requires_mcp 边都触及焦点；grants 边（expert→server）不触及
    const hot = l.edges.filter((e) => e.hot);
    expect(hot.map((e) => e.relation).sort()).toEqual(['requires_mcp', 'skill']);
  });

  it('确定性：同输入两次布局 deep-equal（无随机/无力导）', () => {
    const a = layoutLineage(skillFocusView);
    const b = layoutLineage(skillFocusView);
    expect(a).toEqual(b);
  });

  it('列内字典序稳定（wire 节点乱序不影响）', () => {
    const v: LineageView = {
      focus: n('server', 'm1'),
      nodes: [n('server', 'm1'), n('expert', 'zz'), n('expert', 'aa'), n('expert', 'mm')],
      edges: [],
    };
    const l = layoutLineage(v);
    const experts = l.nodes.filter((p) => p.kind === 'expert').map((p) => p.name);
    expect(experts).toEqual(['aa', 'mm', 'zz']);
  });

  it('垂直居中：短列相对最长列上下对称', () => {
    const v: LineageView = {
      focus: n('skill', 's1'),
      nodes: [n('skill', 's1'), n('expert', 'e1'), n('expert', 'e2'), n('expert', 'e3')],
      edges: [],
    };
    const l = layoutLineage(v);
    const experts = l.nodes.filter((p) => p.kind === 'expert');
    const skill = l.nodes.find((p) => p.kind === 'skill')!;
    const expertMid = (experts[0].cy + experts[experts.length - 1].cy) / 2;
    expect(Math.abs(skill.cy - expertMid)).toBeLessThan(0.01);
  });

  it('空边防御：孤立焦点不崩，edges 空 + 单节点', () => {
    const l = layoutLineage({ focus: n('expert', 'lonely'), nodes: [n('expert', 'lonely')], edges: [] });
    expect(l.nodes).toHaveLength(1);
    expect(l.edges).toHaveLength(0);
    expect(l.height).toBeGreaterThan(0);
  });

  it('未知 kind 落中列容错', () => {
    const l = layoutLineage({
      focus: n('weird', 'x'),
      nodes: [n('weird', 'x')],
      edges: [],
    });
    expect(l.nodes[0].kind).toBe('skill');
  });
});

describe('truncateLabel', () => {
  it('超长截断带省略号，短名原样', () => {
    expect(truncateLabel('specialists/io-analysis')).toBe('specialists/io-a…');
    expect(truncateLabel('sysprobe')).toBe('sysprobe');
  });
});
