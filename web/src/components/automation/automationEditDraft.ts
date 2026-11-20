// 定时任务编辑草稿（批620）：编辑中定时自动存 localStorage，跨页跳走/误关标签后回到
// 编辑页时提示恢复。与画布草稿同一理由（hash 路由跳走即销毁编辑树，拦跳转救不回状态）。
// 草稿覆盖「表单字段 + 调度行三态」（builder/cron/once 的完整状态），恢复=一次性回填。
import { lsGetJSON, lsRemove, lsSetJSON } from '../../utils/localStorage';

export type DraftScheduleMode = 'builder' | 'cron' | 'once';

export interface AutomationScheduleDraft {
  mode: DraftScheduleMode;
  unit?: string;
  interval?: number;
  hour?: number;
  minute?: number;
  weekdays?: number[];
  month_days?: number[];
  months?: number[];
  cron?: string;
  run_at?: string;
}

export interface AutomationEditDraft {
  v: 1;
  savedAt: number;
  form: Record<string, unknown>;
  schedule: AutomationScheduleDraft;
}

const MODES = new Set<string>(['builder', 'cron', 'once']);

export function automationDraftKey(automationId: string | null): string {
  return `bq_automation_draft:${automationId ?? 'new'}`;
}

export function saveAutomationDraft(key: string, draft: AutomationEditDraft): void {
  lsSetJSON(key, draft);
}

export function loadAutomationDraft(key: string): AutomationEditDraft | null {
  const raw = lsGetJSON(key);
  if (!raw || typeof raw !== 'object') return null;
  const d = raw as Partial<AutomationEditDraft>;
  if (d.v !== 1 || !d.form || typeof d.form !== 'object' || !d.schedule || !MODES.has(String(d.schedule.mode))) {
    return null;
  }
  return { v: 1, savedAt: Number(d.savedAt) || 0, form: d.form, schedule: d.schedule as AutomationScheduleDraft };
}

export function clearAutomationDraft(key: string): void {
  lsRemove(key);
}
