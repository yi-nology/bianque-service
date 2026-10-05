// ── YAML ↔ 树 ──
import { load, dump } from 'js-yaml';

import { asRecord, strCoerce as str } from '../coerce';
import { CHAIN_NODE_MAX, flattenCount, stepType } from './types';
import type { ChainBranchVM, ChainSpecVM, ChainStepVM, ChainWhenVM } from './types';

function toSteps(v: unknown): ChainStepVM[] {
  if (!Array.isArray(v)) return [];
  return v.map((raw) => {
    const o = asRecord(raw);
    const s: ChainStepVM = { type: str(o?.type) };
    if (o) {
      if (o.agent !== undefined) s.agent = str(o.agent);
      if (o.instruction !== undefined) s.instruction = str(o.instruction);
      // 钉扎技能双形态：裸串=仅名；映射 {name,version} 取名与区间（画布编辑无损往返）
      if (typeof o.skill === 'string') {
        s.skill = o.skill;
      } else {
        const sk = asRecord(o.skill);
        if (sk) {
          s.skill = str(sk.name);
          if (sk.version !== undefined) s.skill_version = str(sk.version);
        }
      }
      if (o.tool !== undefined) s.tool = str(o.tool);
      if (o.args !== undefined) {
        const args = asRecord(o.args);
        if (args) s.args = { ...args };
      }
      if (o.prompt !== undefined) s.prompt = str(o.prompt);
      if (o.message !== undefined) s.message = str(o.message);
      if (o.reason !== undefined) s.reason = str(o.reason);
      if (o.rollback !== undefined) s.rollback = str(o.rollback);
      if (Array.isArray(o.steps)) s.steps = o.steps.map((c) => str(c));
      const w = asRecord(o.when);
      if (w) s.when = { field: str(w.field), op: str(w.op), value: w.value };
      if (o.then !== undefined) s.then = toSteps(o.then);
      if (o.else !== undefined) s.else = toSteps(o.else);
      if (Array.isArray(o.branches)) {
        s.branches = o.branches.map((b) => {
          const bo = asRecord(b);
          const br: ChainBranchVM = { steps: toSteps(bo?.steps) };
          if (bo?.name !== undefined) br.name = str(bo.name);
          return br;
        });
      }
    }
    return s;
  });
}

// 解析链 spec YAML（服务端同结构）。格式错误抛 Error（文案带原始信息）。
export function parseChainSpec(yaml: string): ChainSpecVM {
  let doc: unknown;
  try {
    doc = load(yaml);
  } catch (e) {
    throw new Error(`YAML 解析失败：${e instanceof Error ? e.message : String(e)}`);
  }
  const o = asRecord(doc);
  if (!o) throw new Error('链定义须是 YAML 映射（slug/steps 等字段）');
  return { slug: str(o.slug), name: str(o.name), description: str(o.description), steps: toSteps(o.steps) };
}

function dumpWhen(w: ChainWhenVM): Record<string, unknown> {
  const out: Record<string, unknown> = { field: w.field, op: w.op };
  if (w.value !== undefined) out.value = w.value;
  return out;
}

function dumpSteps(steps: ChainStepVM[]): Record<string, unknown>[] {
  return steps.map((s) => {
    const t = stepType(s);
    const out: Record<string, unknown> = {};
    if (t !== 'agent') out.type = t;
    if (t === 'agent') {
      if (s.agent) out.agent = s.agent;
      if (s.skill) out.skill = s.skill_version ? { name: s.skill, version: s.skill_version } : s.skill;
      if (s.instruction) out.instruction = s.instruction;
    } else if (t === 'tool') {
      if (s.tool) out.tool = s.tool;
      if (s.args && Object.keys(s.args).length > 0) out.args = s.args;
    } else if (t === 'condition') {
      if (s.when) out.when = dumpWhen(s.when);
      out.then = dumpSteps(s.then ?? []);
      if (s.else && s.else.length > 0) out.else = dumpSteps(s.else);
    } else if (t === 'approval') {
      if (s.prompt) out.prompt = s.prompt;
    } else if (t === 'notify') {
      if (s.message) out.message = s.message;
    } else if (t === 'execute') {
      if (s.reason) out.reason = s.reason;
      if (s.steps && s.steps.length > 0) out.steps = s.steps;
      if (s.rollback) out.rollback = s.rollback;
    } else if (t === 'parallel') {
      out.branches = (s.branches ?? []).map((b) => {
        const bo: Record<string, unknown> = {};
        if (b.name) bo.name = b.name;
        bo.steps = dumpSteps(b.steps ?? []);
        return bo;
      });
    }
    return out;
  });
}

// 序列化回 YAML（键序与 Go ChainStep 字段注释一致；agent 节点省略 type 与 v1 风格同）。
export function dumpChainSpec(spec: ChainSpecVM): string {
  const doc: Record<string, unknown> = { slug: spec.slug };
  if (spec.name) doc.name = spec.name;
  if (spec.description) doc.description = spec.description;
  doc.steps = dumpSteps(spec.steps);
  return dump(doc, { indent: 2, lineWidth: 120, noRefs: true });
}

// 新链初始内容（新建入口默认：分析 → 低置信闸门 → 通知，画布开箱即示例）。
export function templateChainSpec(slug: string, name: string, description: string): ChainSpecVM {
  return {
    slug,
    name,
    description,
    steps: [
      { type: 'agent', agent: '', instruction: '针对 {{input}} 做分析' },
      {
        type: 'condition',
        when: { field: 'confidence', op: 'eq', value: 'low' },
        then: [{ type: 'approval', prompt: '自动分析置信度不足，是否继续深度诊断？' }],
        else: [],
      },
      { type: 'notify', message: '诊断链完成' },
    ],
  };
}

