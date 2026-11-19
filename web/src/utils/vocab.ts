// 工作台面术语人话化唯一映射（spec 2026-09-20-workbench-round2）。
// 消费分级：工作台组页面**强制**走词表；共享组件**建议**走；平台管理组
// （专家/技能/MCP/插件/工作流编排器/配置）不消费——包作者工具的词汇准确性优先，
// 不为人话化让步（批次二十六裁定沿用）。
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

// 入口三型：报障/巡检/查询。此前查询一词三译（发起弹窗「查询」vs 自动化页「问询」），
// 以发起弹窗口径统一；未知值回落原值（调用方自定空值兜底）。
// chain（批次一百七十二）：entry=chain 会话在定时任务/时间线等处的展示名随产品词正名。
export const ENTRY_PLAIN: Record<string, string> = {
  incident: '报障',
  patrol: '巡检',
  query: '查询',
  chain: '工作流',
};

export function entryPlain(entry?: string | null, fallback = ''): string {
  if (!entry) return fallback;
  return ENTRY_PLAIN[entry] ?? entry;
}

// 告警→工作流路由规则状态（批次一百七十二收编单源：链面总览与触发器抽屉共用；
// 批次二百零三起 /chains/routes 读 DB 规则（事件源页管理为唯一规则源），status 服务端校验）。
export const CHAIN_ROUTE_STATUS: Record<string, { color: string; label: string }> = {
  enabled: { color: 'green', label: '启用' },
  pack: { color: 'blue', label: '包链' },
  disabled: { color: 'gold', label: '停用·回落' },
  missing: { color: 'red', label: '链缺失·回落' },
};

// 审批操作类型：request_type 是开放枚举（专家自由填，见 heal-plan.md），已知值映射、
// 未知回落原值。**L4 双确认短语必须保持原值**（后端按原值校验，见 ApprovalCard）——
// 人话仅用于展示位，原值进 Tooltip。
export const REQUEST_TYPE_PLAIN: Record<string, string> = {
  kill: '终止进程',
  restart: '重启服务',
  kill_and_restart: '终止并重启',
  tune: '参数调优',
  package_install: '安装软件包',
  upgrade: '升级',
  delete: '删除文件',
  fsck: '磁盘修复',
  mcp_tool: 'Agent 工具调用', // P2：包声明写工具经审批代执行
  ask_user: '向你提问', // 批次二百五十一：审批中心列表等非卡面人话化（QuestionCard 自带标签）
};

export function requestTypePlain(t?: string | null, fallback = ''): string {
  if (!t) return fallback;
  return REQUEST_TYPE_PLAIN[t] ?? t;
}

// 自动化到点运行状态（AutomationsView 运行历史列）。
export const RUN_STATUS_TAG: Record<string, { color: string; label: string }> = {
  created: { color: 'green', label: '已建会话' },
  skipped_overlap: { color: 'orange', label: '跳过·重叠' },
  failed_enqueue: { color: 'red', label: '触发失败' },
  run_pending: { color: 'default', label: '处理中' },
};

// 定时任务生命周期四态（批608 状态单源 + 批610 卡片列表 Segmented/状态胶囊）：
// active 绿 / paused 橙 / completed 默认 / failed 红（enabled 只是兼容读面，判定只认 status）。
export const AUTOMATION_STATUS_TAG: Record<string, { color: string; label: string }> = {
  active: { color: 'green', label: '运行中' },
  paused: { color: 'orange', label: '已暂停' },
  completed: { color: 'default', label: '已完结' },
  failed: { color: 'red', label: '失败' },
};

// 定时任务运行 outcome（批608 FR-12 会话终态回写；空=未回写）：succeeded 绿 /
// failed 红 / needs_review 橙——编辑页 History tab 胶囊词表。
export const AUTOMATION_OUTCOME_TAG: Record<string, { color: string; label: string }> = {
  succeeded: { color: 'green', label: '成功' },
  failed: { color: 'red', label: '失败' },
  needs_review: { color: 'orange', label: '待复核' },
};

// 结论合议立场（VerdictCard 时间线卡 / ReportCard 报告尾部裁决区块同词表）。
export const VERDICT_STANCE_META: Record<string, { color: string; label: string }> = {
  adopt: { color: 'green', label: '采信' },
  dispute: { color: 'orange', label: '存疑' },
  reject: { color: 'red', label: '否决' },
};

// 结论合议触发门（批次一百三十一：verdict_judged payload.trigger 人话化；未知值不渲染）。
export const VERDICT_TRIGGER_META: Record<string, string> = {
  action_conflict: '建议互斥',
  confidence_split: '置信度分裂',
  low_confidence: '低置信',
  semantic_conflict: '同型异标',
  benign_conflict: '处置与无恙矛盾',
  actionable_no_conflict: '无分歧·带建议',
  no_conflict_signal: '无分歧信号',
  single_source: '单源',
};

// 结论合议校准钳制标记（批次一百二十八引擎侧 calibration 字段人话化）。
export const VERDICT_CALIBRATION_META: Record<string, { color: string; label: string }> = {
  clamped_over: { color: 'orange', label: '置信度已钳制（上调超限）' },
  clamped_no_signal: { color: 'orange', label: '置信度已回退（缺诚实信号）' },
};

// 置信度档位人话化（协议侧取值 high/medium/low）。
// 运维侧应看到「高/中/低」而不是英文枚举：英文档位要自己翻译，且容易与 L1-L4
// 风险档混读——风险=这个动作有多危险，置信=这个结论有多可信，是两码事。
export const CONFIDENCE_PLAIN: Record<string, string> = {
  high: '高',
  medium: '中',
  low: '低',
};

// 未知取值原样透出（协议新增档位时不会显示空白，也不会误标成某一档）。
export function confidencePlain(conf?: string | null, fallback = ''): string {
  if (!conf) return fallback;
  return CONFIDENCE_PLAIN[conf.toLowerCase()] ?? conf;
}
