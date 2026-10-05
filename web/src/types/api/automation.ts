import type { PolicyMode } from '../domain';

// ── 自动化（定时规则；与 idl/bianque.thrift 一一对应，spec 2026-09-11-automation）──
export interface AutomationView {
  id: string;
  title: string;
  enabled: boolean;
  trigger_type: 'cron' | 'run_at' | string;
  cron_expr: string;
  run_at: string; // RFC3339；空=非一次性
  entry: string;
  input: string;
  host: string;
  overlap: string; // skip | parallel
  max_runs: number;
  run_count: number;
  status: string; // active | completed
  next_run_at: string;
  last_run_at: string;
  last_session_id: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  expert_slug?: string; // 绑定执行专家；空=自动路由
  policy_mode?: PolicyMode; // 到点会话执行策略模式；空=confirm
  cluster?: string; // K8s 集群目标（=kubeconfig 凭证名）；空=主机目标
  team_id?: string; // 团队作用域（批次一百零六；空=全局仅 admin 管理）
}

export interface ListAutomationsResult {
  automations: AutomationView[];
}

export interface CreateAutomationResult {
  automation: AutomationView;
}

export interface TriggerAutomationResult {
  session_id: string;
  case_id: string;
}

export interface AutomationRunView {
  id: number;
  automation_id: string;
  fire_ts: string; // 预约锚点 RFC3339；手动触发为空
  manual: boolean;
  status: string; // created | skipped_overlap | failed_enqueue | run_pending
  session_id: string;
  error: string;
  created_at: string;
}

export interface ListAutomationRunsResult {
  runs: AutomationRunView[];
}

export interface CronPreviewResult {
  times: string[];
}
