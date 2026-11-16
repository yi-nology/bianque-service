// 图模型（v3）单测：YAML↔图 round-trip / Go ValidateGraph 镜像（文案逐字）/ 图编辑算子
// （增删节点·连边·断边·防环）/ v2 树模型不回归。
//
// 判据纪律：每条规则都要有「会红」的用例——校验文案逐字比对 Go（internal/agents/graph_v3.go），
// 改坏实现必须让对应用例变红（见交付报告的变异自查）。
import { describe, expect, it } from 'vitest';
import {
  GRAPH_NODE_MAX,
  cloneGraph,
  connectGraphEdge,
  disconnectGraphEdge,
  dumpChainSpec,
  graphEffectiveOnError,
  graphIssueEdgeIndex,
  graphIssueNodeId,
  graphNodePorts,
  isGraphSpec,
  nextGraphNodeId,
  parseChainSpec,
  reconnectCandidates,
  reconnectGraphEdge,
  removeGraphNode,
  renameGraphNode,
  upstreamNodeIds,
  validateGraph,
  validateGraphSpec,
  wouldCreateCycle,
} from './index';
import type { GraphEdgeVM, GraphNodeVM } from './index';

const V3_YAML = `slug: workflow/custom/disk-triage
name: 磁盘告警分诊
description: 告警进来自动分诊，低置信才人工介入
version: 3
nodes:
  - id: n1
    type: agent
    title: 采集磁盘 IO
    agent: specialists/io-analysis
    instruction: "针对 {{sys.input}} 做磁盘 IO 分析"
  - id: n2
    type: condition
    title: 置信度闸
    cases:
      - id: low
        when: {field: "n1.output.confidence", op: eq, value: low}
      - id: default
  - id: n3
    type: approval
    title: 人工确认
    prompt: "上段结论见时间线，是否继续深度诊断？"
    on_error: terminate
    retry: {max_attempts: 2, backoff_ms: 500}
    timeout_sec: 120
  - id: n4
    type: notify
    title: 完成通知
    message: "磁盘分诊完成：{{n1.output.summary}}"
edges:
  - {from: n1, to: n2}
  - {from: n2, port: low, to: n3}
  - {from: n2, port: default, to: n4}
  - {from: n3, to: n4}
`;

const V2_YAML = `slug: workflow/custom/legacy
name: 存量树链
description: 存量模板
steps:
  - agent: specialists/memory-analysis
    instruction: "针对 {{input}} 做内存分析"
  - type: condition
    when: {field: confidence, op: eq, value: low}
    then:
      - type: approval
        prompt: "置信度不足，是否继续？"
  - type: notify
    message: "诊断链完成：{{summary}}"
`;

function node(id: string, type: string, extra: Partial<GraphNodeVM> = {}): GraphNodeVM {
  return { id, type, ...extra };
}

