// 判定域候选（批617 纯函数）：候选面必须与后端 ValidateGraphWhen 的合法面同源——
// 上游节点 × 权威键表 + 系统变量；表里没有的键不给（不猜，猜错=运行期静默空值）。
import { describe, expect, it } from 'vitest';
import { whenFieldOptions } from './whenOptions';
import type { GraphNodeVM } from '../../../utils/chainGraph';
import type { GraphVarKeys } from '../../../utils/chainGraph/varKeys';

const keys: GraphVarKeys = {
  nodeKeys: {
    agent: ['output', 'output.summary', 'output.confidence'],
    tool: ['output', 'output.snippet'],
    condition: ['output.case'],
    approval: [],
    notify: [],
    execute: [],
  },
  sysVars: ['sys.input', 'sys.host'],
};

const agent: GraphNodeVM = { id: 'n1', type: 'agent', agent: 'specialists/io' };
const tool: GraphNodeVM = { id: 'n2', type: 'tool' };
const approval: GraphNodeVM = { id: 'n3', type: 'approval' };

describe('whenFieldOptions', () => {
  it('上游节点按类型键表展开为 <id>.<key>，再拼系统变量', () => {
    const opts = whenFieldOptions([agent, tool], keys).map((o) => o.value);
    expect(opts).toEqual([
      'n1.output', 'n1.output.summary', 'n1.output.confidence',
      'n2.output', 'n2.output.snippet',
      'sys.input', 'sys.host',
    ]);
  });

  it('不给键的节点类型（approval）不产出任何候选——不猜键', () => {
    const opts = whenFieldOptions([approval], keys).map((o) => o.value);
    expect(opts).toEqual(['sys.input', 'sys.host']);
  });

  it('空键表 ⇒ 只剩系统变量（后端不可达的保守形态）', () => {
    const opts = whenFieldOptions([agent], { nodeKeys: {}, sysVars: [] });
    expect(opts).toEqual([]);
  });

  it('同值去重（防御性：节点键与 sys 撞名时不重复列）', () => {
    const dupKeys: GraphVarKeys = { nodeKeys: { agent: ['output'] }, sysVars: ['sys.input', 'sys.input'] };
    const opts = whenFieldOptions([agent, agent], dupKeys).map((o) => o.value);
    expect(opts).toEqual(['n1.output', 'sys.input']);
  });
});