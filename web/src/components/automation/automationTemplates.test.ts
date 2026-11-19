// 定时任务模板目录（批618）：数据完整性与可预填性——每条模板必须能被编辑页直接消费
// （标题/指令/cron_hint 非空 + cron_hint 能被 describeCron 人话化 + entry 在词表内）。
import { describe, expect, it } from 'vitest';
import { AUTOMATION_TEMPLATES } from './automationTemplates';
import { describeCron } from '../../utils/cron';

const ENTRIES = new Set(['patrol', 'incident', 'query', 'chain']);

describe('AUTOMATION_TEMPLATES', () => {
  it('至少 4 条模板，key/title 唯一', () => {
    expect(AUTOMATION_TEMPLATES.length).toBeGreaterThanOrEqual(4);
    expect(new Set(AUTOMATION_TEMPLATES.map((t) => t.key)).size).toBe(AUTOMATION_TEMPLATES.length);
    expect(new Set(AUTOMATION_TEMPLATES.map((t) => t.title)).size).toBe(AUTOMATION_TEMPLATES.length);
  });

  it('每条草稿字段完整且 entry 在词表内', () => {
    for (const t of AUTOMATION_TEMPLATES) {
      expect(t.title.trim()).not.toBe('');
      expect(t.summary.trim()).not.toBe('');
      expect(t.draft.title.trim()).not.toBe('');
      expect(t.draft.input.trim()).not.toBe('');
      expect(t.draft.cron_hint.trim()).not.toBe('');
      expect(ENTRIES.has(t.draft.entry)).toBe(true);
    }
  });

  it('每条 cron_hint 都能被 describeCron 人话化（模板卡片显示有兜底也算过，但首选人话）', () => {
    for (const t of AUTOMATION_TEMPLATES) {
      // 人话化失败时卡片会回落原串（describeCron 返回 null）——但模板是精选场景，
      // 全部应命中 describeCron 的常见模式；不命中说明写了非典型 cron，需要复核。
      expect(describeCron(t.draft.cron_hint), t.draft.cron_hint).not.toBeNull();
    }
  });
});