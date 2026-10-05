// ── 诊断链模板（spec 2026-09-18-chain-v2-workflow，IDL chain.thrift）──
export interface ChainTemplateView {
  id: string;
  slug: string; // ^workflow/custom/[a-z0-9-]+$（可派发不可路由）
  name: string;
  description: string;
  spec_yaml: string; // ChainDef YAML 文本（编辑面直取直存）
  enabled: boolean;
  node_count: number; // 扁平节点总数（含分支内）
  created_by: string;
  created_at: string;
  updated_at: string;
  team_id?: string; // 团队作用域（批次一百一十六；空=全局）
}

// 链运行历史条目（entry=chain 会话摘要，slug=pinned_expert 查询键）。
export interface ChainRun {
  session_id: string;
  case_id: string;
  status: string;
  title: string;
  host: string;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  updated_at: string; // RFC3339
}

export interface ChainRunsResult {
  runs: ChainRun[];
}

// 保存前校验+结构回显（不落库）：ok=false 时 issues 为逐条问题清单。
export interface ChainValidateResult {
  ok: boolean;
  outline: string;
  issues: string[];
}

// 包声明链 def 只读面（GET /chains/def；slug 不在包链集合 spec_yaml 为空串）
export interface ChainDefGetResult {
  slug: string;
  spec_yaml: string;
}

// 告警→链路由规则（conf.Alert.ChainRoutes 只读面；管理面一期只读）
export interface ChainAlertRoute {
  severity: string; // 空=任意档
  source: string; // 空=任意源
  labels: Record<string, string>; // 全部键值命中才算命中
  chain: string;
  status: 'enabled' | 'disabled' | 'pack' | 'missing' | string;
}

export interface ChainAlertRoutesResult {
  routes: ChainAlertRoute[];
}

// 工具节点试调结果（失败也 200 带 output 呈现）
export interface ChainNodeProbeResult {
  output: string;
}

export interface ListChainsResult {
  chains: ChainTemplateView[];
}

export interface CreateChainResult {
  chain: ChainTemplateView;
}

export interface RunChainResult {
  session_id: string;
}