// 新节点出厂值：插入即基本成形（未选专家/工具由校验清单红字提示补齐）。
export function newStep(type: string): ChainStepVM {
  switch (type) {
    case 'agent':
      return { type: 'agent', agent: '', instruction: '处理 {{input}}' };
    case 'tool':
      return { type: 'tool', tool: '' };
    case 'condition':
      return { type: 'condition', when: { field: 'confidence', op: 'eq', value: 'low' }, then: [newStep('agent')], else: [] };
    case 'approval':
      return { type: 'approval', prompt: '是否继续执行？' };
    case 'notify':
      return { type: 'notify', message: '链执行完成' };
    case 'execute':
      return { type: 'execute', reason: '恢复处置', steps: [''], rollback: '' };
    case 'parallel':
      return {
        type: 'parallel',
        branches: [
          { name: '磁盘', steps: [newStep('tool')] },
          { name: '内存', steps: [newStep('tool')] },
        ],
      };
    default:
      return newStep('agent');
  }
}

// ── 校验清单（Go ValidateChainSteps 镜像，路径格式逐字对齐：steps[2].then[0]）──

export function validateChainSteps(steps: ChainStepVM[]): string[] {
  const probs: string[] = [];
  const walk = (ss: ChainStepVM[], path: string): void => {
    ss.forEach((s, i) => {
      const at = `${path}steps[${i}]`;
      if (stepType(s) !== 'agent' && s.skill) probs.push(`${at}: skill 仅 agent 节点支持（钉扎技能须有执行者）`);
      switch (stepType(s)) {
        case 'agent':
          if (!s.agent) probs.push(`${at}: agent 节点缺 agent`);
          else if (s.agent.startsWith('workflow/') || s.agent === 'ops-scheduler')
            probs.push(`${at}: 链步骤只能是叶子专家（禁 engine/workflow/ 前缀，治理闭环由平台衔接）`);
          // 钉技能时 instruction 可留空（技能即指令）；文案与后端逐字对齐
          if (!s.instruction && !s.skill) probs.push(`${at}: agent 节点缺 instruction`);
          break;
        case 'tool':
          if (!s.tool) probs.push(`${at}: tool 节点缺 tool（MCP 工具真名）`);
          break;
        case 'condition': {
          if (!s.when) probs.push(`${at}: condition 缺 when`);
          else {
            const p = validateChainWhen(s.when);
            if (p) probs.push(`${at}: ${p}`);
          }
          if (!s.then || s.then.length === 0) probs.push(`${at}: condition 缺 then（至少一条命中路径）`);
          walk(s.then ?? [], `${at}.`);
          walk(s.else ?? [], `${at}.`);
          break;
        }
        case 'approval':
          if (!s.prompt) probs.push(`${at}: approval 缺 prompt（闸门问语）`);
          break;
        case 'notify':
          if (!s.message) probs.push(`${at}: notify 缺 message`);
          break;
        case 'execute': {
          if (!s.reason?.trim()) probs.push(`${at}: execute 缺 reason（处置理由，审批卡/审计人读）`);
          if (!s.steps || s.steps.length === 0) probs.push(`${at}: execute 缺 steps（预置命令至少一条）`);
          (s.steps ?? []).forEach((cmd, j) => {
            if (!cmd.trim()) probs.push(`${at}: steps[${j}] 为空命令`);
          });
          break;
        }
        case 'parallel': {
          if (!s.branches || s.branches.length < 2) probs.push(`${at}: parallel 至少两个分支`);
          (s.branches ?? []).forEach((br, bi) => {
            (br.steps ?? []).forEach((bs, si) => {
              const t = stepType(bs);
              if (t !== 'agent' && t !== 'tool')
                probs.push(`${at}.branches[${bi}].steps[${si}]: 并行分支内仅允许 agent/tool（"${t}" 须串行）`);
            });
          });
          break;
        }
        default:
          probs.push(`${at}: 非法节点类型 "${s.type}"（agent|tool|condition|approval|notify|execute|parallel）`);
      }
    });
  };
  walk(steps, '');
  const n = flattenCount(steps);
  if (n > CHAIN_NODE_MAX) probs.push(`扁平节点总数 ${n} 超上限 ${CHAIN_NODE_MAX}`);
  return probs;
}

function validateChainWhen(w: ChainWhenVM): string {
  switch (w.field) {
    case 'confidence':
      if (!['eq', 'ne', 'in'].includes(w.op)) return 'confidence 只支持 eq/ne/in';
      break;
    case 'has_exec_advice':
      if (w.op !== 'eq') return 'has_exec_advice 只支持 eq（value true/false）';
      break;
    case 'keyword':
      if (w.op !== 'contains') return 'keyword 只支持 contains（value 字符串列表）';
      break;
    default:
      return `非法 when.field "${w.field}"（confidence|has_exec_advice|keyword）`;
  }
  return '';
}

// 校验问题行 → 节点路径前缀（"steps[2].then[0]: agent 缺 instruction" → "steps[2].then[0]"），
// 供校验清单点击定位画布节点；无路径前缀的全局问题（如节点总数超限）返回 null。
export function issuePathOf(issue: string): string | null {
  const m = /^steps\[\d+\](?:\.(?:then|else|branches|steps)\[\d+\])*/.exec(issue);
  return m ? m[0] : null;
}