describe('v3 图模型：YAML ↔ 图 往返', () => {
  it('解析：version≥3 走图模型（nodes/edges），steps 恒空', () => {
    const spec = parseChainSpec(V3_YAML);
    expect(isGraphSpec(spec)).toBe(true);
    expect(spec.version).toBe(3);
    expect(spec.steps).toEqual([]);
    expect(spec.nodes).toHaveLength(4);
    expect(spec.nodes?.[0]).toMatchObject({ id: 'n1', type: 'agent', agent: 'specialists/io-analysis' });
    expect(spec.nodes?.[1].cases).toEqual([
      { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
      { id: 'default' },
    ]);
    expect(spec.nodes?.[2].retry).toEqual({ max_attempts: 2, backoff_ms: 500 });
    expect(spec.nodes?.[2].timeout_sec).toBe(120);
    expect(spec.edges).toEqual([
      { from: 'n1', to: 'n2' },
      { from: 'n2', port: 'low', to: 'n3' },
      { from: 'n2', port: 'default', to: 'n4' },
      { from: 'n3', to: 'n4' },
    ]);
  });

  it('往返逐字等价：parse→dump→parse 恒等，且 dump 幂等', () => {
    const once = parseChainSpec(V3_YAML);
    const text = dumpChainSpec(once);
    const twice = parseChainSpec(text);
    expect(twice).toEqual(once);
    // 「逐字」：同一模型回写两次，文本逐字相同（键序/引号/省略规则稳定）
    expect(dumpChainSpec(twice)).toBe(text);
  });

  it('回写形态：agent 省略 type；缺省值不落盘；case 无 when 不落 when', () => {
    const text = dumpChainSpec(parseChainSpec(V3_YAML));
    expect(text).toContain('version: 3');
    expect(text).not.toContain('type: agent');
    expect(text).toContain('type: condition');
    expect(text).toContain('port: low');
    expect(text).toContain('max_attempts: 2');
    // default case 不带 when
    expect(text).toMatch(/- id: default\n/);
  });

  it('v2 树模型不回归：无 version 走树模型，steps 解析与回写原样', () => {
    const spec = parseChainSpec(V2_YAML);
    expect(isGraphSpec(spec)).toBe(false);
    expect(spec.version).toBeUndefined();
    expect(spec.steps).toHaveLength(3);
    expect(spec.steps[1].when).toEqual({ field: 'confidence', op: 'eq', value: 'low' });
    expect(spec.nodes).toBeUndefined();
    const text = dumpChainSpec(spec);
    expect(text).toContain('steps:');
    expect(text).not.toContain('version:');
    expect(parseChainSpec(text)).toEqual(spec);
  });
});

describe('validateGraph（Go ValidateGraph 镜像）', () => {
  it('合法图零问题', () => {
    expect(validateGraphSpec(parseChainSpec(V3_YAML))).toEqual([]);
  });

  it('节点 id：缺 id / 非法字符集 / 重复', () => {
    const probs = validateGraph([node('', 'agent'), node('bad id!', 'agent'), node('n1', 'agent'), node('n1', 'agent')], []);
    expect(probs).toContain('nodes[0]: 节点缺 id');
    expect(probs).toContain('nodes[1]: 节点 id "bad id!" 非法（只允许字母数字下划线连字符，1~64 字符）');
    expect(probs).toContain('nodes[3]: 节点 id "n1" 重复');
  });

  it('边：悬空（源/目标不存在）/ 自环 / 缺 from-to', () => {
    const probs = validateGraph([node('n1', 'agent')], [
      { from: 'nX', to: 'n1' },
      { from: 'n1', to: 'nY' },
      { from: 'n1', to: 'n1' },
      { from: '', to: 'n1' },
    ]);
    expect(probs).toContain('edges[0]: 边源节点 "nX" 不存在');
    expect(probs).toContain('edges[1]: 边目标节点 "nY" 不存在');
    expect(probs).toContain('edges[2]: 边自环（"n1" → "n1"）');
    expect(probs).toContain('edges[3]: 边缺 from/to');
  });

  it('环：Kahn 残余入度节点报出（文案逐字）', () => {
    const probs = validateGraph([node('n1', 'agent'), node('n2', 'agent')], [
      { from: 'n1', to: 'n2' },
      { from: 'n2', to: 'n1' },
    ]);
    expect(probs).toContain('图存在环：n1 → n2（链不接受回边——条件回边/重试环见路线 R5 独立批次）');
  });

  it('入口：多入口合法（并行起跑）；无入口仍报', () => {
    // ⚠️ 用例**改写过**（批次四百三十二）：原断言「多入口报 N 个」钉的是**旧规则**
    // （入口必须唯一）⇒ 规则改判后（多入口 = 并行起跑，是 v2「链首 parallel」的
    // 图模型表达）它不再被报 ⇒ 断言必然红 ⇒ 断言必须跟着平台规则演进。
    // ⭐ **牙口未削弱**：无入口仍报；「不被任何入口覆盖」仍报不可达（见下一条）。
    // ⚠️ 本文件的 node() **不补 agent/instruction**（那是 entryRules.test.ts 的 helper）⇒
    //   这里只断言「**不再报多入口**」，不钉整张图零问题（否则会被节点字段规则干扰）。
    const multi = validateGraph([node('n1', 'agent'), node('n2', 'agent')], []);
    expect(multi.some((p) => p.includes('入口节点'))).toBe(false);
    const none = validateGraph([node('n1', 'agent')], [{ from: 'n1', to: 'n1' }]);
    expect(none).toContain('图无入口节点（至少要有一个无入边的节点）');
  });

  it('不可达：与入口不连通的节点报出', () => {
    // 无环的断开分量**自带入口**（多入口下它本身就是入口 ⇒ 可达 ⇒ 不报不可达）；
    // 「不可达」真正命中的形态：有入边却不在**任何**入口的可达集内（环上的节点即是）。
    const probs = validateGraph([node('n1', 'agent'), node('n2', 'agent'), node('n3', 'agent')], [
      { from: 'n2', to: 'n3' },
      { from: 'n3', to: 'n2' },
    ]);
    expect(probs).toContain('nodes[1](n2): 节点不可达（与任何入口都不连通）');
    expect(probs).toContain('nodes[2](n3): 节点不可达（与任何入口都不连通）');
    // 正常链路（含断开分量）不报不可达
    const ok = validateGraph([node('n1', 'agent'), node('n2', 'agent')], [{ from: 'n1', to: 'n2' }]);
    expect(ok.some((p) => p.includes('不可达'))).toBe(false);
  });

  it('condition：缺 cases / 缺 default / case id 重复 / 缺 when / when 非法', () => {
    const probs = validateGraph(
      [
        node('n1', 'condition'),
        node('n2', 'condition', { cases: [{ id: 'low', when: { field: 'sys.input', op: 'eq', value: 'low' } }] }),
        node('n3', 'condition', {
          cases: [
            { id: 'low', when: { field: 'sys.input', op: 'eq', value: 'low' } },
            { id: 'low', when: { field: 'sys.input', op: 'eq', value: 'low' } },
            { id: 'default' },
          ],
        }),
        node('n4', 'condition', { cases: [{ id: 'x' }, { id: 'default' }] }),
        node('n5', 'condition', { cases: [{ id: 'x', when: { field: 'wat', op: 'contains', value: 'a' } }, { id: 'default' }] }),
        node('n6', 'condition', { cases: [{ id: 'x', when: { field: 'n1.output.x', op: 'wat', value: 'a' } }, { id: 'default' }] }),
      ],
      [],
    );
    expect(probs).toContain('nodes[0](n1): condition 缺 cases（至少一条判定分支）');
    expect(probs).toContain('nodes[1](n2): condition 缺 default case（必须有兜底分支，否则条件不命中时无路可走）');
    expect(probs).toContain('nodes[2](n3): condition case id "low" 重复');
    expect(probs).toContain('nodes[3](n4): condition case "x" 缺 when');
    expect(probs).toContain('nodes[4](n5): case "x": 判定域 "wat" 必须引用变量路径（如 n1.output.confidence；v2 短名已退役）');
    expect(probs).toContain('nodes[5](n6): case "x": 变量路径判定域只支持 eq/ne/in/contains（实际 "wat"）');
  });

  it('condition 出边端口必须命中 case（out/fail 是通用端口）', () => {
    const nodes = [node('n1', 'condition', { cases: [{ id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } }, { id: 'default' }] })];
    const probs = validateGraph(nodes, [{ from: 'n1', port: 'nope', to: 'n1' }]);
    expect(probs).toContain('nodes[0](n1): 出边端口 "nope" 未命中任何 case（可用 case: default, low）');
    // out/fail 不要求命中 case
    const ok = validateGraph(nodes, [
      { from: 'n1', port: 'out', to: 'n1' },
      { from: 'n1', port: 'fail', to: 'n1' },
    ]);
    expect(ok.some((p) => p.includes('未命中任何 case'))).toBe(false);
  });

  it('节点字段规则逐条对齐 v2 文案（agent/tool/approval/notify/execute/非法类型）', () => {
    const probs = validateGraph(
      [
        node('n1', 'agent'),
        node('n2', 'agent', { agent: 'workflow/fault-diagnosis', instruction: 'x' }),
        node('n3', 'tool'),
        node('n4', 'approval'),
        node('n5', 'notify'),
        node('n6', 'execute', { reason: ' ', steps: ['ls', '  '] }),
        node('n7', 'wat'),
        node('n8', 'tool', { tool: 't', skill: 'x-sop' }),
      ],
      [],
    );
    expect(probs).toContain('nodes[0](n1): agent 节点缺 agent');
    expect(probs).toContain('nodes[0](n1): agent 节点缺 instruction');
    expect(probs).toContain('nodes[1](n2): 链步骤只能是叶子专家（禁 engine/workflow/ 前缀，治理闭环由平台衔接）');
    expect(probs).toContain('nodes[2](n3): tool 节点缺 tool（MCP 工具真名）');
    expect(probs).toContain('nodes[3](n4): approval 缺 prompt（闸门问语）');
    expect(probs).toContain('nodes[4](n5): notify 缺 message');
    expect(probs).toContain('nodes[5](n6): execute 缺 reason（处置理由，审批卡/审计人读）');
    expect(probs).toContain('nodes[5](n6): steps[1] 为空命令');
    expect(probs).toContain('nodes[6](n7): 非法节点类型 "wat"（agent|tool|condition|approval|notify|execute）');
    expect(probs).toContain('nodes[7](n8): skill 仅 agent 节点支持（钉扎技能须有执行者）');
  });

  it('错误策略/重试/超时：非法 on_error / 缺 default_value / 重试越界 / 负超时', () => {
    const probs = validateGraph(
      [
        node('n1', 'agent', { on_error: 'wat' }),
        node('n2', 'agent', { on_error: 'default-value' }),
        node('n3', 'agent', { retry: { max_attempts: 0, backoff_ms: -1 } }),
        node('n4', 'agent', { retry: { max_attempts: 6, backoff_ms: 0 } }),
        node('n5', 'agent', { timeout_sec: -1 }),
      ],
      [],
    );
    expect(probs).toContain('nodes[0](n1): 非法 on_error "wat"（terminate|continue-on-error|default-value|fail-branch）');
    expect(probs).toContain('nodes[1](n2): on_error=default-value 但缺 default_value');
    expect(probs).toContain('nodes[2](n3): retry.max_attempts 至少 1');
    expect(probs).toContain('nodes[2](n3): retry.backoff_ms 不能为负');
    expect(probs).toContain('nodes[3](n4): retry.max_attempts 上限 5（再多是配置事故不是容错设计）');
    expect(probs).toContain('nodes[4](n5): timeout_sec 不能为负');
  });

  it('变量引用：不存在节点 / 自引用 / 非上游（并行分支互引被拒）', () => {
    const nodes = [
      node('n1', 'agent', { instruction: '{{nX.output.summary}}' }),
      node('n2', 'agent', { instruction: '{{n2.output.summary}}' }),
      node('n3', 'agent', { instruction: '{{n4.output.summary}}' }),
      node('n4', 'agent', { instruction: '{{sys.input}}' }),
    ];
    const edges: GraphEdgeVM[] = [
      { from: 'n1', to: 'n2' },
      { from: 'n1', to: 'n3' },
      { from: 'n2', to: 'n4' },
    ];
    const probs = validateGraph(nodes, edges);
    expect(probs).toContain('nodes[0](n1): 变量 {{nX.output.summary}} 引用了不存在的节点 "nX"');
    expect(probs).toContain('nodes[1](n2): 变量 {{n2.output.summary}} 引用了节点自身（自引用无意义）');
    expect(probs).toContain(
      'nodes[2](n3): 变量 {{n4.output.summary}} 引用了非上游节点 "n4"（并行分支之间不可直接引用，请经汇聚节点取值）',
    );
    // 系统变量不校验
    expect(probs.some((p) => p.includes('sys.input'))).toBe(false);
  });

  it('v2 短名判定域与兼容占位已退役（误用即报）', () => {
    const nodes = [
      node('n1', 'condition', { cases: [{ id: 'a', when: { field: 'confidence', op: 'eq', value: 'low' } }, { id: 'default' }] }),
      node('n2', 'condition', { cases: [{ id: 'a', when: { field: 'keyword', op: 'contains', value: ['io'] } }, { id: 'default' }] }),
      node('n3', 'condition', { cases: [{ id: 'a', when: { field: 'has_exec_advice', op: 'eq', value: true } }, { id: 'default' }] }),
      node('n4', 'agent', { instruction: '结论 {{summary}} 与输入 {{input}}、主机 {{host}}、跟进 {{followups}}' }),
    ];
    const edges: GraphEdgeVM[] = [
      { from: 'n1', to: 'n2' },
      { from: 'n2', to: 'n3' },
      { from: 'n3', to: 'n4' },
    ];
    const probs = validateGraph(nodes, edges);
    for (const field of ['confidence', 'keyword', 'has_exec_advice']) {
      expect(probs.some((p) => p.includes(`判定域 "${field}" 必须引用变量路径`))).toBe(true);
    }
    for (const v of ['summary', 'input', 'host', 'followups']) {
      expect(probs.some((p) => p.includes(`引用了不存在的节点 "${v}"`))).toBe(true);
    }
  });

  it('case 判定域：不存在节点 / 非上游节点', () => {
    const nodes = [
      node('n1', 'condition', { cases: [{ id: 'a', when: { field: 'nX.output.x', op: 'eq', value: 1 } }, { id: 'default' }] }),
      node('n2', 'condition', { cases: [{ id: 'a', when: { field: 'n3.output.x', op: 'eq', value: 1 } }, { id: 'default' }] }),
      node('n3', 'agent', { instruction: 'x' }),
    ];
    const probs = validateGraph(nodes, [{ from: 'n1', to: 'n2' }]);
    expect(probs).toContain('nodes[0](n1): case "a" 判定域 "nX.output.x" 引用了不存在的节点 "nX"');
    expect(probs).toContain('nodes[1](n2): case "a" 判定域 "n3.output.x" 引用了非上游节点 "n3"');
  });

  it('节点预算：超上限报错（上限 20，与 v2 树模型 12 并存）', () => {
    const many = Array.from({ length: GRAPH_NODE_MAX + 1 }, (_, i) => node(`n${i + 1}`, 'notify', { message: 'm' }));
    expect(validateGraph(many, [])).toContain(`节点总数 ${GRAPH_NODE_MAX + 1} 超上限 ${GRAPH_NODE_MAX}`);
    const exact = Array.from({ length: GRAPH_NODE_MAX }, (_, i) => node(`n${i + 1}`, 'notify', { message: 'm' }));
    expect(validateGraph(exact, []).some((p) => p.includes('超上限'))).toBe(false);
  });

  it('缺省错误策略按节点类型给（与 Go EffectiveOnError 同口径）', () => {
    expect(graphEffectiveOnError(node('n1', 'agent'))).toBe('continue-on-error');
    expect(graphEffectiveOnError(node('n1', 'notify'))).toBe('continue-on-error');
    expect(graphEffectiveOnError(node('n1', 'condition'))).toBe('terminate');
    expect(graphEffectiveOnError(node('n1', 'approval'))).toBe('terminate');
    expect(graphEffectiveOnError(node('n1', 'execute'))).toBe('terminate');
    expect(graphEffectiveOnError(node('n1', 'agent', { on_error: 'fail-branch' }))).toBe('fail-branch');
  });

  it('问题行定位：节点 id / 边下标', () => {
    expect(graphIssueNodeId('nodes[2](n3): 节点不可达（与入口不连通）')).toBe('n3');
    expect(graphIssueNodeId('图存在环：n1 → n2（链不接受回边）')).toBeNull();
    expect(graphIssueEdgeIndex('edges[3]: 边源节点 "nX" 不存在')).toBe(3);
    expect(graphIssueEdgeIndex('节点总数 21 超上限 20')).toBeNull();
  });
});

