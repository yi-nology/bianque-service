// wire→VM 事件映射投影（批次五百五十六 P3-b task-4d1）。
// 实现体由 utils/timeline/mappers.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = timelineDerived.golden.json。
import type { ApprovalView, SessionView, StepView } from '../../types/api';
import type {
  ClarifyOption,
  CredentialGuideCard,
  IntentSlotView,
  ObservationVM,
  RouteTraceNode,
  UsageDigest,
  WireEvent,
} from '../../types/domain';
import { num, prettyMultiline, str } from '../../utils/coerce';
import { isToolNamed } from '../../utils/toolName';

export function levelOf(ev: WireEvent): 'info' | 'warn' | 'error' {
  return ev.level === 'error' ? 'error' : ev.level === 'warn' ? 'warn' : 'info';
}

// MCP 工具返回信封归一：{"content":[{"type":"text","text":"<内层JSON>"}]} → 剥壳并美化
// 内层 JSON（与后端 executors.parseShellResult / service.parseProbeResult 同族契约）。
// 实弹 2026-09-10：信封转义串直出观测流完全不可读。非契约形态/内层非 JSON 原样返回。
// JSON 美化 + 字符串值内换行还原：JSON.stringify 会把字符串值里的换行转义为字面 \n，
// 运维多行输出（journal 片段/防火墙规则/df 表格）这样展示完全不可读——展示层还原为
// 真实换行（观感优先，不再严格 JSON 语法；真实换行的缩进由调用方容器样式承接）。
export function unwrapToolResult(raw: string): string {
  if (!raw || raw[0] !== '{') return raw;
  try {
    const outer = JSON.parse(raw) as { content?: { text?: unknown }[] };
    const text = outer?.content?.[0]?.text;
    if (typeof text === 'string' && text) {
      try {
        return prettyMultiline(JSON.parse(text));
      } catch {
        return text; // 内层是纯文本（错误说明等）：剥壳保留原文
      }
    }
    return prettyMultiline(outer); // 无信封的合法 JSON：美化透传
  } catch {
    return raw; // 整体非 JSON：原样
  }
}

// 溢出存档提示解析（批次二百九十一，budgetTool 截断提示的前端消费面）：
// retrievable 形态「全文已存档 spill:<名>」→ 定位符（模型凭 read_spill 取回，徽标
// tooltip 透出）；两种形态都含「输出超预算已截断」→ truncated 标记（「已截断」徽标，
// 解释中段省略号从何而来）。解析的是提示文案契约（output.go 单源），文案变更须同步。
export function spillHintOf(output: string): { locator?: string; truncated: boolean } {
  if (!output.includes('输出超预算已截断')) return { truncated: false };
  const m = /spill:([A-Za-z0-9._-]+)/.exec(output);
  return { locator: m?.[1], truncated: true };
}

// run_program 程序体解析（批三百零八，程序卡）：参数 JSON 的 program 字段单独出面——
// 通用 args 原文展示对多行 JS 是噪音。仅 run_program 且解析出非空字符串才给值。
export function programOf(tool: string, args: string): string | undefined {
  // ⭐ 兼容带 server 命名空间的暴露名（mcpkit v0.9.0 起，MCP 工具的暴露名
  // 带 server 前缀）。注：run_program 当前是**平台内置工具**（不经 MCP 池）⇒
  // 名字本就不变；此处改成兼容形态是为了「该判据不依赖工具的归属面」——
  // 万一它日后改为 MCP 工具，这里不会静默失效（静默失效的形态是：
  // 不报错，只是再也提不出程序名）。
  if (!isToolNamed(tool, 'run_program') || !args) return undefined;
  try {
    const parsed = JSON.parse(args) as { program?: unknown };
    const p = parsed.program;
    return typeof p === 'string' && p.trim() ? p : undefined;
  } catch {
    return undefined;
  }
}

