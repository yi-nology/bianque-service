// dump.ts -- VM -> YAML text (both models; round-trip with parse.ts).

import { load, dump } from 'js-yaml';

import { asRecord, num, strCoerce as str } from '../coerce';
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
