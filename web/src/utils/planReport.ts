// plan_report / llm_risk_assessment 安全解析：后端契约是 JSON 串（thrift 无透传类型），
// 兼容历史对象形态与 ```json 围栏（与后端 fenceRe 同语义）；解不出返回 null 由调用方回退原文。
import type { EvidenceVM, PlanReport, RecVM } from '../types/domain';
import { normalizeCharts } from './charts';

const fenceRe = /^\s*```(?:json)?\s*([\s\S]*?)```\s*$/;

function looseParse(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    const m = fenceRe.exec(raw);
    if (m) {
      try {
        return JSON.parse(m[1]);
      } catch {
        /* fallthrough */
      }
    }
  }
  return null;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function strOrUndef(v: unknown): string | undefined {
  return typeof v === 'string' && v !== '' ? v : undefined;
}

function strListOrUndef(v: unknown): string[] | undefined {
  if (!Array.isArray(v)) return undefined;
  const out = v.filter((x): x is string => typeof x === 'string' && x !== '');
  return out.length > 0 ? out : undefined;
}

function evidenceList(v: unknown): EvidenceVM[] | undefined {
  if (!Array.isArray(v)) return undefined;
  const out = v
    .filter((x): x is Record<string, unknown> => x !== null && typeof x === 'object')
    .map((x) => ({ tool: str(x.tool), snippet: str(x.snippet), interpretation: str(x.interpretation) }))
    .filter((x) => x.tool || x.snippet || x.interpretation);
  return out.length > 0 ? out : undefined;
}

function recVM(v: unknown): RecVM | undefined {
  if (v === null || typeof v !== 'object') return undefined;
  const o = v as Record<string, unknown>;
  const steps = strListOrUndef(o.steps) ?? [];
  return {
    action: str(o.action),
    steps,
    requires_execution: o.requires_execution === true,
    requires_approval: o.requires_approval === true,
    change_ref: strOrUndef(o.change_ref),
  };
}

// 判定"像一份报告"：至少有结论/摘要/agent 名之一，避免把任意 JSON 硬解成空壳。
function looksLikeReport(o: Record<string, unknown>): boolean {
  return Boolean(o.conclusion || o.summary || o.agent_name);
}

// stepOrdinalRe 模型自带的步骤编号/列表前缀——与 Go 侧 protocol.stripStepOrdinal 同语义
// （internal/engine/protocol/report_render.go）：结构化 <ol> 渲染统一补号，不剥离会
// 双编号（"1. 1. xxx"）。条件剥离：无前缀步骤原样保留。
const stepOrdinalRe = /^(?:\d{1,3}[.、)）]|[（(]\d{1,3}[)）]|[-*+•])\s*/;

export function stripStepOrdinal(s: string): string {
  return s.trim().replace(stepOrdinalRe, '').trim();
}

// riskLevelOf 从 risk 文本提取 L1-L4 等级（协议形态 "L2"/"L3 中危"）；提不出返回 null
// 由调用方回退纯文本 Tag——自由文本里的散数字（"影响 3 个实例"）不臆断成分级。
export function riskLevelOf(risk: string | undefined): number | null {
  const m = /^L([1-4])\b/i.exec((risk ?? '').trim());
  return m ? Number(m[1]) : null;
}

export function parsePlanReport(raw: unknown): PlanReport | null {
  let obj: unknown = raw;
  if (typeof raw === 'string') {
    if (!raw.trim()) return null;
    obj = looseParse(raw);
  }
  if (obj === null || typeof obj !== 'object' || Array.isArray(obj)) return null;
  const o = obj as Record<string, unknown>;
  if (!looksLikeReport(o)) return null;
  return {
    agent_name: str(o.agent_name),
    domain: str(o.domain),
    symptom: str(o.symptom),
    conclusion: str(o.conclusion),
    evidence: evidenceList(o.evidence),
    charts: normalizeCharts(o.charts),
    impact: strOrUndef(o.impact),
    recommendation: recVM(o.recommendation),
    request_type: strOrUndef(o.request_type),
    risk: strOrUndef(o.risk),
    rollback: strOrUndef(o.rollback),
    rollback_steps: strListOrUndef(o.rollback_steps),
    needs_followup: strListOrUndef(o.needs_followup),
    confidence: str(o.confidence),
    summary: str(o.summary),
    decision: strOrUndef(o.decision),
    executed_steps: strListOrUndef(o.executed_steps),
  };
}

// collectChartsFromSteps 从各环节报告（steps[].report = plan_report JSON）聚合「关键
// 图表」：终态报告卡（ReportCard 纯 Markdown）自身不含图表，图表散落在执行过程的
// 本步结果里——汇总到答案面免钻步骤。去重键 = kind+title+数据指纹（JSON 采样）：
// 同名同数据（多环节重复画同一图）只留首现；同名不同数据（后续环节修正了数据）
// 共存不丢——cap 截断（默认 6）兜底刷屏。解析失败的 report 静默跳过。
export function collectChartsFromSteps(
  steps: { report?: string }[] | undefined,
  cap = 6,
): NonNullable<PlanReport['charts']> {
  const out: NonNullable<PlanReport['charts']> = [];
  if (!steps) return out;
  const seen = new Set<string>();
  for (const s of steps) {
    if (!s.report) continue;
    const parsed = parsePlanReport(s.report);
    for (const c of parsed?.charts ?? []) {
      // 数据指纹：序列化采样（首 160 字符覆盖 items/series 头部数值区；全量序列化
      // 对大 topo 是浪费）。同名图表数据变化（环节修正/更新）时指纹不同 → 共存。
      const raw = JSON.stringify(c);
      const key = `${c.kind}|${c.title ?? ''}|${raw.length}|${raw.slice(0, 160)}`;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(c);
      if (out.length >= cap) return out;
    }
  }
  return out;
}

// currentRoundSteps 当前轮步骤切片（批次一百五十七追加，多轮实测发现）：图表聚合
// 原为全会话口径——澄清/追问等中间轮的报告卡把上一轮图表整包挂上（回答一个澄清
// 问题却弹出四张旧图）。图表按轮归属：只取最后一条用户输入之后开始的环节；无用户
// 输入（回放首屏/首轮之前）取全量。started_at 缺失的步骤保守保留（宁多勿丢）。
export function currentRoundSteps<T extends { started_at?: string | null }>(
  steps: T[],
  events: { type: string; occurred_at: string }[],
): T[] {
  let lastMs = NaN;
  for (const e of events) {
    if (e.type !== 'user_input') continue;
    const t = Date.parse(e.occurred_at);
    if (Number.isFinite(t) && (!Number.isFinite(lastMs) || t > lastMs)) lastMs = t;
  }
  if (!Number.isFinite(lastMs)) return steps;
  return steps.filter((s) => {
    const t = Date.parse(s.started_at || '');
    return !Number.isFinite(t) || t >= lastMs;
  });
}

// 解析失败时的原文兜底：字符串若是 JSON 先美化（风控报告等常为单行串），对象美化打印。
export function rawText(raw: unknown): string {
  if (typeof raw === 'string') {
    const parsed = looseParse(raw);
    if (parsed !== null && typeof parsed === 'object') return JSON.stringify(parsed, null, 2);
    return raw;
  }
  try {
    return JSON.stringify(raw ?? {}, null, 2);
  } catch {
    return String(raw);
  }
}