// 统一报告形态判定（与后端 protocol.reportKeyRe 快速判据同族）：agent 的最终答复就是
// 报告 JSON 本身，引擎会把它作为 text 事件再发一遍——观测流里原样展示只是 JSON dump
// 噪音（实弹 2026-09-10），报告卡/专家报告已结构化渲染，这里跳过。
export function isReportShaped(text: string): boolean {
  const t = text.trimStart();
  return t.startsWith('{') && t.includes('"agent_name"') && t.includes('"conclusion"') && t.includes('"confidence"');
}

// 观测类事件（思考/中间答复/工具/执行命令）→ 视图模型；与调度器 payload 词表同源。
// 导出给 stepTree 复用（树/流两视图同一语义）。
export function obsFromEvent(ev: WireEvent): ObservationVM | null {
  switch (ev.type) {
    case 'reasoning': {
      const text = str(ev.payload?.text);
      return text
        ? { type: 'thought', agent: str(ev.payload?.agent), text, iteration: num(ev.payload?.iteration) }
        : null;
    }
    case 'text': {
      const text = str(ev.payload?.text);
      if (!text || isReportShaped(text)) return null;
      return { type: 'reply', agent: str(ev.payload?.agent), text, iteration: num(ev.payload?.iteration) };
    }
    case 'tool_call': {
      const args = str(ev.payload?.args);
      return {
        type: 'tool-call',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        args,
        iteration: num(ev.payload?.iteration),
        callId: str(ev.payload?.call_id) || undefined,
        program: programOf(str(ev.payload?.tool), args),
      };
    }
    case 'tool_result': {
      const output = unwrapToolResult(str(ev.payload?.result));
      // spill 徽标数据源双通道（批三百零一）：优先事件结构化字段 payload.spill/
      // spill_truncated（后端从全文解析提示落字段——默认 64KB 预算下提示文本位于
      // ~25.6KB 处被 result 头截 2000 字符吃掉，纯文本解析拿不到）；旧事件无字段
      // 回落提示文本解析（文案契约 internal/spill.TruncHint 同源）。
      const spill =
        ev.payload?.spill_truncated === true
          ? { locator: str(ev.payload?.spill) || undefined, truncated: true }
          : spillHintOf(output);
      return {
        type: 'tool-result',
        agent: str(ev.payload?.agent),
        tool: str(ev.payload?.tool),
        output,
        callId: str(ev.payload?.call_id) || undefined,
        latencyMs: num(ev.payload?.latency_ms),
        spillLocator: spill.locator,
        spillTruncated: spill.truncated || undefined,
      };
    }
    case 'execution_dryrun':
    case 'execution_result':
    case 'execution_error':
      return {
        type: 'execution',
        seq: num(ev.payload?.seq) ?? 0,
        cmd: str(ev.payload?.cmd),
        output: str(ev.payload?.output),
        error: str(ev.payload?.error),
        host: str(ev.payload?.host) || undefined,
      };
    default:
      return null;
  }
}

// llm_usage 事件 → 步骤级用量摘要累加（导出给 stepTree 复用）。
export function usageDigestFromEvent(prev: UsageDigest | undefined, ev: WireEvent): UsageDigest {
  const cost = num(ev.payload?.cost_usd) ?? 0;
  const cached = num(ev.payload?.cached_tokens) ?? 0;
  const d: UsageDigest = {
    prompt: (prev?.prompt ?? 0) + (num(ev.payload?.prompt_tokens) ?? 0),
    completion: (prev?.completion ?? 0) + (num(ev.payload?.completion_tokens) ?? 0),
    calls: (prev?.calls ?? 0) + 1,
  };
  if (cached > 0 || (prev?.cached ?? 0) > 0) {
    d.cached = (prev?.cached ?? 0) + cached;
  }
  if (cost > 0 || (prev?.costUsd ?? 0) > 0) {
    d.costUsd = (prev?.costUsd ?? 0) + cost;
  }
  return d;
}

