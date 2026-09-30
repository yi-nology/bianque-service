// 链图模型层单测：YAML↔树 round-trip / Go 校验镜像（路径与文案逐字）/ 树编辑算子 /
// 拓扑布局（旁路边/分支边/标红路径映射）。
import { describe, expect, it } from 'vitest';
import {
  appendBranch,
  appendIntoBranch,
  buildChainGraph,
  CHAIN_NODE_MAX,
  cloneSteps,
  dumpChainSpec,
  flattenCount,
  getStep,
  insertAfter,
  moveStep,
  newStep,
  parseChainSpec,
  problemNodePaths,
  removeBranch,
  removeStep,
  replaceStep,
  stepType,
  validateChainSteps,
  issuePathOf,
} from './chainGraph';
import type { ChainStepVM } from './chainGraph';

const TEMPLATE = `slug: workflow/custom/my-chain
name: 我的诊断链
description: 示例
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

const PARALLEL_YAML = `slug: workflow/custom/p
steps:
  - type: parallel
    branches:
      - name: 磁盘
        steps:
          - type: tool
            tool: sysprobe.disk
            args:
              path: /data
      - steps:
          - agent: specialists/memory-analysis
            instruction: "{{input}}"
  - agent: specialists/io-analysis
    instruction: 汇总
`;

describe('parseChainSpec/dumpChainSpec round-trip', () => {
  it('模板解析：agent 缺省 type、condition/notify 字段齐', () => {
    const spec = parseChainSpec(TEMPLATE);
    expect(spec.slug).toBe('workflow/custom/my-chain');
    expect(spec.steps).toHaveLength(3);
    expect(stepType(spec.steps[0])).toBe('agent');
    expect(spec.steps[0].agent).toBe('specialists/memory-analysis');
    expect(spec.steps[1].when).toEqual({ field: 'confidence', op: 'eq', value: 'low' });
    expect(spec.steps[1].then?.[0].prompt).toContain('置信度不足');
    expect(spec.steps[2].message).toContain('诊断链完成');
  });

  it('dump→parse 恒等（含 parallel/args/空 else 省略）', () => {
    for (const yaml of [TEMPLATE, PARALLEL_YAML]) {
      const once = parseChainSpec(yaml);
      const twice = parseChainSpec(dumpChainSpec(once));
      expect(twice).toEqual(once);
    }
  });

  it('dump：agent 节点省略 type；非空字段才落盘', () => {
    const text = dumpChainSpec(parseChainSpec(TEMPLATE));
    expect(text).not.toContain('type: agent');
    expect(text).toContain('agent: specialists/memory-analysis');
    expect(text).not.toContain('else:');
  });

  it('非法 YAML 报错带原始信息；非映射报错', () => {
    expect(() => parseChainSpec('steps: [oops')).toThrow(/YAML 解析失败/);
    expect(() => parseChainSpec('- just\n- a\n- list')).toThrow(/映射/);
  });
});

describe('flattenCount', () => {
  it('分支内均计入（与 Go FlattenChainSteps 同口径）', () => {
    const spec = parseChainSpec(PARALLEL_YAML);
    // parallel(1) + 2 分支各 1 + 主链尾 agent = 4
    expect(flattenCount(spec.steps)).toBe(4);
  });
});

describe('validateChainSteps（Go 镜像）', () => {
  it('模板与并行样例均合法', () => {
    expect(validateChainSteps(parseChainSpec(TEMPLATE).steps)).toEqual([]);
    expect(validateChainSteps(parseChainSpec(PARALLEL_YAML).steps)).toEqual([]);
  });

  it('agent：缺 agent/禁前缀/缺 instruction，路径格式 steps[i]', () => {
    const probs = validateChainSteps([{ type: 'agent' }, { type: 'agent', agent: 'workflow/fault-diagnosis', instruction: 'x' }]);
    expect(probs).toContain('steps[0]: agent 节点缺 agent');
    expect(probs).toContain('steps[0]: agent 节点缺 instruction');
    expect(probs.some((p) => p.startsWith('steps[1]: 链步骤只能是叶子专家'))).toBe(true);
  });

  it('condition：缺 when/缺 then/非法 field，路径进分支', () => {
    const probs = validateChainSteps([
      { type: 'condition', when: { field: 'wat', op: 'eq', value: '' }, then: [] },
      { type: 'condition', when: { field: 'keyword', op: 'eq', value: 'x' }, then: [{ type: 'notify', message: 'm' }] },
    ]);
    expect(probs).toContain('steps[0]: condition 缺 then（至少一条命中路径）');
    expect(probs).toContain('steps[0]: 非法 when.field "wat"（confidence|has_exec_advice|keyword）');
    expect(probs).toContain('steps[1]: keyword 只支持 contains（value 字符串列表）');
  });

  it('嵌套分支路径（Go 格式不含 then/else 段名）；并行内非法节点显式 branches', () => {
    const probs = validateChainSteps([
      {
        type: 'condition',
        when: { field: 'confidence', op: 'eq', value: 'low' },
        then: [{ type: 'notify', message: 'ok' }, { type: 'agent', agent: 'x' }],
      },
      { type: 'parallel', branches: [{ steps: [{ type: 'approval', prompt: 'p' }] }, { steps: [{ type: 'tool', tool: 't' }] }] },
    ]);
    expect(probs).toContain('steps[0].steps[1]: agent 节点缺 instruction');
    expect(probs).toContain('steps[1].branches[0].steps[0]: 并行分支内仅允许 agent/tool（"approval" 须串行）');
  });

  it('execute 缺 reason/空命令；扁平总数超上限', () => {
    const probs = validateChainSteps([{ type: 'execute', reason: ' ', steps: ['ls', '  '] }]);
    expect(probs).toContain('steps[0]: execute 缺 reason（处置理由，审批卡/审计人读）');
    expect(probs).toContain('steps[0]: steps[1] 为空命令');
    const many: ChainStepVM[] = Array.from({ length: CHAIN_NODE_MAX + 1 }, () => ({ type: 'notify', message: 'm' }));
    expect(validateChainSteps(many)).toContain(`扁平节点总数 ${CHAIN_NODE_MAX + 1} 超上限 ${CHAIN_NODE_MAX}`);
  });
});

describe('problemNodePaths', () => {
  const tree = parseChainSpec(`slug: s