describe('图编辑算子', () => {
  const base = (): { nodes: GraphNodeVM[]; edges: GraphEdgeVM[] } => ({
    nodes: [
      node('n1', 'agent', { instruction: 'x' }),
      node('n2', 'notify', { message: 'm' }),
      node('n3', 'notify', { message: 'm' }),
    ],
    edges: [{ from: 'n1', to: 'n2' }],
  });

  it('nextGraphNodeId：取最大序号+1（永不撞车）', () => {
    expect(nextGraphNodeId([node('n1', 'agent'), node('n2', 'agent')])).toBe('n3');
    expect(nextGraphNodeId([node('n1', 'agent'), node('n3', 'agent')])).toBe('n4');
    expect(nextGraphNodeId([node('custom', 'agent')])).toBe('n1');
  });

  it('连边：成功 / 自环拒 / 悬空拒 / 重复拒 / 成环拒（数据不变）', () => {
    const g = base();
    expect(connectGraphEdge(g.nodes, g.edges, 'n2', 'n3')).toEqual({ ok: true });
    expect(g.edges).toHaveLength(2);
    // 自环
    const self = connectGraphEdge(g.nodes, g.edges, 'n1', 'n1');
    expect(self.ok).toBe(false);
    // 悬空
    expect(connectGraphEdge(g.nodes, g.edges, 'n1', 'nX').ok).toBe(false);
    expect(connectGraphEdge(g.nodes, g.edges, 'nX', 'n1').ok).toBe(false);
    // 重复
    expect(connectGraphEdge(g.nodes, g.edges, 'n1', 'n2').ok).toBe(false);
    // 成环：n3→n1 会闭环（n1→n2→n3）
    const cyc = connectGraphEdge(g.nodes, g.edges, 'n3', 'n1');
    expect(cyc.ok).toBe(false);
    expect(cyc.reason).toContain('会形成环');
    // 失败不写数据
    expect(g.edges).toHaveLength(2);
  });

  it('防环预判：wouldCreateCycle', () => {
    const g = base();
    expect(wouldCreateCycle(g.nodes, g.edges, 'n1', 'n2')).toBe(false);
    expect(wouldCreateCycle(g.nodes, g.edges, 'n2', 'n1')).toBe(true);
    expect(wouldCreateCycle(g.nodes, g.edges, 'n1', 'n1')).toBe(true);
  });

  it('断边：按下标删；越界不删', () => {
    const g = base();
    expect(disconnectGraphEdge(g.edges, 0)).toEqual({ ok: true });
    expect(g.edges).toHaveLength(0);
    expect(disconnectGraphEdge(g.edges, 5).ok).toBe(false);
  });

  it('删节点：连带摘掉出入边（不留悬空边）', () => {
    const g = base();
    expect(removeGraphNode(g.nodes, g.edges, 'n1')).toEqual({ ok: true });
    expect(g.nodes).toHaveLength(2);
    expect(g.edges).toHaveLength(0);
    expect(removeGraphNode(g.nodes, g.edges, 'nX').ok).toBe(false);
  });

  it('改 id：边上的 from/to 同步改（锚点同口径）', () => {
    const g = base();
    expect(renameGraphNode(g.nodes, g.edges, 'n1', 'io')).toEqual({ ok: true });
    expect(g.nodes[0].id).toBe('io');
    expect(g.edges[0].from).toBe('io');
    expect(renameGraphNode(g.nodes, g.edges, 'io', 'n2').ok).toBe(false); // 撞 id
    expect(renameGraphNode(g.nodes, g.edges, 'io', '').ok).toBe(false); // 空 id
  });

  it('上游集合：祖先（自身不算）', () => {
    const g = base();
    expect(upstreamNodeIds(g.nodes, g.edges, 'n2')).toEqual(['n1']);
    expect(upstreamNodeIds(g.nodes, g.edges, 'n1')).toEqual([]);
  });

  it('可用出边端口：condition=case id + out/fail；其它=out/fail', () => {
    const cond = node('n1', 'condition', { cases: [{ id: 'low' }, { id: 'default' }] });
    expect(graphNodePorts(cond)).toEqual(['low', 'default', 'out', 'fail']);
    expect(graphNodePorts(node('n2', 'agent'))).toEqual(['out', 'fail']);
  });

  it('cloneGraph：深拷贝（改副本不影响原图）', () => {
    const g = base();
    const c = cloneGraph(g.nodes, g.edges);
    c.nodes[0].id = 'zzz';
    c.edges[0].from = 'zzz';
    expect(g.nodes[0].id).toBe('n1');
    expect(g.edges[0].from).toBe('n1');
  });

  it('边重连：改终点成功（源与端口不动）', () => {
    const g = base();
    const res = reconnectGraphEdge(g.nodes, g.edges, 0, 'n3');
    expect(res).toEqual({ ok: true });
    expect(g.edges[0]).toEqual({ from: 'n1', to: 'n3' });
  });

  it('边重连：自环/悬空/越界拒（数据不变）', () => {
    const g = base();
    expect(reconnectGraphEdge(g.nodes, g.edges, 0, 'n1').ok).toBe(false); // 自环
    expect(reconnectGraphEdge(g.nodes, g.edges, 0, 'nX').ok).toBe(false); // 目标不存在
    expect(reconnectGraphEdge(g.nodes, g.edges, 5, 'n2').ok).toBe(false); // 边不存在
    expect(g.edges[0].to).toBe('n2');
  });

  it('边重连：防环（改接到自己的上游即闭环）', () => {
    // n3→n1 ⇒ n1 的上游含 n3；把 n1 的出边改接到 n3 ⇒ n3→n1→n3 成环
    const nodes = [node('n1', 'agent'), node('n2', 'agent'), node('n3', 'agent')];
    const edges: GraphEdgeVM[] = [
      { from: 'n3', to: 'n1' },
      { from: 'n1', to: 'n2' },
    ];
    const res = reconnectGraphEdge(nodes, edges, 1, 'n3');
    expect(res.ok).toBe(false);
    expect(res.reason).toContain('会形成环');
    expect(edges[1].to).toBe('n2');
  });

  it('边重连：重复边拒（同源同端口已有同目标）', () => {
    const g = base();
    connectGraphEdge(g.nodes, g.edges, 'n1', 'n3');
    const res = reconnectGraphEdge(g.nodes, g.edges, 0, 'n3');
    expect(res.ok).toBe(false);
    expect(g.edges[0].to).toBe('n2');
  });

  it('边重连候选：排除源节点自身，其余按 id 排序', () => {
    const g = base();
    expect(reconnectCandidates(g.nodes, g.edges, 0)).toEqual(['n2', 'n3']);
  });

});
