// parse.ts -- YAML text -> VM (both models; dispatch = top-level version).

import { load, dump } from 'js-yaml';

import { asRecord, num, strCoerce as str } from '../coerce';
import type { ChainSpecVM, GraphCaseVM, GraphEdgeVM, GraphNodeVM, GraphWhenVM } from './types';
import { GRAPH_VERSION } from './types';


// 解析链 spec YAML（服务端同结构）。格式错误抛 Error（文案带原始信息）。
//
// 版本分派：顶层 version ≥ 3 ⇒ 图模型（nodes/edges）；否则 ⇒ v2 树模型（steps）。
// 分派口径与后端 agents.ParseChainDefYAML 一致——两源一条法律，漂移无处藏身。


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
  // v2 树模型已随 v3 单模型化退役（批621，用户令「V2 的数据全部作废」）。
  // 显式报错而不是回落空图：静默回落会把「打开旧链」变成「打开一张空图」。
  throw new Error('该工作流是 v2 旧模型（steps 树），已随 v3 单模型化退役——旧数据作废，请在编排链页删除后按 v3 重建');
}

// 顶层 version 取值：数字优先，数字串兜底（YAML 手编写成 "3" 也走图模型，
// 后端 yaml.v3 对字符串会直接报错——这里是前端的宽容面，不改变模型分派结论）。


// isLegacyChainYaml 是否为已退役的 v2 树模型文档（批622：列表标识/入口抑制用）。
// 判据=解析抛「v2 旧模型」错误；其它解析错误（坏 YAML）不算 legacy（那属于要修的问题）。
export function isLegacyChainYaml(yamlText: string): boolean {
  try {
    parseChainSpec(yamlText);
    return false;
  } catch (e) {
    return e instanceof Error && e.message.includes('v2 旧模型');
  }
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
