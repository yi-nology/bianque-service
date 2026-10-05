// 弱类型 JSON 宽容解析工具单源：SSE 事件载荷与链 spec YAML 都是弱类型 JSON，wire
// 形状不可全信（后端演进/手工 curl），映射层逐字段取值必须防炸。此前 timeline.ts
// （严格版 str）与 chainGraph.ts（强转版 str）各持一份且语义不同——两个名字都保留，
// 不悄悄统一行为：str 只认 string（事件文本域），strCoerce 把标量转串（YAML 数字
// 端口/布尔等往返无损）。

export function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

export function strCoerce(v: unknown): string {
  if (typeof v === 'string') return v;
  if (v === undefined || v === null) return '';
  return String(v);
}

export function num(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

export function asRecord(v: unknown): Record<string, unknown> | null {
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

// MCP 工具返回信封归一的 JSON 美化（与后端 executors.parseShellResult /
// service.parseProbeResult 同族契约）：字符串值内的字面 \n 还原为真实换行，运维
// 多行输出（journal 片段/防火墙规则/df 表格）可读；观感优先，不再严格 JSON 语法。
export function prettyMultiline(obj: unknown): string {
  return JSON.stringify(obj, null, 2).replace(/\\n/g, '\n');
}
