// 诊断链 spec 的图模型层（spec 2026-09-18-chain-v2-workflow）：YAML ↔ 步骤树 ↔ DAG
// 拓扑三向转换 + 校验清单 + 树结构编辑。与后端 internal/agents/chain_v2.go 同语义——
// 服务端是唯一法律，这里只是保存前的即时预检（问题文案逐条对齐 Go 版）。
// 节点路径（path）寻址约定："2"=主链第 3 步；"2/then/0"=condition 命中分支第 1 步；
// "3/branch/0/1"=parallel 第 1 分支第 2 步。画布节点 id 与之同源，编辑直达。
import { load, dump } from 'js-yaml';

// ── 步骤树视图模型（镜像 Go ChainStep/ChainWhen/ChainBranch）──
export interface ChainWhenVM {
  field: string;
  op: string;
  value: unknown;
}

export interface ChainBranchVM {
  name?: string;
  steps: ChainStepVM[];
}

export interface ChainStepVM {
  type: string; // ''|agent|tool|condition|approval|notify|execute|parallel（''=agent，v1 兼容）
  agent?: string;
  instruction?: string;
  // agent 节点钉扎技能（spec 2026-09-30-chain-skill-pin）：skill=技能名；skill_version=
  // 可选版本区间（YAML 往返映射形态 {name,version}，仅名=裸串；画布编辑无损保留）。
  skill?: string;
  skill_version?: string;
  tool?: string;
  args?: Record<string, unknown>;
  when?: ChainWhenVM;
  then?: ChainStepVM[];
  else?: ChainStepVM[];
  prompt?: string;
  message?: string;
  reason?: string;
  steps?: string[];
  rollback?: string;
  branches?: ChainBranchVM[];
}

export interface ChainSpecVM {
  slug: string;
  name: string;
  description: string;
  steps: ChainStepVM[];
}

// 节点类型全集（键域单源）：CHAIN_TYPE_META/图标表/面板表都以它为键——新增节点类型
// 在联合类型加一项后，META 漏登记、下游图标表漏配都会编译期报错（此前两表各自枚举
// 七类，漏一处即画布/菜单静默无图标或「未知类型」）。
export type ChainNodeType = 'agent' | 'tool' | 'condition' | 'approval' | 'notify' | 'execute' | 'parallel';

export interface ChainTypeMeta {
  label: string;
  color: string;
  desc: string;
}

// 七类节点元数据：label 术语与后端校验文案同源（平台管理组词汇准确性优先，不人话化）。
export const CHAIN_TYPE_META: Record<ChainNodeType, ChainTypeMeta> = {
  agent: { label: '专家', color: '#5b8ff6', desc: '叶子专家委派' },
  tool: { label: '工具', color: '#36cfc9', desc: '只读 MCP 工具' },
  condition: { label: '条件', color: '#faad14', desc: '确定性分支判定' },
  approval: { label: '闸门', color: '#9254de', desc: '人工审批闸门' },
  notify: { label: '通知', color: '#3fb950', desc: 'IM 通知' },
  execute: { label: '处置', color: '#ff4d4f', desc: '预置命令处置（必过审批）' },
  parallel: { label: '并行', color: '#f759ab', desc: '并发只读子图' },
};

// 动态键访问（YAML 手编的 step.type 可能是任意串）：查表 miss 回 undefined 由调用方兜底。
export function chainTypeMeta(t: string): ChainTypeMeta | undefined {
  return (CHAIN_TYPE_META as Record<string, ChainTypeMeta>)[t];
}

export function stepType(s: ChainStepVM): string {
  return s.type || 'agent';
}

// 扁平节点总数（与 Go FlattenChainSteps 同口径：分支内均计入）。
export function flattenCount(steps: ChainStepVM[]): number {
  let n = 0;
  for (const s of steps) {
    n++;
    const t = stepType(s);
    if (t === 'condition') n += flattenCount(s.then ?? []) + flattenCount(s.else ?? []);
    else if (t === 'parallel') for (const br of s.branches ?? []) n += flattenCount(br.steps ?? []);
  }
  return n;
}

export const CHAIN_NODE_MAX = 12;

// ── YAML ↔ 树 ──