steps:
  - type: condition
    when: {field: confidence, op: eq, value: low}
    then:
      - type: notify
        message: ok
      - type: condition
        when: {field: keyword, op: contains, value: [io]}
        else:
          - type: notify
            message: m2
  - type: parallel
    branches:
      - steps:
          - type: tool
            tool: t
      - steps:
          - type: tool
            tool: t2
`);

  it('Go 歧义嵌套段按 then 优先、else 兜底落位；并行段显式落位', () => {
    const paths = problemNodePaths(
      [
        'steps[0]: condition 缺 then', // 主链节点
        'steps[0].steps[1]: agent 节点缺 agent', // then[1]（then 优先命中）
        'steps[0].steps[1].steps[0]: notify 缺 message', // 上节点 else[0]
        'steps[1].branches[0].steps[0]: 并行分支内仅允许 agent/tool',
      ],
      tree.steps,
    );
    expect(paths.has('0')).toBe(true);
    expect(paths.has('0/then/1')).toBe(true);
    expect(paths.has('0/then/1/else/0')).toBe(true);
    expect(paths.has('1/branch/0/0')).toBe(true);
    expect(paths.size).toBe(4);
  });

  it('全链级问题不产出路径', () => {
    expect(problemNodePaths(['扁平节点总数 13 超上限 12'], tree.steps).size).toBe(0);
  });
});

describe('树编辑算子', () => {
  const base = parseChainSpec(TEMPLATE).steps;

  it('getStep/insertAfter 按路径直达', () => {
    expect(getStep(base, '1/then/0')?.type).toBe('approval');
    const steps = cloneSteps(base);
    expect(insertAfter(steps, '1/then/0', newStep('notify'))).toBe(true);
    expect(steps[1].then).toHaveLength(2);
    expect(steps[1].then?.[1].message).toBe('链执行完成');
    expect(insertAfter(steps, '9/9', newStep('notify'))).toBe(false);
  });

  it('removeStep 摘除节点（分支整体随节点走）；moveStep 同层换位', () => {
    const steps = cloneSteps(base);
    expect(removeStep(steps, '1')).toBe(true);
    expect(steps).toHaveLength(2);
    const moved = cloneSteps(base);
    expect(moveStep(moved, '0', 1)).toBe(true);
    expect(moved[0].type).toBe('condition');
    expect(moveStep(moved, '0', -1)).toBe(false);
  });

  it('appendIntoBranch：then/else/并行分支尾追加；appendBranch/removeBranch', () => {
    const steps = cloneSteps(base);
    expect(appendIntoBranch(steps, '1', -2, newStep('notify'))).toBe(true);
    expect(steps[1].else).toHaveLength(1);
    const par = parseChainSpec(PARALLEL_YAML).steps;
    expect(appendIntoBranch(par, '0', 1, newStep('tool'))).toBe(true);
    expect(par[0].branches?.[1].steps).toHaveLength(2);
    expect(appendBranch(par, '0', '网络')).toBe(true);
    expect(par[0].branches).toHaveLength(3);
    expect(removeBranch(par, '0', 0)).toBe(true);
    expect(par[0].branches).toHaveLength(2);
  });
});

describe('buildChainGraph', () => {
  it('线性链：start + 节点 + end，flow/join 边齐全，纵坐标单调', () => {
    const g = buildChainGraph(parseChainSpec(TEMPLATE), {});
    expect(g.nodes.map((n) => n.id)).toEqual(['start', '0', '1', '1#then', '1/then/0', '2', 'end']);
    const byId = Object.fromEntries(g.nodes.map((n) => [n.id, n]));
    expect(byId['0'].y).toBeLessThan(byId['1'].y);
    expect(byId['1'].y).toBeLessThan(byId['2'].y);
    expect(g.edges).toContainEqual({ from: 'start', to: '0', label: '', cls: 'flow' });
    expect(g.edges).toContainEqual({ from: '1/then/0', to: '2', label: '', cls: 'join' });
  });

  it('condition：命中边、分支列头标签；空 else 产生带 bend 的未命中旁路弧', () => {
    const g = buildChainGraph(parseChainSpec(TEMPLATE), {});
    expect(g.edges).toContainEqual({ from: '1', to: '1/then/0', label: '', cls: 'then' });
    expect(g.nodes.find((n) => n.id === '1#then')).toMatchObject({ kind: 'branch-label', title: '命中' });
    expect(g.edges).toContainEqual({ from: '1', to: '2', label: '未命中', cls: 'bypass', bend: 132 });
  });

  it('parallel：分支列头带名称，分支边汇流到下一步', () => {
    const g = buildChainGraph(parseChainSpec(PARALLEL_YAML), {});
    expect(g.nodes.find((n) => n.id === '0#branch/0')).toMatchObject({ kind: 'branch-label', title: '磁盘' });
    expect(g.nodes.find((n) => n.id === '0#branch/1')).toMatchObject({ kind: 'branch-label', title: '分支2' });
    expect(g.edges).toContainEqual({ from: '0', to: '0/branch/0/0', label: '', cls: 'branch' });
    expect(g.edges).toContainEqual({ from: '0', to: '0/branch/1/0', label: '', cls: 'branch' });
    expect(g.edges).toContainEqual({ from: '0/branch/0/0', to: '1', label: '', cls: 'join' });
    expect(g.edges).toContainEqual({ from: '0/branch/1/0', to: '1', label: '', cls: 'join' });
  });

  it('校验问题映射标红对应节点；专家名覆盖标题', () => {
    const steps = cloneSteps(parseChainSpec(TEMPLATE).steps);
    steps[0].agent = '';
    const probs = validateChainSteps(steps);
    const g = buildChainGraph({ slug: 's', name: '', description: '', steps }, { problems: probs, expertNames: { 'specialists/io-analysis': 'IO 分析' } });
    expect(g.nodes.find((n) => n.id === '0')?.invalid).toBe(true);
    expect(g.nodes.find((n) => n.id === '1')?.invalid).toBe(false);
  });

  it('replaceStep 原位替换（类型切换语义）', () => {
    const steps = cloneSteps(parseChainSpec(TEMPLATE).steps);
    expect(replaceStep(steps, '1/then/0', newStep('notify'))).toBe(true);
    expect(steps[1].then?.[0].type).toBe('notify');
    expect(steps[1].then).toHaveLength(1);
    expect(replaceStep(steps, 'no/such/path', newStep('notify'))).toBe(false);
  });
});

describe('issuePathOf 校验问题行提取节点路径', () => {
  it('顶层/嵌套/并行分支路径都能提取', () => {
    expect(issuePathOf('steps[2]: agent 节点缺 agent')).toBe('steps[2]');
    expect(issuePathOf('steps[2].then[0]: agent 节点缺 instruction')).toBe('steps[2].then[0]');
    expect(issuePathOf('steps[1].else[3].then[0]: condition 缺 when')).toBe('steps[1].else[3].then[0]');
    expect(issuePathOf('steps[0].branches[1].steps[0]: 并行分支内仅允许 agent/tool')).toBe('steps[0].branches[1].steps[0]');
  });
  it('全局问题与普通文本返回 null', () => {
    expect(issuePathOf('扁平节点总数 15 超上限 12')).toBeNull();
    expect(issuePathOf('随便一句话')).toBeNull();
  });
});

describe('链钉技能（spec 2026-09-30-chain-skill-pin）', () => {
  const BARE = `slug: workflow/custom/pin
