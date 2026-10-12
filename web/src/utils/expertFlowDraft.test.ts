// 专家 → 操作流程链草稿构造（P3，spec 2026-09-30-chain-skill-pin）：技能序→钉扎节点
// 序、version_required 随行、节点预算截断+notify 收口、slug 尾段消毒、零技能形态。
import { describe, expect, it } from 'vitest';
import { expertFlowDraft } from './expertFlowDraft';
import { dumpChainSpec, parseChainSpec, validateChainSteps, CHAIN_NODE_MAX, flattenCount } from './chainGraph';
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

describe('expertFlowDraft', () => {
  it('技能序→钉扎节点序：每技能一个 agent 节点（无 instruction），尾部 notify 收口', () => {
    const { spec, truncated } = expertFlowDraft(expertOf([{ name: 'a-sop' }, { name: 'b-sop', version_required: '>=1.2.0' }]));
    expect(truncated).toBe(false);
    expect(spec.slug).toBe('workflow/custom/security-assistant-flow');
    expect(spec.name).toBe('安全助手操作流程');
    expect(spec.steps).toHaveLength(3);
    expect(spec.steps[0]).toEqual({ type: 'agent', agent: 'specialists/security-assistant', skill: 'a-sop' });
    expect(spec.steps[1]).toEqual({ type: 'agent', agent: 'specialists/security-assistant', skill: 'b-sop', skill_version: '>=1.2.0' });
    expect(spec.steps[2].type).toBe('notify');
  });

  it('草稿过前端校验 + YAML 往返恒等（可直接在编辑器保存流内消费）', () => {
    const { spec } = expertFlowDraft(expertOf([{ name: 'a-sop' }, { name: 'b-sop' }]));
    expect(validateChainSteps(spec.steps)).toEqual([]);
    expect(flattenCount(spec.steps)).toBeLessThanOrEqual(CHAIN_NODE_MAX);
    // dump 对 agent 节点省略 type（v1 形态），parse 回来 type=''——语义等价，归一后比较
    const normalized = { ...spec, steps: spec.steps.map((s) => (s.type === 'agent' ? { ...s, type: '' } : s)) };
    expect(parseChainSpec(dumpChainSpec(spec))).toEqual(normalized);
  });

  it('超预算截断：技能数 > CHAIN_NODE_MAX-1 时取前 N-1 + notify，恰好满预算', () => {
    const many = Array.from({ length: CHAIN_NODE_MAX + 3 }, (_, i) => ({ name: `sop-${i}` }));
    const { spec, truncated } = expertFlowDraft(expertOf(many));
    expect(truncated).toBe(true);
    expect(flattenCount(spec.steps)).toBe(CHAIN_NODE_MAX);
    expect(spec.steps[CHAIN_NODE_MAX - 1].type).toBe('notify');
    // 未截断时 notify 前有全部技能；截断时首节点仍是第一个技能（顺序保持）
    expect(spec.steps[0].skill).toBe('sop-0');
  });

  it('slug 尾段消毒：非 [a-z0-9-] 归一为连字符', () => {
    const weird = { ...expertOf([{ name: 'a' }]), slug: 'Specialists/Weird_Expert.Name' };
    const { spec } = expertFlowDraft(weird as ExpertView);
    expect(spec.slug).toMatch(/^workflow\/custom\/[a-z0-9-]+-flow$/);
    expect(spec.slug).toBe('workflow/custom/weird-expert-name-flow');
  });

  it('零技能：仅 notify 一步（调用方按 disabled 拦截，构造层兜底不炸）', () => {
    const { spec, truncated } = expertFlowDraft(expertOf([]));
    expect(truncated).toBe(false);
    expect(spec.steps).toHaveLength(1);
    expect(spec.steps[0].type).toBe('notify');
  });
});