function asRecord(v: unknown): Record<string, unknown> | null {
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

function str(v: unknown): string {
  if (typeof v === 'string') return v;
  if (v === undefined || v === null) return '';
  return String(v);
}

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

// ── 路径寻址与树编辑（约定见文件头注释）──

interface StepLoc {
  list: ChainStepVM[];
  index: number;
}

function locate(steps: ChainStepVM[], path: string): StepLoc | null {
  const segs = path.split('/');
  let list = steps;
  let i = 0;
  while (i < segs.length) {
    const idx = Number(segs[i]);
    if (!Number.isInteger(idx)) return null;
    if (i === segs.length - 1) return { list, index: idx };
    const kind = segs[i + 1];
    const step = list[idx];
    if (!step) return null;
    if (kind === 'then' || kind === 'else') {
      list = step[kind] ?? [];
      i += 2;
    } else if (kind === 'branch') {
      const bi = Number(segs[i + 2]);
      if (!Number.isInteger(bi)) return null;
      list = step.branches?.[bi]?.steps ?? [];
      i += 3;
    } else {
      return null;
    }
  }
  return null;
}

export function getStep(steps: ChainStepVM[], path: string): ChainStepVM | null {
  const loc = locate(steps, path);
  return loc ? (loc.list[loc.index] ?? null) : null;
}

export function insertAfter(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  loc.list.splice(loc.index + 1, 0, node);
  return true;
}

// 向 branch 容器尾追加步骤；branchIdx -1=then、-2=else。
export function appendIntoBranch(steps: ChainStepVM[], path: string, branchIdx: number, node: ChainStepVM): boolean {
  const step = getStep(steps, path);
  if (!step) return false;
  if (branchIdx < 0) {
    const key = branchIdx === -1 ? 'then' : 'else';
    if (!step[key]) step[key] = [];
    step[key]!.push(node);
    return true;
  }
  if (!step.branches?.[branchIdx]) return false;
  step.branches[branchIdx].steps.push(node);
  return true;
}

export function appendBranch(steps: ChainStepVM[], path: string, name?: string): boolean {
  const step = getStep(steps, path);
  if (!step || stepType(step) !== 'parallel') return false;
  if (!step.branches) step.branches = [];
  step.branches.push({ name, steps: [newStep('tool')] });
  return true;
}

export function removeBranch(steps: ChainStepVM[], path: string, branchIdx: number): boolean {
  const step = getStep(steps, path);
  if (!step?.branches?.[branchIdx]) return false;
  step.branches.splice(branchIdx, 1);
  return true;
}

export function removeStep(steps: ChainStepVM[], path: string): boolean {
  const loc = locate(steps, path);
  if (!loc || !loc.list[loc.index]) return false;
  loc.list.splice(loc.index, 1);
  return true;
}

// 原位替换节点（类型切换=该类型出厂值覆写，位置与子路径不漂移）。
export function replaceStep(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc || loc.index >= loc.list.length) return false;
  loc.list[loc.index] = node;
  return true;
}

// 同层内上下移（delta -1 上移 / +1 下移）。
export function moveStep(steps: ChainStepVM[], path: string, delta: -1 | 1): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  const j = loc.index + delta;
  if (j < 0 || j >= loc.list.length) return false;
  [loc.list[loc.index], loc.list[j]] = [loc.list[j], loc.list[loc.index]];
  return true;
}

// 深拷贝（链很小，JSON 往返足够；args 模板值本就是 JSON 可表达的标量）。
export function cloneSteps(steps: ChainStepVM[]): ChainStepVM[] {
  return JSON.parse(JSON.stringify(steps)) as ChainStepVM[];
}

// ── DAG 拓扑布局（自顶向下分层；condition/parallel 分支横向展开）──

export interface DagNodeVM {
  id: string; // 步骤路径或 'start'/'end'
  kind: string; // 节点类型或 start|end
  badge: string; // 类型短标（专家/工具/…）
  title: string;
  sub: string;
  x: number;
  y: number;
  w: number;
  h: number;
  invalid: boolean; // 校验清单命中此节点
}

export interface DagEdgeVM {
  from: string;
  to: string;
  label: string;
  cls: 'flow' | 'then' | 'else' | 'branch' | 'join' | 'bypass';
  bend?: number; // bypass 旁路边的横向弯曲偏移（绕开分支子块，防共线穿节点）
}

