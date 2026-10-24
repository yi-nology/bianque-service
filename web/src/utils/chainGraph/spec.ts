// ── YAML ↔ 树 ↔ 图 ──
//
// 两套模型并存（spec 2026-10-22-workflow-orchestration-v3-design §5.1）：
//   - v2 树模型：顶层无 version（steps 嵌套树）——存量模板路径，行为一字不改；
//   - v3 图模型：顶层 version ≥ 3（nodes + edges）——图内核。
// 分派口径与后端 agents.ParseChainDefYAML 一致（顶层 version 是模型闸）。
import { load, dump } from 'js-yaml';

import { asRecord, num, strCoerce as str } from '../coerce';
import {
  CHAIN_NODE_MAX,
  GRAPH_CASE_DEFAULT,
  GRAPH_NODE_ID_RE,
  GRAPH_DEPTH_MAX,
  GRAPH_NODE_MAX,
  GRAPH_NODE_TYPES,
  GRAPH_ON_ERRORS,
  GRAPH_PORT_FAIL,
  GRAPH_PORT_OUT,
  GRAPH_VERSION,
  flattenCount,
  graphEffectiveOnError,
  graphNodeType,
  isGraphSpec,
  stepType,
} from './types';
import type {
  ChainBranchVM,
  ChainSpecVM,
  ChainStepVM,
  ChainWhenVM,
  GraphCaseVM,
  GraphEdgeVM,
  GraphNodeVM,
  GraphWhenVM,
} from './types';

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
//
// 版本分派：顶层 version ≥ 3 ⇒ 图模型（nodes/edges）；否则 ⇒ v2 树模型（steps）。
// 分派口径与后端 agents.ParseChainDefYAML 一致——两源一条法律，漂移无处藏身。
export function parseChainSpec(yaml: string): ChainSpecVM {
  let doc: unknown;
  try {
    doc = load(yaml);
  } catch (e) {
    throw new Error(`YAML 解析失败：${e instanceof Error ? e.message : String(e)}`);
  }
  const o = asRecord(doc);
  if (!o) throw new Error('链定义须是 YAML 映射（slug/steps 等字段）');
  const version = specVersion(o.version);
  if (version >= GRAPH_VERSION) return parseGraphDoc(o, version);
  return { slug: str(o.slug), name: str(o.name), description: str(o.description), steps: toSteps(o.steps) };
}

