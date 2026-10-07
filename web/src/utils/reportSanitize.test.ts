// reportSanitize 单测（批次一百五十七）：夹具取自 215 真实会话 sess-1005-afzbzq9q
// 的泄漏形态（多轮接力模型把组装 prompt 脚手架复述进「现象」字段）。
import { describe, expect, it } from 'vitest';
import { sanitizeReportMd, splitEvidenceSection } from './reportSanitize';

const LEAKY = `## workflow/system-patrol

**现象**：检测对象：localhost。<system-reminder source="conversation_history">
【历史对话】
用户：新版本验收冒烟：看下本机内存与磁盘
【上一轮系统结论】## workflow/system-patrol

**现象**：检测对象：localhost。（上一轮全文……）

**结论**：[ask-ops-qa] 冒烟通过。；[memory-assistant] 分层结论：容器无异常。
</system-reminder>

【本轮用户输入】 你看看cpu 占用呢
【症状标准化】（系统补充，仅供分析参考） 维度: performance
【调度上下文】（结构化补充） 诊断目标: localhost

**结论**：[ask-ops-qa] CPU 侧无瓶颈（load1 0.46，紧张线 18；余量充足）；[memory-assistant] 内存压力显著（swap 77.5%）；[io-storage-analyst] 无 IO 瓶颈（%util≤2.4%）。

**影响范围**：只读判读，无业务影响。`;

describe('sanitizeReportMd', () => {
  it('剥 system-reminder 块与【】骨架段，保留正文与结论', () => {
    const out = sanitizeReportMd(LEAKY);
    expect(out).not.toContain('<system-reminder');
    expect(out).not.toContain('【历史对话】');
    expect(out).not.toContain('【本轮用户输入】');
    expect(out).not.toContain('【症状标准化】');
    expect(out).not.toContain('【调度上下文】');
    expect(out).not.toContain('上一轮全文');
    expect(out).toContain('**现象**：检测对象：localhost。');
    expect(out).toContain('**结论**：[ask-ops-qa] CPU 侧无瓶颈');
    expect(out).toContain('**影响范围**：只读判读，无业务影响。');
  });

  it('多专家结论按 ；[slug] 边界转列表', () => {
    const out = sanitizeReportMd(LEAKY);
    expect(out).toContain('；\n- [memory-assistant]');
    expect(out).toContain('\n- [io-storage-analyst]');
    // 无关的中文分号不受影响
    expect(out).toContain('（load1 0.46，紧张线 18；余量充足）');
  });

  it('无泄漏的正常报告原样通过；未闭合 reminder 兜底剥到串尾', () => {
    const clean = '# 报告\n\n**结论**：正常。';
    expect(sanitizeReportMd(clean)).toBe(clean);
    const unclosed = '**现象**：x。<system-reminder src="a">\n【历史对话】 junk';
    expect(sanitizeReportMd(unclosed)).toBe('**现象**：x。');
  });

  it('行内混排骨架块截断（标记后接正文同段形态）', () => {
    const inline = '**现象**：检测对象：x。【调度上下文】诊断目标: y\n\n**结论**：正常。';
    const out = sanitizeReportMd(inline);
    expect(out).toContain('**现象**：检测对象：x。');
    expect(out).not.toContain('诊断目标: y');
    expect(out).toContain('**结论**：正常。');
  });

  it('膨胀标题降级为粗体段落（整段结论塞进标题行，批次一百五十九）', () => {
    const longTail = 'CPU 处于低水位。'.repeat(10); // ~90 rune
    const md = `## workflow/system-patrol\n\n## 结论：[ask-ops-qa] ${longTail}\n\n**小结**：正常。`;
    const out = sanitizeReportMd(md);
    expect(out).not.toMatch(/^## 结论/m); // 巨型标题不再以 heading 渲染
    expect(out).toContain(`**结论：[ask-ops-qa] ${longTail}**`);
    expect(out).toContain('## workflow/system-patrol'); // 正常短标题保留
    expect(out).toContain('**小结**：正常。');
  });

  it('Setext 下划线中和：错误文案横线行不再把结论段吞成 H2（真机机制勘误）', () => {
    const md = `**结论**：[ask-ops-qa] CPU 侧无瓶颈（判定为「不紧张」）。边界如实说明：exceeds max iterations\n------------------------\nnode path: [node_1, ChatModel]；[io-storage-analyst] 无 IO 瓶颈。\n\n---\n\n**小结**：正常。`;
    const out = sanitizeReportMd(md);
    // 横线行被转义→按字面渲染，结论段保持段落形态
    expect(out).toContain('\\------------------------');
    expect(out).toContain('**结论**：[ask-ops-qa] CPU 侧无瓶颈');
    expect(out).toContain('node path: [node_1, ChatModel]');
    // 空行后的合法水平线不碰
    expect(out).toContain('\n---\n');
  });
});

describe('splitEvidenceSection', () => {
  const md = `**结论**：正常。

**证据要点**：
- [tool_a]（关键行：x=1）（编号：a#E1）
- [tool_b]（关键行：y=2）（编号：a#E2）

**影响范围**：无。`;
  it('切出证据段并计数，前后段完整', () => {
    const r = splitEvidenceSection(md);
    expect(r.pre).toContain('**结论**：正常。');
    expect(r.evidenceCount).toBe(2);
    expect(r.evidence).toContain('[tool_a]');
    expect(r.post).toContain('**影响范围**：无。');
  });
  it('无证据段返回 null', () => {
    expect(splitEvidenceSection('# 报告\n\n正文').evidence).toBeNull();
  });

  // answer 档直答大纲（批次二百一十七）：后端 renderAnswerView 的产物形态。契约锁——
  // 证据段标题字面「证据要点」两形态一致，Go 侧 writeEvidenceBlock 注释与本测试互为
  // 守门，改字面须两侧同批。
  const ANSWER = `## 通用顾问Agent

**结论**：可行，建议分三步走。

**证据要点**：
- [search_knowledge] 站内已有同类案例（关键行：2026-09 案例）（编号：EV-1）

**建议与下一步**：
1. 先备份
2. 灰度切换

**拍板点**：
- 切换窗口需运维确认

**置信度**：medium

**小结**：整体可行。`;

  it('直答大纲无骨架段，净化器原样通过', () => {
    expect(sanitizeReportMd(ANSWER)).toBe(ANSWER);
  });

  it('证据折叠在直答大纲下正确切段：pre=结论，post=建议/拍板点', () => {
    const r = splitEvidenceSection(ANSWER);
    expect(r.pre).toContain('**结论**：可行');
    expect(r.evidenceCount).toBe(1);
    expect(r.evidence).toContain('[search_knowledge]');
    expect(r.post).toContain('**建议与下一步**');
    expect(r.post).toContain('**拍板点**');
    expect(r.post).toContain('**置信度**：medium');
  });
});
