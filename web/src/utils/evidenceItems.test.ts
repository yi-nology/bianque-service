// 证据条目解析测试：真实生成侧契约（report_render.go）形态解析 / 自由文本回落（批次一百六十七）。
import { describe, expect, it } from 'vitest';
import { parseEvidenceItems } from './evidenceItems';

describe('parseEvidenceItems', () => {
  it('完整契约行：[工具] 解读（关键行：…）（编号：…）', () => {
    const items = parseEvidenceItems(
      '**证据要点**：\n- [tool_a] 采样正常（关键行：x=1）（编号：a#E1）\n- [tool_b] 阈值未触（关键行：y=2）（编号：a#E2）',
    );
    expect(items).toEqual([
      { key: 'a#E1', tool: 'tool_a', detail: '采样正常 · 关键行：x=1', ref: 'a#E1' },
      { key: 'a#E2', tool: 'tool_b', detail: '阈值未触 · 关键行：y=2', ref: 'a#E2' },
    ]);
  });

  it('缺关键行 / 缺解读的形态照常解析', () => {
    const items = parseEvidenceItems('- [tool_a] 只缺关键行（编号：a#E1）\n- [tool_b]（关键行：y=2）');
    expect(items).toEqual([
      { key: 'a#E1', tool: 'tool_a', detail: '只缺关键行', ref: 'a#E1' },
      { key: 'ev-2', tool: 'tool_b', detail: '关键行：y=2', ref: undefined },
    ]);
  });

  it('非 [- [tool]] 头部的自由文本行整体回落 null', () => {
    expect(parseEvidenceItems('- 自由发挥的证据说明，无方头括号')).toBeNull();
    expect(parseEvidenceItems('1. 有编号的列表也不认')).toBeNull();
    expect(parseEvidenceItems('- [tool_a] 合例行\n- 半行[不合')).toBeNull();
  });

  it('空/空段返回 null', () => {
    expect(parseEvidenceItems(null)).toBeNull();
    expect(parseEvidenceItems('')).toBeNull();
    expect(parseEvidenceItems('**证据要点**：')).toBeNull();
  });
});
