// 定时任务场景模板（批618，对标 ZCode automationTemplateCatalog 的客户端版）：
// 空态的「从模板开始」——把常见运维心跳沉淀成一键预填草稿。治理零弱化：模板只经
// automationDraftStore 预填表单（AutomationEditView 消费），人工确认后才保存；cron_hint
// 走兼容 cron 面（进编辑页可再切 schedule builder 微调）。
import type { AutomationSuggestDraft } from '../../types/domain';

export interface AutomationTemplate {
  key: string;
  title: string;
  summary: string;
  draft: AutomationSuggestDraft;
}

export const AUTOMATION_TEMPLATES: AutomationTemplate[] = [
  {
    key: 'daily-patrol',
    title: '每日全量巡检',
    summary: '每天 09:00 巡检核心机：负载、磁盘、安全日志',
    draft: {
      title: '每日全量巡检',
      entry: 'patrol',
      input: '执行全量巡检并输出负载、磁盘与安全日志结论',
      host: '',
      cron_hint: '0 9 * * *',
    },
  },
  {
    key: 'weekday-disk',
    title: '工作日下班前磁盘检查',
    summary: '工作日 18:00 查磁盘水位与当日增长',
    draft: {
      title: '工作日下班前磁盘检查',
      entry: 'patrol',
      input: '检查各挂载点磁盘水位与当日增长，超过 80% 给出清理建议',
      host: '',
      cron_hint: '0 18 * * 1-5',
    },
  },
  {
    key: 'weekly-capacity',
    title: '每周容量报告',
    summary: '每周一 09:30 汇总容量与告警趋势',
    draft: {
      title: '每周容量报告',
      entry: 'query',
      input: '汇总本周容量水位、告警与异常趋势，输出周报',
      host: '',
      cron_hint: '30 9 * * 1',
    },
  },
  {
    key: 'halfhour-watermark',
    title: '每 30 分钟水位检查',
    summary: '每 30 分钟检查核心机负载与进程水位',
    draft: {
      title: '每 30 分钟水位检查',
      entry: 'patrol',
      input: '检查负载与关键进程水位，异常时给出处置建议',
      host: '',
      cron_hint: '*/30 * * * *',
    },
  },
];