export interface DagGraphVM {
  nodes: DagNodeVM[];
  edges: DagEdgeVM[];
  width: number;
  height: number;
}

export const DAG_NODE_W = 208;
export const DAG_NODE_H = 64;
const DAG_GAP_X = 36;
const DAG_GAP_Y = 58;
const DAG_PAD = 24;
const DAG_PILL_H = 32;
const DAG_PILL_W = 148;
const DAG_HEADER_H = 22; // 分支列头标签高（命中/未命中/分支名）

function excerpt(s: string, n = 26): string {
  const t = s.replace(/\s+/g, ' ').trim();
  return t.length > n ? `${t.slice(0, n)}…` : t;
}

function whenText(w: ChainWhenVM): string {
  let v = '';
  if (Array.isArray(w.value)) v = w.value.join('/');
  else if (typeof w.value === 'boolean') v = w.value ? 'true' : 'false';
  else if (w.value !== undefined && w.value !== null) v = String(w.value);
  return `${w.field} ${w.op} ${v}`;
}

export function stepBadgeText(kind: string): string {
  return chainTypeMeta(kind)?.label ?? kind;
}

function stepTexts(s: ChainStepVM, expertNames?: Record<string, string>): { title: string; sub: string } {
  const t = stepType(s);
  switch (t) {
    case 'agent': {
      const slug = s.agent || '（未选专家）';
      const name = expertNames?.[slug];
      const title = name || (slug.includes('/') ? slug.split('/').pop()! : slug);
      // 钉技能时副行优先显示「钉·技能名」（流程确定性一眼可见），指令其次
      const sub = s.skill
        ? `钉·${s.skill}`
        : s.instruction
          ? excerpt(s.instruction)
          : '（缺指令）';
      return { title, sub };
    }
    case 'tool':
      return {
        title: s.tool || '（未选工具）',
        sub: s.args && Object.keys(s.args).length > 0 ? excerpt(Object.keys(s.args).join(' ')) : '只读 MCP 工具',
      };
    case 'condition':
      return { title: s.when ? whenText(s.when) : '（缺 when）', sub: '确定性判定' };
    case 'approval':
      return { title: s.prompt ? excerpt(s.prompt) : '（缺问语）', sub: '人工闸门' };
    case 'notify':
      return { title: s.message ? excerpt(s.message) : '（缺文案）', sub: 'IM 通知' };
    case 'execute': {
      const first = s.steps?.[0] ?? '（缺命令）';
      const more = (s.steps?.length ?? 0) > 1 ? ` 等 ${s.steps!.length} 条` : '';
      return { title: excerpt(`${first}${more}`, 30), sub: s.reason ? excerpt(s.reason) : '预置处置' };
    }
    case 'parallel': {
      const names = (s.branches ?? []).map((b, i) => b.name || `分支${i + 1}`);
      return { title: `${s.branches?.length ?? 0} 路并行`, sub: excerpt(names.join(' · ')) };
    }
    default:
      return { title: `未知类型 ${s.type}`, sub: '' };
  }
}

// 校验问题（Go 文案前缀，嵌套段为 steps[a].steps[b]——Go 路径不含 then/else 段名）
// → 节点路径集合，供画布标红。歧义段按 then 优先、else 兜底落位；并行段显式带 branches[b]；
// 全链级问题（如扁平总数超限）不产出路径。
export function problemNodePaths(problems: string[], steps: ChainStepVM[]): Set<string> {
  const out = new Set<string>();
  const head = /^steps\[(\d+)\]((?:\.steps\[\d+\]|\.branches\[\d+\]\.steps\[\d+\])*)/;
  const segRe = /\.steps\[(\d+)\]|\.branches\[(\d+)\]\.steps\[(\d+)\]/g;
  for (const problem of problems) {
    const m = problem.match(head);
    if (!m) continue;
    let path = m[1];
    let cur: ChainStepVM | undefined = steps[Number(m[1])];
    let mm: RegExpExecArray | null;
    segRe.lastIndex = 0;
    while ((mm = segRe.exec(m[2])) !== null) {
      if (!cur) break;
      if (mm[1] !== undefined) {
        const k = Number(mm[1]);
        if (cur.then && k < cur.then.length) {
          path += `/then/${k}`;
          cur = cur.then[k];
        } else if (cur.else && k < cur.else.length) {
          path += `/else/${k}`;
          cur = cur.else[k];
        } else break;
      } else {
        const b = Number(mm[2]);
        const k = Number(mm[3]);
        path += `/branch/${b}/${k}`;
        cur = cur.branches?.[b]?.steps?.[k];
      }
    }
    out.add(path);
  }
  return out;
}

