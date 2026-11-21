// 工具结果输出形态分类（批次六百四十，ZCode toolResultDisplay 精神对标）：扁鹊 MCP
// 工具出参多为 JSON（askops 只读命令 `{error,...}` 信封、观测族 get_*、k8sgpt 分析器、
// prom/loki/es 查询、zentao 工单族）——此前一律原文视口（pre），运维读 JSON 墙找字段
// 是「不够易用」的最大单点。分类器只做一件事：这段输出能不能安全当 JSON 结构化渲染。
//
// # 保守判据（宁窄勿吞）
//
// - 首字符非 { / [ 直接 text——unwrapToolResult 已剥 MCP 信封，信封外的裸文本不硬解；
// - JSON.parse 失败 ⇒ text（unwrapToolResult 的 prettyMultiline 对多行字符串字段注入
//   真实换行（展示层还原），那种输出语法上不再合法 JSON ⇒ 原文视口是正确归宿）；
// - parse 成功但非对象/数组（裸标量 "x" / 42）⇒ text——标量没有结构可展示。
// 不做 YAML/日志形态判定：误判代价比收益大（YAML 与多行文本同形），分类只有两档。
export type ToolOutputKind = 'json' | 'text';

// JsonCard 尺寸护栏：超大 JSON（接近 spill 64KB 预算的全量结构）转回原文视口——
// 结构化卡的键值行/迷你表在几百键的载体的可读性反而崩塌，且渲染成本失控。
export const JSON_CARD_MAX_CHARS = 32_000;

export function classifyToolOutput(text: string): ToolOutputKind {
  if (!text) return 'text';
  const t = text.trimStart();
  if (t[0] !== '{' && t[0] !== '[') return 'text';
  if (text.length > JSON_CARD_MAX_CHARS) return 'text';
  try {
    const v: unknown = JSON.parse(text);
    return typeof v === 'object' && v !== null ? 'json' : 'text';
  } catch {
    return 'text';
  }
}

// JsonCard 的两个形状判定（渲染层分派：对象=键值卡，对象数组=迷你表）。
export function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

// 对象数组（记录集）判定：≥1 行且全部成员是对象——迷你表形态的前提。
export function isArrayOfRecords(v: unknown): v is Record<string, unknown>[] {
  return Array.isArray(v) && v.length > 0 && v.every(isRecord);
}
