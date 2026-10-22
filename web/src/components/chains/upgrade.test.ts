// 「升级为图模型 v3」动作的判据（spec 2026-10-22 §5.9）。
//
// 核心不变量：**迁移失败时画布保持原样**（改画布会丢用户的编辑）——
// 「失败也返回一份 spec」是这类动作最危险的形态。

import { describe, expect, it, vi } from 'vitest';

vi.mock('../../api/chains', () => ({
  migrateChain: vi.fn(),
}));

import { migrateChain } from '../../api/chains';
import { upgradeSpecToGraph } from './upgrade';

const V2_YAML = `slug: workflow/custom/demo
steps:
  - agent: specialists/memory-analysis
    instruction: "内存分析 {{input}}"
`;

const V3_YAML = `slug: workflow/custom/demo
version: 3
nodes:
  - id: n1
    type: agent
    agent: specialists/memory-analysis
    instruction: "内存分析 {{input}}"
edges: []
`;

describe('upgradeSpecToGraph', () => {
  it('成功：端点回的 v3 YAML 被解析成图模型 spec', async () => {
    vi.mocked(migrateChain).mockResolvedValue({
      migrated: true,
      spec_yaml: V3_YAML,
      issues: [],
    });
    const res = await upgradeSpecToGraph('workflow/custom/demo', V2_YAML);
    expect(res.ok).toBe(true);
    expect(res.spec?.version).toBe(3);
    expect(res.spec?.nodes?.map((n) => n.id)).toEqual(['n1']);
  });

  it('端点报问题：返回清单且**不给 spec**（画布保持原样）', async () => {
    vi.mocked(migrateChain).mockResolvedValue({
      migrated: false,
      spec_yaml: '',
      issues: ['图有 2 个入口节点（必须唯一）：n1, n2'],
    });
    const res = await upgradeSpecToGraph('workflow/custom/demo', V2_YAML);
    expect(res.ok).toBe(false);
    expect(res.spec).toBeNull();
    expect(res.issues[0]).toContain('入口节点');
  });

  it('端点抛错：转成问题清单且不给 spec', async () => {
    vi.mocked(migrateChain).mockRejectedValue(new Error('network down'));
    const res = await upgradeSpecToGraph('workflow/custom/demo', V2_YAML);
    expect(res.ok).toBe(false);
    expect(res.spec).toBeNull();
    expect(res.issues[0]).toContain('network down');
  });

  it('端点回的 YAML 解析不了：不给 spec（契约破损不碰画布）', async () => {
    vi.mocked(migrateChain).mockResolvedValue({
      migrated: true,
      spec_yaml: '::: 坏 YAML :::',
      issues: [],
    });
    const res = await upgradeSpecToGraph('workflow/custom/demo', V2_YAML);
    expect(res.ok).toBe(false);
    expect(res.spec).toBeNull();
  });
});