interface BlockGeom {
  w: number;
  h: number;
  entries: string[]; // 顶部入口节点（承接上一步的汇流边）
  exits: string[]; // 底部出口节点（流向下一步或链终）
  bypass: { id: string; label: string; bend: number }[]; // 空 else 的旁路（condition → 下一步，bend=侧弧偏移）
}

interface LayoutCtx {
  nodes: DagNodeVM[];
  edges: DagEdgeVM[];
  expertNames?: Record<string, string>;
  invalidPaths: Set<string>;
}

// 一个步骤占据的横向宽度（有分支的节点 = 分支块宽度和）。
function stepBlockWidth(s: ChainStepVM): number {
  const t = stepType(s);
  if (t === 'condition') {
    const blocks = [s.then ?? [], s.else ?? []].filter((b) => b.length > 0);
    const sum = blocks.reduce((acc, b) => acc + listWidth(b), 0) + Math.max(0, blocks.length - 1) * DAG_GAP_X;
    return Math.max(DAG_NODE_W, sum);
  }
  if (t === 'parallel') {
    const blocks = (s.branches ?? []).map((b) => b.steps ?? []);
    const sum = blocks.reduce((acc, b) => acc + listWidth(b), 0) + Math.max(0, blocks.length - 1) * DAG_GAP_X;
    return Math.max(DAG_NODE_W, sum);
  }
  return DAG_NODE_W;
}

function listWidth(steps: ChainStepVM[]): number {
  return steps.reduce((acc, s) => Math.max(acc, stepBlockWidth(s)), 0);
}

