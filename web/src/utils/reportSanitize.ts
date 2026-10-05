// 报告净化器（批次一百五十七）：多轮接力场景下模型会把组装 prompt 的脚手架原文
// （<system-reminder> 跨轮上下文块、【调度上下文】等结构段）复述进报告字段——
// sess-1005-afzbzq9q「现象」字段实锤。展示层统一净化：打字机/复制/导出全走净化后
// 文本，历史存量报告（已落库、不可再生）同样受益。纯函数，不碰报告语义内容。

// 跨轮脚手架段标识（与 internal/engine 组装侧词表同源：dialogue.go/dispatch.go/
// intent.go——新增骨架标记时两处同步）。
const SCAFFOLD_MARKERS = [
  '【历史对话】',
  '【上一轮系统结论】',
  '【本轮用户输入】',
  '【症状标准化】',
  '【调度上下文】',
  '【此前诊断摘要】',
  '【更早结论】',
] as const;

// system-reminder 块（含未闭合兜底：剥到串尾——闭环缺失时宁多勿漏，骨架不该见于报告）。
const REMINDER_RE = /<system-reminder[^>]*>[\s\S]*?<\/system-reminder>|<system-reminder[^>]*>[\s\S]*$/i;

// 段落是否脚手架：段首（允许前导空白）命中任一骨架标记。
function isScaffoldPara(p: string): boolean {
  const t = p.trimStart();
  return SCAFFOLD_MARKERS.some((m) => t.startsWith(m));
}

// 多专家结论分段：聚合器以 `；` 拼接各专家结论（aggregate.go），`;[slug]` 边界转
// markdown 列表行——数千字单段墙变按专家分条。前瞻限定英文 slug 方括号，中文分号
// 后接普通文本不受影响。
const EXPERT_BOUNDARY_RE = /；(?=\[[a-z][a-z0-9_-]*\])/g;

// ATX 标题行：`#{1,6} text`。
const HEADING_RE = /^(#{1,6})\s+(.+)$/;

// 膨胀标题阈值：正文标题（环节名/字段名）都在 30 rune 内；超过 80 必然是模型把整段
// 结论塞进了标题行（sess-1005-afzbzq9q `## 结论：…` 三千字实锤）——渲染成巨型标题
// 且锚点/目录语义全废。降级为粗体段落，标题文字原样保留。
const BLOATED_HEADING_RUNES = 80;

function demoteBloatedHeadings(md: string): string {
  return md
    .split('\n')
    .map((line) => {
      const m = HEADING_RE.exec(line);
      if (!m || [...m[2]].length <= BLOATED_HEADING_RUNES) return line;
      return `**${m[2].trim()}**`;
    })
    .join('\n');
}

// Setext 下划线中和（批次一百五十九，真机机制勘误）：错误文案自带的长横线行
// （agentrun 失败串 `…exceeds max iterations\n------------------------\nnode path:`）
// 紧跟结论文段时，CommonMark Setext 规则把整段结论吞成 H2——sess-1005-afzbzq9q
// 分享页「三千字标题」的真凶（此前误诊为模型写标题习惯）。转义行首字符使其失去
// 下划线资格、按字面渲染；空行后的 `---`（合法水平线语义）不碰。
function neutralizeSetextUnderlines(md: string): string {
  const lines = md.split('\n');
  for (let i = 1; i < lines.length; i++) {
    if (/^([=-])\1*\s*$/.test(lines[i]) && lines[i - 1].trim() !== '') {
      lines[i] = '\\' + lines[i];
    }
  }
  return lines.join('\n');
}

export function sanitizeReportMd(md: string): string {
  if (!md) return md;
  let out = md.replace(REMINDER_RE, '');
  // 骨架段按空行分段剔除；段内再有标记引导的后缀块（同段混排）一并截掉——
  // 实弹形态：`</system-reminder>` 后紧跟 `【本轮用户输入】…【症状标准化】…【调度上下文】…`
  // 连排一段，其后才是 `**结论**：`。
  out = out
    .split(/\n{2,}/)
    .filter((p) => !isScaffoldPara(p))
    .join('\n\n');
  // 同段混排兜底：行内出现骨架标记时从标记处截断该行（`**现象**：检测对象：localhost。【调度上下文】…`）。
  const markerRe = new RegExp(`(${SCAFFOLD_MARKERS.join('|')})[\\s\\S]*?(?=\\n\\s*\\n|\\n#{1,6}\\s|\\n\\*\\*|$)`, 'g');
  out = out.replace(markerRe, '');
  // 多专家结论分段：聚合器以 `；` 拼接各专家结论（aggregate.go），`;[slug]` 边界转
  // markdown 列表行——数千字单段墙变按专家分条。前瞻限定英文 slug 方括号，中文分号
  // 后接普通文本不受影响。
  out = out.replace(EXPERT_BOUNDARY_RE, '；\n- ');
  // 膨胀标题降级（批次一百五十九）：ATX 长标题习惯的防御性兜底。
  out = demoteBloatedHeadings(out);
  // Setext 下划线中和（批次一百五十九）：错误文案横线行吞结论段成 H2 的真机制修复。
  out = neutralizeSetextUnderlines(out);
  // 净化产生的连续空行收敛（标签/整段剔除后的残留）。
  return out.replace(/\n{3,}/g, '\n\n');
}

// ── 证据要点折叠（ReportCard 专用）：`**证据要点**：` 引导的列表段从主流中切出，
// 默认收起（治 20 行「[工具]（关键行：…）（编号：…）」技术噪声墙）；其余章节照常。
export interface EvidenceSplit {
  pre: string;
  evidence: string | null; // null=无证据段（不渲染折叠）
  evidenceCount: number;
  post: string;
}

export function splitEvidenceSection(md: string): EvidenceSplit {
  const lines = md.split('\n');
  const start = lines.findIndex((l) => /^\s*\*{0,2}证据要点\*{0,2}\s*：?/.test(l));
  if (start < 0) return { pre: md, evidence: null, evidenceCount: 0, post: '' };
  // 证据段终点：下一个字段标记行（**xxx**：）或 markdown 标题行。
  let end = lines.length;
  for (let i = start + 1; i < lines.length; i++) {
    if (/^\s*(\*\*[^*]+\*\*：|#)/.test(lines[i])) {
      end = i;
      break;
    }
  }
  const body = lines.slice(start + 1, end).join('\n').trim();
  const count = (body.match(/^- /gm) || []).length || (body ? 1 : 0);
  const titleLine = lines[start].replace(/^\s*\*{0,2}证据要点\*{0,2}\s*：?/, '').trim();
  const evidenceBody = titleLine ? `${titleLine}\n${body}` : body;
  return {
    pre: lines.slice(0, start).join('\n').trimEnd(),
    evidence: evidenceBody || null,
    evidenceCount: count,
    post: lines.slice(end).join('\n'),
  };
}
