// 专家 → 操作流程链草稿构造（P3；批621 转 v3 图模型）：技能序→钉扎 agent 节点链、
// version_required 随行、节点预算截断+notify 收口、slug 尾段消毒、零技能形态。
import { describe, expect, it } from 'vitest';
import { expertFlowDraft } from './expertFlowDraft';
import { GRAPH_NODE_MAX, dumpChainSpec, parseChainSpec, validateGraphSpec } from './chainGraph';
import type { ExpertView } from '../types/api';

function expertOf(skills: Array<{ name: string; version_required?: string }>): ExpertView {
  return {
    slug: 'specialists/security-assistant',
    name: '安全助手',
    pack: 'os-basics',
    layer: 'expert',
    kind: 'llm',
    route_priority: 'P6',
    route_group: 'security',
    route_keywords: [],
    domain: [],
    symptoms: [],
    route_desc: '',
    enabled: true,
    locked: false,
    extras: {},
    file_skills: [],
    overridden: false,
    grants: [],
    grant_tools: [],
    runs: 0,
    success_rate: 0,
    chain_refs: [],
    skills: skills.map((s) => ({
      name: s.name, description: '', version: '1.0.0',
      version_required: s.version_required ?? '', maturity: '', optional: false, provides: [],
    })),
  };
}

describe('expertFlowDraft（v3 图）', () => {
  it('技能序→钉扎节点链：每技能一个 agent 节点，尾接 notify，边串联', () => {
    const { spec, truncated, skillCount } = expertFlowDraft(
      expertOf([{ name: 'a-sop' }, { name: 'b-sop', version_required: '>=1.2.0' }]),
    );
    expect(truncated).toBe(false);
    expect(skillCount).toBe(2);
    expect(spec.version).toBe(3);
    expect(spec.slug).toBe('workflow/custom/security-assistant-flow');
    expect(spec.name).toBe('安全助手操作流程');
    expect(spec.nodes).toHaveLength(3);
    expect(spec.nodes?.[0]).toMatchObject({ id: 'n1', type: 'agent', agent: 'specialists/security-assistant', skill: 'a-sop' });
    expect(spec.nodes?.[1]).toMatchObject({ id: 'n2', skill: 'b-sop', skill_version: '>=1.2.0' });
    expect(spec.nodes?.[2].type).toBe('notify');
    // 收口文案引用末个技能节点产出（上游变量合法）
    expect(spec.nodes?.[2].message).toContain('{{n2.output.summary}}');
    expect(spec.edges).toEqual([
      { from: 'n1', to: 'n2' },
      { from: 'n2', to: 'n3' },
    ]);
  });

  it('草稿过图校验 + YAML 往返恒等（可直接在编辑器消费）', () => {
    const { spec } = expertFlowDraft(expertOf([{ name: 'a-sop' }, { name: 'b-sop' }]));
    expect(validateGraphSpec(spec)).toEqual([]);
    expect(parseChainSpec(dumpChainSpec(spec))).toEqual(spec);
  });

  it('超预算截断：技能数 > 预算-1 时截断，节点总数恰好满预算', () => {
    const many = Array.from({ length: GRAPH_NODE_MAX + 3 }, (_, i) => ({ name: `sop-${i}` }));
    const { spec, truncated, skillCount } = expertFlowDraft(expertOf(many));
    expect(truncated).toBe(true);
    expect(skillCount).toBe(GRAPH_NODE_MAX - 1);
    expect(spec.nodes).toHaveLength(GRAPH_NODE_MAX);
    expect(spec.nodes?.[0].skill).toBe('sop-0'); // 顺序保持
    expect(spec.nodes?.[GRAPH_NODE_MAX - 1].type).toBe('notify');
  });

  it('slug 尾段消毒：非 [a-z0-9-] 归一为连字符', () => {
    const weird = { ...expertOf([{ name: 'a' }]), slug: 'Specialists/Weird_Expert.Name' };
    const { spec } = expertFlowDraft(weird as ExpertView);
    expect(spec.slug).toMatch(/^workflow\/custom\/[a-z0-9-]+-flow$/);
    expect(spec.slug).toBe('workflow/custom/weird-expert-name-flow');
  });

  it('零技能：仅 notify 一个节点（无悬空变量，构造层兜底不炸）', () => {
    const { spec, truncated } = expertFlowDraft(expertOf([]));
    expect(truncated).toBe(false);
    expect(spec.nodes).toHaveLength(1);
    expect(spec.nodes?.[0].type).toBe('notify');
    expect(spec.nodes?.[0].message).toBe('操作流程完成');
  });
});
