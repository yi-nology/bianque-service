// 设置域（spec 2026-09-20-console-settings-page）：多模型档案 + 角色分配。
// 档案=端点+模型+密钥（密钥只出 set/掩码，永不回明文）；角色各指向一个档案名。
export interface LLMProfile {
  name: string;
  base_url: string;
  api_key_env: string;
  model: string;
  fallback_model: string;
  timeout_seconds: number;
  context_tokens: number;
  max_output_tokens: number;
  api_key_set: boolean;
  api_key_masked: string;
}

export interface LLMRoles {
  fast: string; // 切片/快链：意图分诊/日常问答/聚合
  deep: string; // 深度思考：方案生成/安全审计等强链
  judge: string; // 结论合议裁决
}

export interface ModelPrice {
  input_per_m: number;
  output_per_m: number;
}

export interface LLMSettings {
  profiles: LLMProfile[];
  roles: LLMRoles;
  pricing: Record<string, ModelPrice>; // 生效定价=文件基座⊕覆盖
  mock: boolean;
  overridden: boolean;
}

// LLM 连通性探测结论（直打目标端点，不经 mock 桩）。
export interface LLMProbe {
  ok: boolean;
  latency_ms: number;
  reply?: string;
  error?: string;
}

// 治理与通知组生效视图（审批治理/诊断链与合议/IM 推送；保存即热生效）。
export interface GovernanceSettings {
  session_timeout_minutes: number; // 编排墙钟上限（0=关闭）
  step_timeout_seconds: number; // 单环节 LLM 上限（0=不限）
  approval_timeout_minutes: number;
  require_separate_approver: boolean;
  fast_track_enabled: boolean;
  fast_track_timeout_minutes: number;
  fast_track_max_risk: number;
  chain_allow_execute: boolean;
  judge_enabled: boolean;
  notify_url: string;
  notify_channel: string;
  notify_base_url: string;
  session_reports: boolean;
  overridden: boolean;
}
