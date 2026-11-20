// 链图模型层契约（批621 v3 单模型化后）：v2 旧模型显式拒绝（数据作废契约）+
// 出厂模板 round-trip/校验 + 画布布局入口仍可用。
// （v3 的往返/校验/图算子详细用例在 chainGraph/graph.test.ts；本文件只钉「版本分派」契约。）
import { describe, expect, it } from 'vitest';
import {
  buildGraphDag,
  dumpChainSpec,
  isLegacyChainYaml,
  parseChainSpec,
  templateGraphSpec,
  validateGraphSpec,
} from './chainGraph';

const V2_YAML = `slug: workflow/custom/legacy
name: 旧链
steps:
  - agent: specialists/io-analysis
    instruction: "分析 {{input}}"
  - type: notify
    message: "完成"
`;

describe('v2 退役契约（批621 用户令「V2 的数据全部作废」）', () => {
  it('无 version 的 steps 文档：解析抛「已退役」错误，不静默回落空图', () => {
    expect(() => parseChainSpec(V2_YAML)).toThrow(/v2 旧模型/);
    expect(() => parseChainSpec(V2_YAML)).toThrow(/退役/);
  });

  it('isLegacyChainYaml：v2 文档=true；v3/坏 YAML=false（坏 YAML 属于要修的问题）', () => {
    expect(isLegacyChainYaml(V2_YAML)).toBe(true);
    expect(isLegacyChainYaml(dumpChainSpec(templateGraphSpec('s', 'n', 'd')))).toBe(false);
    expect(isLegacyChainYaml('not-a-mapping')).toBe(false);
  });

  it('v3 模板 round-trip 稳定（parse→dump→parse 恒等）', () => {
    const spec = templateGraphSpec('workflow/custom/x', 'X', '示例');
    const text = dumpChainSpec(spec);
    expect(text).toContain('version: 3');
    expect(parseChainSpec(text)).toEqual(spec);
  });
});

describe('画布布局入口（v3）', () => {
  it('buildGraphDag 对出厂模板产出 start/end 与全部节点边', () => {
    const spec = templateGraphSpec('s', 'n', 'd');
    const g = buildGraphDag(spec.nodes ?? [], spec.edges ?? [], {});
    expect(g.nodes.some((n) => n.kind === 'start')).toBe(true);
    expect(g.nodes.some((n) => n.kind === 'end')).toBe(true);
    expect(g.nodes.filter((n) => n.kind !== 'start' && n.kind !== 'end')).toHaveLength(4);
    // 真实图边 4 条；布局另补 start→入口 / 出口→end 合成边（画布视觉用）
    expect(g.edges.filter((e) => !e.from.startsWith('#') && !e.to.startsWith('#'))).toHaveLength(4);
  });

  it('出厂模板零校验问题（新建即可保存）', () => {
    expect(validateGraphSpec(templateGraphSpec('s', 'n', 'd'))).toEqual([]);
  });
});