// 纵向铺开一段步骤序列；extent 为可用横向宽度，节点居中于自己的子树宽度。
// 分支列头（命中/未命中/分支名）作为 branch-label 节点落在各子块顶部，点击选中父节点。
function layoutList(steps: ChainStepVM[], x: number, y: number, extent: number, prefix: string, ctx: LayoutCtx): BlockGeom {
  let cy = y;
  let entries: string[] = [];
  let exits: string[] = [];
  let bypass: { id: string; label: string; bend: number }[] = [];
  steps.forEach((s, i) => {
    const id = prefix ? `${prefix}/${i}` : `${i}`;
    const t = stepType(s);
    const cx = x + extent / 2;
    const texts = stepTexts(s, ctx.expertNames);
    ctx.nodes.push({
      id,
      kind: t,
      badge: stepBadgeText(t),
      title: texts.title,
      sub: texts.sub,
      x: cx - DAG_NODE_W / 2,
      y: cy,
      w: DAG_NODE_W,
      h: DAG_NODE_H,
      invalid: ctx.invalidPaths.has(id),
    });
    for (const e of exits) ctx.edges.push({ from: e, to: id, label: '', cls: 'join' });
    for (const b of bypass) ctx.edges.push({ from: b.id, to: id, label: b.label, cls: 'bypass', bend: b.bend });
    exits = [];
    bypass = [];
    if (entries.length === 0) entries = [id];

    let rowBottom = cy + DAG_NODE_H;
    if (t === 'condition' || t === 'parallel') {
      const children:
        | { steps: ChainStepVM[]; label: string; cls: 'then' | 'else' | 'branch'; headerId: string; bi: number }[]
        | undefined =
        t === 'condition'
          ? [
              { steps: s.then ?? [], label: '命中', cls: 'then' as const, headerId: `${id}#then`, bi: 0 },
              { steps: s.else ?? [], label: '未命中', cls: 'else' as const, headerId: `${id}#else`, bi: 1 },
            ]
          : (s.branches ?? []).map((b, bi) => ({
              steps: b.steps ?? [],
              label: b.name || `分支${bi + 1}`,
              cls: 'branch' as const,
              headerId: `${id}#branch/${bi}`,
              bi,
            }));
      if (children) {
        const nonEmpty = children.filter((c) => c.steps.length > 0);
        const innerW =
          nonEmpty.reduce((acc, c) => acc + listWidth(c.steps), 0) + Math.max(0, nonEmpty.length - 1) * DAG_GAP_X;
        const headerY = cy + DAG_NODE_H + DAG_GAP_Y;
        const childY = headerY + DAG_HEADER_H + 10;
        let childX = x + (extent - innerW) / 2;
        let maxH = 0;
        const childExits: string[] = [];
        for (const c of children) {
          if (c.steps.length === 0) {
            // 空 else = 未命中直通下一步（校验只强制 then 非空，空 else 合法）；
            // 弯曲量取非空子块半宽，保证侧弧绕开分支区域不穿节点
            if (t === 'condition' && c.cls === 'else') {
              const widest = Math.max(0, ...nonEmpty.map((n) => listWidth(n.steps)));
              bypass.push({ id, label: '未命中', bend: widest / 2 + 28 });
            }
            continue;
          }
          ctx.nodes.push({
            id: c.headerId,
            kind: 'branch-label',
            badge: '',
            title: c.label,
            sub: '',
            x: childX + 2,
            y: headerY,
            w: 76,
            h: DAG_HEADER_H,
            invalid: false,
          });
          const cw = listWidth(c.steps);
          const geom = layoutList(c.steps, childX, childY, cw, `${id}/${t === 'condition' ? c.cls : `branch/${c.bi}`}`, ctx);
          for (const e of geom.entries) ctx.edges.push({ from: id, to: e, label: '', cls: c.cls });
          childExits.push(...geom.exits);
          bypass.push(...geom.bypass);
          childX += cw + DAG_GAP_X;
          maxH = Math.max(maxH, DAG_HEADER_H + 10 + geom.h);
        }
        exits = childExits;
        rowBottom = headerY + maxH;
      }
    } else {
      exits = [id];
    }
    cy = rowBottom + DAG_GAP_Y;
  });
  return { w: extent, h: steps.length > 0 ? cy - DAG_GAP_Y - y : 0, entries, exits, bypass };
}

// 步骤树 → 画布拓扑（start/end 端点收拢空 else 旁路与链终汇流）。
export function buildChainGraph(
  spec: ChainSpecVM,
  opts?: { expertNames?: Record<string, string>; problems?: string[] },
): DagGraphVM {
  const invalidPaths = problemNodePaths(opts?.problems ?? [], spec.steps);
  const ctx: LayoutCtx = { nodes: [], edges: [], expertNames: opts?.expertNames, invalidPaths };
  const extent = Math.max(listWidth(spec.steps), DAG_NODE_W);
  const centerX = DAG_PAD + extent / 2;

  ctx.nodes.push({
    id: 'start',
    kind: 'start',
    badge: '',
    title: '触发输入',
    sub: '',
    x: centerX - DAG_PILL_W / 2,
    y: DAG_PAD,
    w: DAG_PILL_W,
    h: DAG_PILL_H,
    invalid: false,
  });
  const rootY = DAG_PAD + DAG_PILL_H + DAG_GAP_Y;
  const geom = layoutList(spec.steps, DAG_PAD, rootY, extent, '', ctx);
  for (const e of geom.entries) ctx.edges.push({ from: 'start', to: e, label: '', cls: 'flow' });

  const endY = rootY + geom.h + DAG_GAP_Y;
  ctx.nodes.push({
    id: 'end',
    kind: 'end',
    badge: '',
    title: '链终',
    sub: '',
    x: centerX - DAG_PILL_W / 2,
    y: endY,
    w: DAG_PILL_W,
    h: DAG_PILL_H,
    invalid: false,
  });
  for (const e of geom.exits) ctx.edges.push({ from: e, to: 'end', label: '', cls: 'join' });
  for (const b of geom.bypass) ctx.edges.push({ from: b.id, to: 'end', label: b.label, cls: 'bypass', bend: b.bend });

  return { nodes: ctx.nodes, edges: ctx.edges, width: extent + DAG_PAD * 2, height: endY + DAG_PILL_H + DAG_PAD };
}
