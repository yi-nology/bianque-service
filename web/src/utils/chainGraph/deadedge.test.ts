// 死边族判据（批次四百二十）——Go 侧 validateGraphDeadEdges 的**逐字镜像**。
//
// 死边 = 运行期永不激活的边：分支表达在边上（edge.port），端口没人监听 ⇒ 该边
// 永不激活 ⇒ AND 汇聚判定不满足 ⇒ 下游节点被 skip ⇒ **链静默截断**
//（没有 error、没有 abort、终报显示「跑完了」）。
//
// ⭐ 两源一条法律：Go（internal/agents/graph_v3.go）与 TS（本文件）**文案逐字
// 一致**——文案漂了没人知道，故这里逐字比对。
import { describe, expect, it } from 'vitest';

import { validateGraph } from './index';
import type { GraphNodeVM } from './index';

// agent 节点必须带 agent + instruction（否则会撞节点字段校验，与被测规则无关）。
function node(id: string, type: string, extra: Partial<GraphNodeVM> = {}): GraphNodeVM {
  const base: Partial<GraphNodeVM> =
    type === 'agent' ? { agent: 'specialists/x', instruction: '干活' } : {};
  return { id, type, ...base, ...extra };
}

function cond(id: string, cases: GraphNodeVM['cases']): GraphNodeVM {
  return { id, type: 'condition', cases };
}

describe('validateGraph：死边族（Go 侧 validateGraphDeadEdges 镜像）', () => {
  it('fail-branch 无 fail 出边：报「没有 fail 出边」', () => {
    const probs = validateGraph(
      [node('n1', 'agent', { on_error: 'fail-branch' }), node('n2', 'agent')],
      [{ from: 'n1', to: 'n2' }],
    );
    expect(probs).toContain(
      'nodes[0](n1): on_error=fail-branch 但没有 fail 出边（该分支运行期无人监听，链会静默截断；请补一条 port=fail 的出边或改用其他错误策略）',
    );
  });

  it('fail-branch 有 fail 出边：放行（防止规则变成「永远报」）', () => {
    const probs = validateGraph(
      [node('n1', 'agent', { on_error: 'fail-branch' }), node('n2', 'agent'), node('n3', 'agent')],
      [
        { from: 'n1', to: 'n2' },
        { from: 'n1', port: 'fail', to: 'n3' },
      ],
    );
    expect(probs).toEqual([]);
  });

  it('case 无出边：报「case X 无出边」（点名是哪个 case）', () => {
    const probs = validateGraph(
      [
        cond('n1', [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ]),
        node('n2', 'agent'),
      ],
      [{ from: 'n1', port: 'default', to: 'n2' }],
    );
    expect(probs).toContain(
      'nodes[0](n1): case "low" 无出边（该分支运行期无人监听，链会静默截断；请补一条 port=low 的出边）',
    );
  });

  it('每个 case 都有出边：放行', () => {
    const probs = validateGraph(
      [
        cond('n1', [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ]),
        node('n2', 'agent'),
        node('n3', 'agent'),
      ],
      [
        { from: 'n1', port: 'low', to: 'n2' },
        { from: 'n1', port: 'default', to: 'n3' },
      ],
    );
    expect(probs).toEqual([]);
  });

  it('非 condition 节点带 case 端口：报「永远不会被激活」', () => {
    const probs = validateGraph([node('n1', 'agent'), node('n2', 'agent')], [
      { from: 'n1', port: 'low_conf', to: 'n2' },
    ]);
    expect(probs).toContain(
      'edges[0]: nodes[0](n1) 不是 condition 节点，出边端口 "low_conf" 永远不会被激活（可用端口: out、fail）',
    );
  });

  it('condition 节点带 out 端口：报「永远不会被激活」', () => {
    const probs = validateGraph(
      [
        cond('n1', [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ]),
        node('n2', 'agent'),
      ],
      [{ from: 'n1', port: 'out', to: 'n2' }],
    );
    expect(probs).toContain(
      'edges[0]: nodes[0](n1) 是 condition 节点，出边端口 "out" 永远不会被激活（condition 按命中的 case id 出边；可用端口: 各 case id）',
    );
  });

  it('端口非法类问题带边下标（edges[i]）——控制台靠它定位到具体那条边', () => {
    const probs = validateGraph([node('n1', 'agent'), node('n2', 'agent')], [
      { from: 'n1', to: 'n2' },
      { from: 'n1', port: 'low_conf', to: 'n2' },
    ]);
    expect(probs.some((p) => p.startsWith('edges[1]:'))).toBe(true);
  });

  it('合法图零问题（死边族不得误伤）', () => {
    // ⚠️ 夹具**改过**（批次四百三十二）：原夹具让 n2 的 low/default **都指向 n3**
    // ⇒ 触发批次四百三十一新增的规则「不同 case 不得汇入同一节点」（AND 汇聚死等）
    // ⇒ 本用例测的是「死边族不误伤」，不该被**别的**规则命中 ⇒ default 改指 n4。
    const probs = validateGraph(
      [
        node('n1', 'agent'),
        cond('n2', [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ]),
        node('n3', 'agent'),
        node('n4', 'agent'),
      ],
      [
        { from: 'n1', to: 'n2' },
        { from: 'n2', port: 'low', to: 'n3' },
        { from: 'n2', port: 'default', to: 'n4' },
      ],
    );
    expect(probs).toEqual([]);
  });

  // ⭐ 跨语言对拍：这张图与 Go 侧 internal/agents/graph_v3_deadedge_test.go /
  // graph_migrate_deadedge_test.go 用的是**同一张图**（节点顺序/边顺序一致），
  // 两侧产出的问题清单必须**逐字相同**。
  //
  // 为什么要有这条：两侧各写各的断言时，**改了一侧忘了另一侧**是常态
  // （文案漂了没人知道——「两源一条法律」靠自觉就等于没有法律）。
  // 这条把「完整清单」钉住：任一侧改了文案（或增删了规则），对拍即红。
  it('同一张图的问题清单逐字等于 Go 侧产出（跨语言对拍）', () => {
    const probs = validateGraph(
      [
        node('n1', 'agent', { on_error: 'fail-branch' }),
        cond('n2', [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: 'default' },
        ]),
        node('n3', 'agent'),
      ],
      [
        { from: 'n1', port: 'low_conf', to: 'n3' },
        { from: 'n2', port: 'out', to: 'n3' },
      ],
    );
    // Go 侧同一张图的产出。
    // ⚠️ 原清单含「图有 2 个入口节点（必须唯一）：n1, n2」一条（批次四百三十二
    // **多入口合法**后不再报 ⇒ 该条删除；多入口是**并行起跑**，不是缺陷）。
    const goProbs = [
      'edges[0]: nodes[0](n1) 不是 condition 节点，出边端口 "low_conf" 永远不会被激活（可用端口: out、fail）',
      'nodes[0](n1): on_error=fail-branch 但没有 fail 出边（该分支运行期无人监听，链会静默截断；请补一条 port=fail 的出边或改用其他错误策略）',
      'nodes[1](n2): case "low" 无出边（该分支运行期无人监听，链会静默截断；请补一条 port=low 的出边）',
      'nodes[1](n2): case "default" 无出边（该分支运行期无人监听，链会静默截断；请补一条 port=default 的出边）',
      'edges[1]: nodes[1](n2) 是 condition 节点，出边端口 "out" 永远不会被激活（condition 按命中的 case id 出边；可用端口: 各 case id）',
    ];
    expect([...probs].sort()).toEqual([...goProbs].sort());
  });
});