steps:
  - agent: specialists/security-assistant
    skill: security-ssh-attack
`;
  const MAPPED = `slug: workflow/custom/pin
steps:
  - agent: specialists/security-assistant
    skill: {name: security-ssh-attack, version: '>=1.0.0'}
    instruction: 补充说明 {{input}}
`;

  it('裸串/映射双形态解析；dump→parse 恒等（映射形态无损往返）', () => {
    const bare = parseChainSpec(BARE);
    expect(bare.steps[0].skill).toBe('security-ssh-attack');
    expect(bare.steps[0].skill_version).toBeUndefined();
    const mapped = parseChainSpec(MAPPED);
    expect(mapped.steps[0].skill).toBe('security-ssh-attack');
    expect(mapped.steps[0].skill_version).toBe('>=1.0.0');
    for (const yaml of [BARE, MAPPED]) {
      const once = parseChainSpec(yaml);
      const twice = parseChainSpec(dumpChainSpec(once));
      expect(twice).toEqual(once);
    }
    // dump 形态：带版本写映射、仅名写裸串
    expect(dumpChainSpec(parseChainSpec(BARE))).toContain('skill: security-ssh-attack');
    expect(dumpChainSpec(parseChainSpec(MAPPED))).toContain("version: '>=1.0.0'");
  });

  it('钉技能豁免 instruction 必填；非 agent 节点带 skill 拒绝（Go 镜像）', () => {
    expect(validateChainSteps([{ type: 'agent', agent: 'specialists/a', skill: 'x-sop' }])).toEqual([]);
    const probs = validateChainSteps([{ type: 'tool', tool: 'ask-ops.check', skill: 'x-sop' }]);
    expect(probs).toContain('steps[0]: skill 仅 agent 节点支持（钉扎技能须有执行者）');
    const noInstr = validateChainSteps([{ type: 'agent', agent: 'specialists/a' }]);
    expect(noInstr).toContain('steps[0]: agent 节点缺 instruction');
  });
});
