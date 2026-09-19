// 工作台面术语人话化唯一映射（spec 2026-09-19-console-workbench-simplify）。
// 消费方限工作台组页面与共享组件；平台管理组（专家/技能/MCP/插件/诊断链/配置）不消费——
// 包作者工具的词汇准确性优先，不为人话化让步。
import type { DefaultOptionType } from 'antd/es/select';

// 执行策略四档：label 给 badge/标题（一句话），detail 给选项说明与 Tooltip（语义不减）。
export const POLICY_MODE_PLAIN: Record<string, { label: string; detail: string }> = {
  confirm: { label: '执行前需我确认', detail: '默认档：执行类方案生成审批单，批准后才执行' },
  auto: { label: '低风险自动执行', detail: '低风险（L1/L2）方案系统代批，中高风险仍需审批' },
  plan: { label: '只出方案不执行', detail: '只产出方案与审批单，不实际执行任何命令' },
  full: { label: '仅高危需确认', detail: '中风险及以下（≤L3）系统代批，仅高危（L4）人工双确认' },
};

export function policyModePlain(mode?: string | null): { label: string; detail: string } | null {
  return (mode && POLICY_MODE_PLAIN[mode]) || null;
}

// 新建会话表单的执行策略选项：人话主标签 + 保留风险语义的短注。
export const POLICY_MODE_OPTIONS: DefaultOptionType[] = [
  { value: 'confirm', label: '执行前需我确认（默认）：执行类方案生成审批单' },
  { value: 'auto', label: '低风险自动执行：L1/L2 系统代批，中高风险仍审批' },
  { value: 'plan', label: '只出方案不执行：仅产出方案与审批单' },
  { value: 'full', label: '仅高危需确认：≤L3 系统代批，L4 人工双确认' },
];