// 详情未回包/步骤缺失时的占位骨架（step_started payload 至少带 agent）。
export function stubStep(ev: WireEvent): StepView {
  return {
    id: ev.step_id ?? -1,
    agent_slug: str(ev.payload?.agent),
    step_type: 'unknown',
    status: 'running',
    error: '',
    report: '',
    parent_step_id: 0,
    seq: 0,
    depth: num(ev.payload?.depth) ?? 0,
    started_at: '',
    finished_at: '',
  };
}
// approval_requested 的即时占位卡：payload 提供 risk/request_type，全量视图异步补齐。
export function placeholderApproval(ev: WireEvent, session: SessionView): ApprovalView {
  return {
    approval_id: str(ev.payload?.approval_id),
    case_id: session.case_id,
    session_id: session.session_id,
    status: 'pending',
    request_type: str(ev.payload?.request_type),
    risk_level: num(ev.payload?.risk_level) ?? 0,
    decision_note: '',
    llm_risk_assessment: '',
    plan_report: '',
    expires_at: '',
    l4_first_at: undefined,
    decided_by: '',
    decided_at: undefined,
    created_at: '', // 占位：全量视图（approvals 列表/详情）异步补齐真实创建时刻
  };
}

// intent_routed payload.trace[] → 决策树视图模型（后端 scheduler.TraceNode 镜像）。
// 异常形态（非数组/条目缺 label）整棵丢弃——路由卡退化为无树形态，不让坏 payload 炸卡。
export function routeTraceFrom(raw: unknown): RouteTraceNode[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const nodes: RouteTraceNode[] = [];
  for (const n of raw) {
    if (typeof n !== 'object' || n === null) continue;
    const o = n as Record<string, unknown>;
    if (typeof o.label !== 'string' || !o.label) continue;
    nodes.push({
      layer: str(o.layer),
      label: o.label,
      hit: o.hit === true,
      winner: o.winner === true || undefined,
      target: str(o.target) || undefined,
      detail: str(o.detail) || undefined,
    });
  }
  return nodes.length > 0 ? nodes : undefined;
}

// intent_routed payload.slots → 槽位视图（后端 scheduler.Slots 镜像）。
// 坏形态（非对象/条目缺 value）逐条丢弃，不炸卡；空集返回 undefined。
export function slotsFrom(raw: unknown): Record<string, IntentSlotView> | undefined {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return undefined;
  const out: Record<string, IntentSlotView> = {};
  for (const [key, v] of Object.entries(raw as Record<string, unknown>)) {
    if (typeof v !== 'object' || v === null) continue;
    const o = v as Record<string, unknown>;
    if (typeof o.value !== 'string' || !o.value) continue;
    out[key] = { value: o.value, source: str(o.source), evidence: str(o.evidence) || undefined };
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

// intent_routed payload.options[] → 澄清选项视图（后端 scheduler.ClarifyOption 镜像）。
export function clarifyOptionsFrom(raw: unknown): ClarifyOption[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const opts: ClarifyOption[] = [];
  for (const o of raw) {
    if (typeof o !== 'object' || o === null) continue;
    const rec = o as Record<string, unknown>;
    if (typeof rec.label !== 'string' || !rec.label) continue;
    opts.push({ label: rec.label, target: str(rec.target) || undefined });
  }
  return opts.length > 0 ? opts : undefined;
}

// intent_routed payload.guide → 接入引导卡视图（后端 scheduler.GuideCard 镜像，批次一百八十六）。
export function guideFrom(raw: unknown): CredentialGuideCard | undefined {
  if (typeof raw !== 'object' || raw === null) return undefined;
  const rec = raw as Record<string, unknown>;
  if (typeof rec.hint !== 'string' || !rec.hint) return undefined;
  const types: CredentialGuideCard['types'] = [];
  if (Array.isArray(rec.types)) {
    for (const t of rec.types) {
      if (typeof t !== 'object' || t === null) continue;
      const tr = t as Record<string, unknown>;
      if (typeof tr.name !== 'string' || !tr.name) continue;
      types.push({ name: tr.name, title: str(tr.title) || tr.name, category: str(tr.category) || undefined });
    }
  }
  return { input: str(rec.input) || undefined, hint: rec.hint, types };
}
