// 总览常量表与档位类型：资产健康卡面/失败归因分桶/活动流事件标签/告警级别配色 + 窗口·趋势·资产视图档位。
import {
  CloudServerOutlined,
  KeyOutlined,
  PlayCircleOutlined,
  SafetyCertificateOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { OverviewAssetsView } from '../../types/api';
import { TONE } from '../../theme';

export type AssetNavView = 'experts' | 'skills' | 'mcp' | 'credentials' | 'workflows';
export type TrendMetric = 'sessions' | 'failed' | 'tokens' | 'cost';
export type WindowDays = 7 | 14 | 30;

// 资产健康卡：face 对应后端 degraded 数组元素名；detail 给出副标题（启用数等）；
// tab=落地工作流统一页的子 Tab（批次一百七十二：定时任务卡直落 schedules）。
export const ASSET_CARDS: {
  face: string;
  label: string;
  icon: React.ReactNode;
  view: AssetNavView;
  tab?: string;
  total: (a: OverviewAssetsView) => number;
  detail: (a: OverviewAssetsView) => string;
}[] = [
  {
    face: 'experts',
    label: '专家',
    icon: <SafetyCertificateOutlined />,
    view: 'experts',
    total: (a) => a.experts_total,
    detail: (a) => `启用 ${a.experts_enabled} / ${a.experts_total}`,
  },
  { face: 'skills', label: '技能', icon: <ThunderboltOutlined />, view: 'skills', total: (a) => a.skills, detail: () => '当前名册' },
  {
    face: 'mcp',
    label: 'MCP',
    icon: <CloudServerOutlined />,
    view: 'mcp',
    total: (a) => a.mcp_total,
    detail: (a) => `启用 ${a.mcp_enabled} / ${a.mcp_total}`,
  },
  { face: 'credentials', label: '凭证', icon: <KeyOutlined />, view: 'credentials', total: (a) => a.credentials, detail: () => '加密落库实例' },
  { face: 'automations', label: '定时任务', icon: <PlayCircleOutlined />, view: 'workflows', tab: 'schedules', total: (a) => a.automations_active, detail: () => '启用中的规则' },
];

// 失败归因分桶中文标签（后端 classifyFailure 关键词启发式，口径在卡内明示）。
export const FAILURE_LABELS: Record<string, string> = {
  budget: '预算/配额',
  timeout: '超时',
  rate_limit: '限流',
  auth: '认证/鉴权',
  tool_mcp: '工具/MCP',
  network: '网络',
  llm: 'LLM 调用',
  other: '其他',
};

// 活动流事件类型中文标签（repo.ActivityTypes 高信号族）。
export const ACTIVITY_LABELS: Record<string, string> = {
  session_created: '开始诊断',
  session_finished: '会话收尾',
  alert_received: '告警接入',
  approval_requested: '审批提请',
  approval_decided: '审批裁定',
  approval_expired: '审批超时',
  verdict_judged: '结论合议',
  report_violation: '报告违规',
  remediation_executed: '受审执行',
  execution_degraded: '执行降级',
  clarify_asked: '目标追问',
  queue_abandoned: '队列弃单',
  mcp_pool_error: 'MCP 池异常',
};

export const SEVERITY_COLORS: Record<string, string> = { critical: TONE.danger, warning: TONE.warning, info: TONE.info };