// 顶层 version 取值：数字优先，数字串兜底（YAML 手编写成 "3" 也走图模型，
// 后端 yaml.v3 对字符串会直接报错——这里是前端的宽容面，不改变模型分派结论）。
function specVersion(v: unknown): number {
  if (typeof v === 'number' && Number.isFinite(v)) return v;
  if (typeof v === 'string') {
    const n = Number(v.trim());
    if (Number.isInteger(n)) return n;
  }
  return 0;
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
// 图模型（version ≥ 3）走图序列化：键序与 Go GraphDef/GraphNode/GraphEdge 一致。
export function dumpChainSpec(spec: ChainSpecVM): string {
  if (isGraphSpec(spec)) return dumpGraphDoc(spec);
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
      { type: 'notify', message: '工作流完成' },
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

// ── 图模型（v3）：YAML ↔ 图 ──

function toStrList(v: unknown): string[] {
  if (!Array.isArray(v)) return [];
  return v.map((x) => str(x));
}

function parseGraphDoc(o: Record<string, unknown>, version: number): ChainSpecVM {
  return {
    slug: str(o.slug),
    name: str(o.name),
    description: str(o.description),
    version,
    route_priority: str(o.route_priority),
    route_group: str(o.route_group),
    route_keywords: toStrList(o.route_keywords),
    symptoms: toStrList(o.symptoms),
    route_desc: str(o.route_desc),
    nodes: toGraphNodes(o.nodes),
    edges: toGraphEdges(o.edges),
    steps: [],
  };
}

function toGraphNodes(v: unknown): GraphNodeVM[] {
  if (!Array.isArray(v)) return [];
  return v.map((raw) => {
    const o = asRecord(raw);
    // type 解析即归一（缺省 agent，与 Go GraphNodeType 同口径）——归一后往返稳定
    const n: GraphNodeVM = { id: str(o?.id), type: str(o?.type) || 'agent' };
    if (!o) return n;
    if (o.title !== undefined) n.title = str(o.title);
    if (o.agent !== undefined) n.agent = str(o.agent);
    if (o.instruction !== undefined) n.instruction = str(o.instruction);
    // 钉扎技能双形态：裸串=仅名；映射 {name,version} 取名与区间（画布编辑无损往返）
    if (typeof o.skill === 'string') {
      n.skill = o.skill;
    } else if (o.skill !== undefined && o.skill !== null) {
      const sk = asRecord(o.skill);
      if (sk) {
        n.skill = str(sk.name);
        if (sk.version !== undefined) n.skill_version = str(sk.version);
      }
    }
    if (o.tool !== undefined) n.tool = str(o.tool);
    if (o.args !== undefined) {
      const args = asRecord(o.args);
      if (args) n.args = { ...args };
    }
    if (o.cases !== undefined) n.cases = toGraphCases(o.cases);
    if (o.prompt !== undefined) n.prompt = str(o.prompt);
    if (o.message !== undefined) n.message = str(o.message);
    if (o.reason !== undefined) n.reason = str(o.reason);
    if (o.steps !== undefined && Array.isArray(o.steps)) n.steps = o.steps.map((c) => str(c));
    if (o.rollback !== undefined) n.rollback = str(o.rollback);
    if (o.on_error !== undefined) n.on_error = str(o.on_error);
    // default_value：Go 侧 any，nil（缺省/null）⇒ 缺；false/0/"" 都是有效值
    if (o.default_value !== undefined && o.default_value !== null) n.default_value = o.default_value;
    if (o.retry !== undefined && o.retry !== null) {
      const r = asRecord(o.retry);
      if (r) n.retry = { max_attempts: num(r.max_attempts) ?? 0, backoff_ms: num(r.backoff_ms) ?? 0 };
    }
    if (o.timeout_sec !== undefined) n.timeout_sec = num(o.timeout_sec) ?? 0;
    return n;
  });
}

function toGraphCases(v: unknown): GraphCaseVM[] {
  if (!Array.isArray(v)) return [];
  return v.map((raw) => {
    const o = asRecord(raw);
    const c: GraphCaseVM = { id: str(o?.id) };
    const w = asRecord(o?.when);
    if (w) c.when = { field: str(w.field), op: str(w.op), value: w.value };
    return c;
  });
}

function toGraphEdges(v: unknown): GraphEdgeVM[] {
  if (!Array.isArray(v)) return [];
  return v.map((raw) => {
    const o = asRecord(raw);
    const e: GraphEdgeVM = { from: str(o?.from), to: str(o?.to) };
    if (o && o.port !== undefined) e.port = str(o.port);
    return e;
  });
}

function dumpGraphDoc(spec: ChainSpecVM): string {
  const doc: Record<string, unknown> = { slug: spec.slug };
  if (spec.name) doc.name = spec.name;
  if (spec.description) doc.description = spec.description;
  doc.version = spec.version ?? GRAPH_VERSION;
  if (spec.route_priority) doc.route_priority = spec.route_priority;
  if (spec.route_group) doc.route_group = spec.route_group;
  if (spec.route_keywords?.length) doc.route_keywords = spec.route_keywords;
  if (spec.symptoms?.length) doc.symptoms = spec.symptoms;
  if (spec.route_desc) doc.route_desc = spec.route_desc;
  doc.nodes = (spec.nodes ?? []).map(dumpGraphNode);
  doc.edges = (spec.edges ?? []).map(dumpGraphEdge);
  return dump(doc, { indent: 2, lineWidth: 120, noRefs: true });
}

// 节点回写：**键存在即落盘**（undefined=缺省）——「解析→回写→再解析」恒等，
// 且不丢用户在 YAML 面手写的字段（不按类型裁剪，避免静默吞字段）。
function dumpGraphNode(n: GraphNodeVM): Record<string, unknown> {
  const out: Record<string, unknown> = { id: n.id };
  const t = graphNodeType(n);
  if (t !== 'agent') out.type = t; // agent 是缺省类型，省略（与 v2 同风格）
  if (n.title !== undefined) out.title = n.title;
  if (n.agent !== undefined) out.agent = n.agent;
  if (n.instruction !== undefined) out.instruction = n.instruction;
  if (n.skill !== undefined) out.skill = n.skill_version ? { name: n.skill, version: n.skill_version } : n.skill;
  if (n.tool !== undefined) out.tool = n.tool;
  if (n.args !== undefined) out.args = n.args;
  if (n.cases !== undefined) out.cases = n.cases.map(dumpGraphCase);
  if (n.prompt !== undefined) out.prompt = n.prompt;
  if (n.message !== undefined) out.message = n.message;
  if (n.reason !== undefined) out.reason = n.reason;
  if (n.steps !== undefined) out.steps = n.steps;
  if (n.rollback !== undefined) out.rollback = n.rollback;
  if (n.on_error !== undefined) out.on_error = n.on_error;
  if (n.default_value !== undefined) out.default_value = n.default_value;
  if (n.retry !== undefined) out.retry = { max_attempts: n.retry.max_attempts, backoff_ms: n.retry.backoff_ms };
  if (n.timeout_sec !== undefined) out.timeout_sec = n.timeout_sec;
  return out;
}

function dumpGraphCase(c: GraphCaseVM): Record<string, unknown> {
  const out: Record<string, unknown> = { id: c.id };
  if (c.when !== undefined) {
    const w: Record<string, unknown> = { field: c.when.field, op: c.when.op };
    if (c.when.value !== undefined) w.value = c.when.value;
    out.when = w;
  }
  return out;
}

function dumpGraphEdge(e: GraphEdgeVM): Record<string, unknown> {
  const out: Record<string, unknown> = { from: e.from, to: e.to };
  if (e.port !== undefined) out.port = e.port;
  return out;
}

// 新图节点出厂值（插入即基本成形；未选专家/工具由校验清单红字提示补齐）。
export function newGraphNode(type: string, id: string): GraphNodeVM {
  const base: GraphNodeVM = { id, type };
  switch (type) {
    case 'agent':
      return { ...base, agent: '', instruction: '处理 {{sys.input}}' };
    case 'tool':
      return { ...base, tool: '' };
    case 'condition':
      // 必有 default 兜底 case（Go GraphCaseDefault）——出厂即合法骨架
      return {
        ...base,
        cases: [
          { id: 'low', when: { field: 'confidence', op: 'eq', value: 'low' } },
          { id: GRAPH_CASE_DEFAULT },
        ],
      };
    case 'approval':
      return { ...base, prompt: '是否继续执行？' };
    case 'notify':
      return { ...base, message: '工作流完成' };
    case 'execute':
      return { ...base, reason: '恢复处置', steps: [''], rollback: '' };
    default:
      return { ...base, type: 'agent', agent: '', instruction: '处理 {{sys.input}}' };
  }
}

// 图模型新链出厂模板（v3：一条「分析 → 条件闸 → 通知」的最小合法图）。
export function templateGraphSpec(slug: string, name: string, description: string): ChainSpecVM {
  return {
    slug,
    name,
    description,
    version: GRAPH_VERSION,
    route_priority: '',
    route_group: '',
    route_keywords: [],
    symptoms: [],
    route_desc: '',
    nodes: [
      // ⚠️ agent 必须**有值**：空 agent 会被校验判「agent 节点缺 agent」⇒
      // 新建链点保存仍被拒（批次四百二十一）。给平台自带的通用专家
      // （platform/generalist 在 _shared 包里 ⇒ 生产必有）⇒ 出厂模板**零问题**、
      // 新建即可保存；用户可自行改成别的专家。
      { id: 'n1', type: 'agent', agent: 'platform/generalist', instruction: '针对 {{sys.input}} 做分析' },
      {
        id: 'n2',
        type: 'condition',
        cases: [
          { id: 'low', when: { field: 'n1.output.confidence', op: 'eq', value: 'low' } },
          { id: GRAPH_CASE_DEFAULT },
        ],
      },
      { id: 'n3', type: 'approval', prompt: '自动分析置信度不足，是否继续深度诊断？' },
      { id: 'n4', type: 'notify', message: '工作流完成：{{n1.output.summary}}' },
    ],
    edges: [
      { from: 'n1', to: 'n2' },
      { from: 'n2', port: 'low', to: 'n3' },
      { from: 'n2', port: GRAPH_CASE_DEFAULT, to: 'n4' },
      { from: 'n3', to: 'n4' },
    ],
    steps: [],
  };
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

// ── 图模型校验清单（Go agents.ValidateGraph 镜像，问题文案逐字对齐）──
//
// 规则清单见 spec §5.2；服务端与控制台共用一条法律（后端是唯一法律，这里是保存前预检）。
// 文案逐条对齐 internal/agents/graph_v3.go 的 ValidateGraph / validateGraphNode。

// Go %q 的等价引号（普通标识符下与 Go 逐字一致；控制字符按 Go 惯例转义）。
function goQuote(s: string): string {
  return `"${s.replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/\n/g, '\\n').replace(/\t/g, '\\t')}"`;
}

// 兼容占位与遗留判定域（Go graphLegacyVars）：单段名不带节点作用域，语义按 v2 遗留
// 规则解析。模板占位 = input/host/summary/followups；v2 三个固定判定域 =
// confidence/has_exec_advice/keyword（图模型当 sugar 保留，与变量路径不混淆——
// 变量路径必含点）。这两族都**不是节点 id**，判定域校验必须先排除它们。
const GRAPH_LEGACY_VARS = new Set([
  'input',
  'host',
  'summary',
  'followups',
  'confidence',
  'has_exec_advice',
  'keyword',
]);

// 模板变量引用（Go varRefRe / ParseVarRefs）：{{ 路径 }}，路径段点分隔。
const VAR_REF_RE = /\{\{([^{}]+)\}\}/g;

export interface VarRefVM {
  raw: string; // 原始内文（去空白）
  path: string[]; // 点分路径段
}

export function parseVarRefs(tpl: string): VarRefVM[] {
  const out: VarRefVM[] = [];
  const re = new RegExp(VAR_REF_RE.source, 'g');
  let m: RegExpExecArray | null;
  while ((m = re.exec(tpl)) !== null) {
    const raw = m[1].trim();
    if (raw === '') continue;
    out.push({ raw, path: raw.split('.').map((s) => s.trim()) });
  }
  return out;
}

// 节点内全部模板引用（Go graphNodeVarRefs：instruction/message/prompt/reason/rollback/args）。
function graphNodeVarRefs(n: GraphNodeVM): VarRefVM[] {
  const refs: VarRefVM[] = [];
  refs.push(...parseVarRefs(n.instruction ?? ''));
  refs.push(...parseVarRefs(n.message ?? ''));
  refs.push(...parseVarRefs(n.prompt ?? ''));
  refs.push(...parseVarRefs(n.reason ?? ''));
  refs.push(...parseVarRefs(n.rollback ?? ''));
  // Go 侧遍历 map 顺序随机——这里按键排序，保证问题清单顺序确定（内容不变）
  for (const k of Object.keys(n.args ?? {}).sort()) {
    const v = (n.args ?? {})[k];
    if (typeof v === 'string') refs.push(...parseVarRefs(v));
  }
  return refs;
}

// 每个节点的祖先集（Go graphAncestors：自身不算；环图下结果无意义——环已单独报错）。
function graphAncestors(edges: GraphEdgeVM[], byID: Map<string, GraphNodeVM>): Map<string, Set<string>> {
  const anc = new Map<string, Set<string>>();
  for (const id of byID.keys()) anc.set(id, new Set<string>());
  let changed = true;
  while (changed) {
    changed = false;
    for (const e of edges) {
      const target = anc.get(e.to);
      if (!target) continue;
      if (!target.has(e.from)) {
        target.add(e.from);
        changed = true;
      }
      for (const a of anc.get(e.from) ?? []) {
        if (!target.has(a)) {
          target.add(a);
          changed = true;
        }
      }
    }
  }
  return anc;
}

// 环检测（Go graphCycleNodes：Kahn 拓扑；返回残余入度>0 的节点序列，已排序）。
function graphCycleNodes(nodes: GraphNodeVM[], edges: GraphEdgeVM[]): string[] {
  const indeg = new Map<string, number>();
  const adj = new Map<string, string[]>();
  for (const n of nodes) indeg.set(n.id, 0);
  for (const e of edges) {
    if (!indeg.has(e.from)) continue;
    if (!indeg.has(e.to)) continue;
    const list = adj.get(e.from) ?? [];
    list.push(e.to);
    adj.set(e.from, list);
    indeg.set(e.to, (indeg.get(e.to) ?? 0) + 1);
  }
  const queue = [...indeg.entries()].filter(([, d]) => d === 0).map(([id]) => id).sort();
  let seen = 0;
  while (queue.length > 0) {
    const cur = queue.shift() as string;
    seen++;
    for (const nxt of adj.get(cur) ?? []) {
      const d = (indeg.get(nxt) ?? 0) - 1;
      indeg.set(nxt, d);
      if (d === 0) {
        queue.push(nxt);
        queue.sort();
      }
    }
  }
  if (seen === indeg.size) return [];
  return [...indeg.entries()].filter(([, d]) => d > 0).map(([id]) => id).sort();
}

// 图的层数（拓扑深度）= 从入口到最深节点的**最长路径**节点数（Go graphDepth）。
//
// ⚠️ 环图上无定义（最长路径不存在）⇒ 返回 0（由环检测单独报错，深度不重复报）。
// 口径与执行期的波次调度一致（wave 逐层推进 ⇒ 层数 = 最长路径）——两侧口径必须
// 一致，否则「保存说 16 层、运行按 5 层腰斩」。
function graphDepth(nodes: GraphNodeVM[], edges: GraphEdgeVM[]): number {
  const indeg = new Map<string, number>();
  const adj = new Map<string, string[]>();
  for (const n of nodes) indeg.set(n.id, 0);
  for (const e of edges) {
    if (!indeg.has(e.from)) continue;
    if (!indeg.has(e.to)) continue;
    const list = adj.get(e.from) ?? [];
    list.push(e.to);
    adj.set(e.from, list);
    indeg.set(e.to, (indeg.get(e.to) ?? 0) + 1);
  }
  let queue = [...indeg.entries()].filter(([, d]) => d === 0).map(([id]) => id).sort();
  let removed = 0;
  let depth = 0;
  while (queue.length > 0) {
    depth++;
    const next: string[] = [];
    for (const cur of queue) {
      removed++;
      for (const nxt of adj.get(cur) ?? []) {
        const d = (indeg.get(nxt) ?? 0) - 1;
        indeg.set(nxt, d);
        if (d === 0) next.push(nxt);
      }
    }
    next.sort();
    queue = next;
  }
  if (removed !== indeg.size) return 0; // 有环 ⇒ 深度无定义
  return depth;
}

// 入口节点（Go graphRoots：无入边者，按 id 排序）。
function graphRoots(edges: GraphEdgeVM[], byID: Map<string, GraphNodeVM>): string[] {
  const inDeg = new Map<string, number>();
  for (const e of edges) inDeg.set(e.to, (inDeg.get(e.to) ?? 0) + 1);
  const roots: string[] = [];
  for (const id of byID.keys()) if ((inDeg.get(id) ?? 0) === 0) roots.push(id);
  return roots.sort();
}

// 从入口出发的可达集（Go graphReachable）。
function graphReachable(edges: GraphEdgeVM[], roots: string[]): Set<string> {
  const adj = new Map<string, string[]>();
  for (const e of edges) {
    const list = adj.get(e.from) ?? [];
    list.push(e.to);
    adj.set(e.from, list);
  }
  const reach = new Set<string>(roots);
  const queue = [...roots];
  while (queue.length > 0) {
    const cur = queue.shift() as string;
    for (const nxt of adj.get(cur) ?? []) {
      if (!reach.has(nxt)) {
        reach.add(nxt);
        queue.push(nxt);
      }
    }
  }
  return reach;
}

// 图模型条件判定域合法性（Go ValidateGraphWhen）：
// field 含 "." ⇒ 变量路径（op 走通用词表）；不含 "." ⇒ v2 短名 sugar（受限词表）。
export function validateGraphWhen(w: GraphWhenVM): string {
  if (!w.field) return '判定域缺 field';
  if (!w.field.includes('.')) return validateChainWhen(w);
  switch (w.op) {
    case 'eq':
    case 'ne':
    case 'in':
    case 'contains':
      return '';
    default:
      return `变量路径判定域只支持 eq/ne/in/contains（实际 ${goQuote(w.op)}）`;
  }
}

// 单节点字段校验（Go validateGraphNode：规则与文案逐字同款）。
export function validateGraphNode(n: GraphNodeVM, at: string): string[] {
  const probs: string[] = [];
  const t = graphNodeType(n);
  if (t !== 'agent' && n.skill !== undefined) probs.push(`${at}: skill 仅 agent 节点支持（钉扎技能须有执行者）`);
  switch (t) {
    case 'agent':
      if (!n.agent) probs.push(`${at}: agent 节点缺 agent`);
      else if (n.agent.startsWith('workflow/') || n.agent === 'ops-scheduler')
        probs.push(`${at}: 链步骤只能是叶子专家（禁 engine/workflow/ 前缀，治理闭环由平台衔接）`);
      // 钉技能时 instruction 可留空（技能即指令）
      if (!n.instruction && n.skill === undefined) probs.push(`${at}: agent 节点缺 instruction`);
      if (n.skill !== undefined && !n.skill) probs.push(`${at}: agent 节点 skill 缺 name`);
      break;
    case 'tool':
      if (!n.tool) probs.push(`${at}: tool 节点缺 tool（MCP 工具真名）`);
      break;
    case 'condition': {
      const cases = n.cases ?? [];
      if (cases.length === 0) probs.push(`${at}: condition 缺 cases（至少一条判定分支）`);
      let hasDefault = false;
      const seen = new Set<string>();
      for (const c of cases) {
        if (!c.id) {
          probs.push(`${at}: condition 存在缺 id 的 case`);
          continue;
        }
        if (seen.has(c.id)) probs.push(`${at}: condition case id ${goQuote(c.id)} 重复`);
        seen.add(c.id);
        if (c.id === GRAPH_CASE_DEFAULT) {
          hasDefault = true;
          continue;
        }
        if (c.when === undefined) {
          probs.push(`${at}: condition case ${goQuote(c.id)} 缺 when`);
          continue;
        }
        const p = validateGraphWhen(c.when);
        if (p) probs.push(`${at}: case ${goQuote(c.id)}: ${p}`);
      }
      if (cases.length > 0 && !hasDefault)
        probs.push(`${at}: condition 缺 default case（必须有兜底分支，否则条件不命中时无路可走）`);
      break;
    }
    case 'approval':
      if (!n.prompt) probs.push(`${at}: approval 缺 prompt（闸门问语）`);
      break;
    case 'notify':
      if (!n.message) probs.push(`${at}: notify 缺 message`);
      break;
    case 'execute': {
      if (!(n.reason ?? '').trim()) probs.push(`${at}: execute 缺 reason（处置理由，审批卡/审计人读）`);
      const steps = n.steps ?? [];
      if (steps.length === 0) probs.push(`${at}: execute 缺 steps（预置命令至少一条）`);
      steps.forEach((cmd, j) => {
        if (!cmd.trim()) probs.push(`${at}: steps[${j}] 为空命令`);
      });
      break;
    }
    default:
      probs.push(`${at}: 非法节点类型 ${goQuote(n.type)}（${GRAPH_NODE_TYPES.join('|')}）`);
  }
  // 错误策略与重试
  const eff = graphEffectiveOnError(n);
  if (!GRAPH_ON_ERRORS.includes(eff as (typeof GRAPH_ON_ERRORS)[number]))
    probs.push(`${at}: 非法 on_error ${goQuote(n.on_error ?? '')}（${GRAPH_ON_ERRORS.join('|')}）`);
  if (eff === 'default-value' && n.default_value === undefined)
    probs.push(`${at}: on_error=default-value 但缺 default_value`);
  if (n.retry) {
    if (n.retry.max_attempts < 1) probs.push(`${at}: retry.max_attempts 至少 1`);
    if (n.retry.max_attempts > 5) probs.push(`${at}: retry.max_attempts 上限 5（再多是配置事故不是容错设计）`);
    if (n.retry.backoff_ms < 0) probs.push(`${at}: retry.backoff_ms 不能为负`);
  }
  if ((n.timeout_sec ?? 0) < 0) probs.push(`${at}: timeout_sec 不能为负`);
  return probs;
}

// 图模型全量校验（Go ValidateGraph 镜像；问题清单顺序与 Go 一致）。
export function validateGraph(nodes: GraphNodeVM[], edges: GraphEdgeVM[]): string[] {
  const probs: string[] = [];
  // 节点索引
  const byID = new Map<string, GraphNodeVM>();
  nodes.forEach((n, i) => {
    const at = `nodes[${i}]`;
    if (!n.id) {
      probs.push(`${at}: 节点缺 id`);
      return;
    }
    if (!GRAPH_NODE_ID_RE.test(n.id))
      probs.push(`${at}: 节点 id ${goQuote(n.id)} 非法（只允许字母数字下划线连字符，1~64 字符）`);
    if (byID.has(n.id)) {
      probs.push(`${at}: 节点 id ${goQuote(n.id)} 重复`);
      return;
    }
    byID.set(n.id, n);
  });
  // 节点字段
  nodes.forEach((n, i) => {
    const at = n.id ? `nodes[${i}](${n.id})` : `nodes[${i}]`;
    probs.push(...validateGraphNode(n, at));
  });
  // 边：悬空边 / 自环
  const portEdges = new Map<string, Map<string, number>>();
  edges.forEach((e, i) => {
    const at = `edges[${i}]`;
    if (!e.from || !e.to) {
      probs.push(`${at}: 边缺 from/to`);
      return;
    }
    if (!byID.has(e.from)) probs.push(`${at}: 边源节点 ${goQuote(e.from)} 不存在`);
    if (!byID.has(e.to)) probs.push(`${at}: 边目标节点 ${goQuote(e.to)} 不存在`);
    if (e.from === e.to) probs.push(`${at}: 边自环（${goQuote(e.from)} → ${goQuote(e.to)}）`);
    const port = e.port || GRAPH_PORT_OUT;
    const byPort = portEdges.get(e.from) ?? new Map<string, number>();
    byPort.set(port, (byPort.get(port) ?? 0) + 1);
    portEdges.set(e.from, byPort);
  });
  // 端口合法性：condition 节点的边 port 必须命中某个 case id
  nodes.forEach((n, i) => {
    if (graphNodeType(n) !== 'condition') return;
    const at = `nodes[${i}](${n.id})`;
    const caseIDs = new Set((n.cases ?? []).map((c) => c.id));
    const ports = portEdges.get(n.id);
    if (!ports) return;
    // Go 侧遍历 map 顺序随机——这里按端口名排序，保证问题清单顺序确定（内容不变）
    for (const port of [...ports.keys()].sort()) {
      if (port === GRAPH_PORT_OUT || port === GRAPH_PORT_FAIL) continue; // out/fail 是通用端口
      if (!caseIDs.has(port))
        probs.push(`${at}: 出边端口 ${goQuote(port)} 未命中任何 case（可用 case: ${graphCaseIDs(n.cases ?? []).join(', ')}）`);
    }
  });
  // 死边族校验（批次四百二十，Go 侧 validateGraphDeadEdges 镜像）：
  // 运行期永不激活的边 ⇒ AND 汇聚不满足 ⇒ 下游 skip ⇒ **链静默截断**
  // （没有 error、没有 abort、终报显示「跑完了」）。三类：
  //   1. on_error=fail-branch 的节点没有 fail 出边；
  //   2. condition 的某个 case 没有出边；
  //   3. 端口写错（非 condition 节点带 case 端口 / condition 节点带 out 端口）。
  // 文案带边下标（edges[i]）——控制台靠这个前缀把问题定位到具体那条边。
  probs.push(...validateGraphDeadEdges(nodes, edges, portEdges));
  // 「不同 case 汇入同一节点」校验（批次四百三十一，Go 侧 validateGraphCaseMerge
  // 镜像）：AND 汇聚要求**全部**入边激活，而**未命中的 case 的出边永不激活**
  // ⇒ 两 case 汇入同一下游 ⇒ 该节点永远等不齐 ⇒ 运行期**静默截断**。
  probs.push(...validateGraphCaseMerge(nodes, edges, byID));
  // 环检测（Kahn 拓扑）
  const cyc = graphCycleNodes(nodes, edges);
  if (cyc.length > 0)
    probs.push(`图存在环：${cyc.join(' → ')}（链不接受回边——条件回边/重试环见路线 R5 独立批次）`);
  // 入口节点：⚠️ **允许多个**（批次四百三十一，用户拍板方案 B）：多个无入边节点 =
  // 并行起跑，正是 v2「链首 parallel」的图模型表达。
  // ⭐ 牙口未削弱：从「入口必须唯一」换成「**每个节点都必须从某个入口可达**」
  // （可达性本就从**全部** roots 出发）⇒ 孤立节点/不可达分支照样报。
  const roots = graphRoots(edges, byID);
  if (roots.length === 0) probs.push('图无入口节点（至少要有一个无入边的节点）');
  // 可达性
  const reachable = graphReachable(edges, roots);
  nodes.forEach((n, i) => {
    if (!n.id) return;
    if (!reachable.has(n.id)) probs.push(`nodes[${i}](${n.id}): 节点不可达（与任何入口都不连通）`);
  });
  // 变量引用可解析
  probs.push(...validateGraphVarRefs(nodes, edges, byID));
  // 节点预算
  if (nodes.length > GRAPH_NODE_MAX) probs.push(`节点总数 ${nodes.length} 超上限 ${GRAPH_NODE_MAX}`);
  // 层数（拓扑深度）预算（批次四百二十，Go 侧镜像）：校验期此前完全没有 ⇒
  // 一张 17 层的合法图能存能过校验、运行到第 17 波才被腰斩（「保存零提示、
  // 运行被腰斩」的隐形失败）。
  const depth = graphDepth(nodes, edges);
  if (depth > GRAPH_DEPTH_MAX) probs.push(`图层数（最长路径）${depth} 超上限 ${GRAPH_DEPTH_MAX}`);
  return probs;
}

// 变量引用可解析性校验（Go validateGraphVarRefs）：
// 引用的首段若是节点 id，则该节点必须存在，且必须是引用者的上游。
function validateGraphVarRefs(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  byID: Map<string, GraphNodeVM>,
): string[] {
  const probs: string[] = [];
  const anc = graphAncestors(edges, byID);
  nodes.forEach((n, i) => {
    const at = `nodes[${i}](${n.id})`;
    for (const ref of graphNodeVarRefs(n)) {
      const head = ref.path[0];
      if (!head || head === 'sys' || GRAPH_LEGACY_VARS.has(head)) continue;
      if (!byID.has(head)) {
        probs.push(`${at}: 变量 {{${ref.raw}}} 引用了不存在的节点 ${goQuote(head)}`);
        continue;
      }
      if (head === n.id) {
        probs.push(`${at}: 变量 {{${ref.raw}}} 引用了节点自身（自引用无意义）`);
        continue;
      }
      if (!anc.get(n.id)?.has(head))
        probs.push(
          `${at}: 变量 {{${ref.raw}}} 引用了非上游节点 ${goQuote(head)}（并行分支之间不可直接引用，请经汇聚节点取值）`,
        );
    }
    for (const c of n.cases ?? []) {
      if (!c.when?.field) continue;
      const head = c.when.field.split('.')[0];
      if (!head || head === 'sys' || GRAPH_LEGACY_VARS.has(head)) continue;
      if (!byID.has(head)) {
        probs.push(`${at}: case ${goQuote(c.id)} 判定域 ${goQuote(c.when.field)} 引用了不存在的节点 ${goQuote(head)}`);
        continue;
      }
      if (!anc.get(n.id)?.has(head))
        probs.push(`${at}: case ${goQuote(c.id)} 判定域 ${goQuote(c.when.field)} 引用了非上游节点 ${goQuote(head)}`);
    }
  });
  return probs;
}

// 死边族校验（批次四百二十）——Go 侧 validateGraphDeadEdges 的镜像。
//
// 死边 = **运行期永不激活的边**：分支表达在边上（edge.port），端口没人监听
// ⇒ 该边永不激活 ⇒ AND 汇聚判定不满足 ⇒ 下游节点被 skip ⇒ 链**静默截断**
// （没有 error、没有 abort、终报显示「跑完了」）。
//
// ⭐ 校验期该拦的没拦，等于把一个当场就能说清的问题推到运行期变成「什么都没发生」。
// 三类：fail-branch 无 fail 出边 / case 无出边 / 端口写错。
//
// 文案与 Go 侧**逐字一致**（两源一条法律：Go internal/agents/graph_v3.go
// 的 validateGraphDeadEdges）——文案漂了没人知道，故判据逐字比对。
// 「不同 case 的出边不得汇入同一节点」校验（批次四百三十一；Go 侧
// validateGraphCaseMerge 镜像）。
//
// ⭐ 判据：节点**多条入边 = AND 汇聚**（等**全部**上游激活）+ **未命中的 case
// 其出边永不激活** ⇒ 同一节点被两个不同 case 指向 ⇒ 至少一条入边永不激活 ⇒
// 该节点永远等不齐 ⇒ 运行期被 skip ⇒ **静默截断**。
//
// 互斥口径：**(condition 节点, case id) 是一个「激活组」**——同组多条出边一起
// 激活（安全）；不同组互斥（一个 condition 只命中一个 case）。
// ⚠️ 普通节点的 out 边不参与（那表达的是条件分流，不是缺陷）；fail 端口同理。
function validateGraphCaseMerge(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  byID: Map<string, GraphNodeVM>,
): string[] {
  const probs: string[] = [];
  // 目标节点 → 激活组集合（"condID/caseID"）
  const groups = new Map<string, Set<string>>();
  edges.forEach((e) => {
    const from = byID.get(e.from);
    if (!from || graphNodeType(from) !== 'condition') return;
    const port = e.port || GRAPH_PORT_OUT;
    if (port === GRAPH_PORT_OUT || port === GRAPH_PORT_FAIL) return; // 非 case 端口
    let g = groups.get(e.to);
    if (!g) {
      g = new Set<string>();
      groups.set(e.to, g);
    }
    g.add(`${e.from}/${port}`);
  });
  const reported = new Set<string>();
  edges.forEach((e, i) => {
    const g = groups.get(e.to);
    if (!g || g.size < 2 || reported.has(e.to)) return;
    const keys = [...g].sort();
    reported.add(e.to);
    probs.push(
      `edges[${i}](${e.from}→${e.to}): 不同 case 的出边汇入同一节点 ${e.to}（激活组 ${keys[0]} 与 ${keys[1]}）——` +
        `AND 汇聚要求全部入边激活，而未命中的 case 的出边永不激活 ⇒ 该节点永远等不齐` +
        `（静默截断）；请让每个 case 指向各自的下游`,
    );
  });
  return probs;
}

function validateGraphDeadEdges(
  nodes: GraphNodeVM[],
  edges: GraphEdgeVM[],
  portEdges: Map<string, Map<string, number>>,
): string[] {
  const probs: string[] = [];
  // 端口 → 边下标（端口非法类问题要点名「哪条边」）。
  const portEdgeIdx = new Map<string, Map<string, number>>();
  edges.forEach((e, i) => {
    if (!e.from) return;
    const port = e.port || GRAPH_PORT_OUT;
    const byPort = portEdgeIdx.get(e.from) ?? new Map<string, number>();
    if (!byPort.has(port)) byPort.set(port, i);
    portEdgeIdx.set(e.from, byPort);
  });
  nodes.forEach((n, i) => {
    if (!n.id) return;
    const at = `nodes[${i}](${n.id})`;
    const ports = portEdges.get(n.id);
    const isCond = graphNodeType(n) === 'condition';
    const idxOf = (port: string): number => portEdgeIdx.get(n.id)?.get(port) ?? 0;

    // 规则 3a：非 condition 节点的端口只能是 out / fail。
    if (!isCond && ports) {
      for (const port of [...ports.keys()].sort()) {
        if (port === GRAPH_PORT_OUT || port === GRAPH_PORT_FAIL) continue;
        probs.push(
          `edges[${idxOf(port)}]: ${at} 不是 condition 节点，出边端口 ${goQuote(port)} 永远不会被激活（可用端口: out、fail）`,
        );
      }
    }

    // 规则 1：fail-branch 节点必须有 fail 出边。
    if (graphEffectiveOnError(n) === 'fail-branch' && (ports?.get(GRAPH_PORT_FAIL) ?? 0) === 0) {
      probs.push(
        `${at}: on_error=fail-branch 但没有 fail 出边（该分支运行期无人监听，链会静默截断；请补一条 port=fail 的出边或改用其他错误策略）`,
      );
    }

    // 规则 2：condition 的每个 case 至少一条出边。
    if (isCond) {
      for (const c of n.cases ?? []) {
        if (!c.id) continue;
        if ((ports?.get(c.id) ?? 0) === 0) {
          probs.push(
            `${at}: case ${goQuote(c.id)} 无出边（该分支运行期无人监听，链会静默截断；请补一条 port=${c.id} 的出边）`,
          );
        }
      }
      // 规则 3b：condition 节点不能用 out 端口（运行期只激活命中的 case id）。
      if ((ports?.get(GRAPH_PORT_OUT) ?? 0) > 0) {
        probs.push(
          `edges[${idxOf(GRAPH_PORT_OUT)}]: ${at} 是 condition 节点，出边端口 ${goQuote(GRAPH_PORT_OUT)} 永远不会被激活（condition 按命中的 case id 出边；可用端口: 各 case id）`,
        );
      }
    }
  });
  return probs;
}

// case id 列表（Go graphCaseIDs：排序后逗号分隔，校验文案用）。
function graphCaseIDs(cases: GraphCaseVM[]): string[] {
  return cases.map((c) => c.id).sort();
}

// 图模型文档级校验入口（编辑器/画布用）。
export function validateGraphSpec(spec: ChainSpecVM): string[] {
  return validateGraph(spec.nodes ?? [], spec.edges ?? []);
}

// 校验问题行 → 节点 id（"nodes[2](n3): ..." → "n3"），供清单点击定位画布节点。
export function graphIssueNodeId(issue: string): string | null {
  const m = /^nodes\[\d+\]\(([^)]*)\)/.exec(issue);
  return m ? m[1] : null;
}

// 校验问题行 → 边下标（"edges[1]: ..." → 1），供清单点击定位画布边。
export function graphIssueEdgeIndex(issue: string): number | null {
  const m = /^edges\[(\d+)\]/.exec(issue);
  return m ? Number(m[1]) : null;
}

