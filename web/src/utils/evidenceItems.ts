// 证据要点 → X Sources 结构化条目（批次一百六十七）：后端证据行生成侧契约见
// internal/engine/protocol/report_render.go——`- [工具] 解读（关键行：…）（编号：…）`，
// 其中解读文字与两段括号注记均可缺席。可安全解析为 Sources items——报告证据区从
// markdown 墙升级为带工具图标的来源卡列表。
// 解析是纯函数且防御性：`- [工具]` 头部不合形态即返回 null，调用方回落原 markdown
// 渲染（模型自由发挥的证据段不丢信息）。
export interface EvidenceItem {
  key: string;
  tool: string;
  detail: string;
  ref?: string;
}

// 括号注记是全角括号；关键行/编号均可缺席，解读文字吞 `[tool] ` 与首个注记之间的全部。
const EVIDENCE_LINE_RE = /^- \[([^\]]+)\]\s*(.*?)(?:（关键行：(.+?)）)?(?:（编号：([^）]+)）)?\s*$/;

export function parseEvidenceItems(evidence: string | null): EvidenceItem[] | null {
  if (!evidence || !evidence.trim()) return null;
  const lines = evidence
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0 && !/^[-*]?\s*\*{0,2}证据要点\*{0,2}\s*：?$/.test(l));
  if (lines.length === 0) return null;
  const items: EvidenceItem[] = [];
  for (const line of lines) {
    const m = EVIDENCE_LINE_RE.exec(line);
    if (!m) return null; // 头部不合契约即整体回落 markdown 渲染
    const detailParts = [m[2]?.trim(), m[3] ? `关键行：${m[3]}` : ''].filter(Boolean);
    items.push({
      key: m[4] ?? `ev-${items.length + 1}`,
      tool: m[1],
      detail: detailParts.join(' · '),
      ref: m[4],
    });
  }
  return items;
}
