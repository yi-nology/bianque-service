export interface ToolRisk {
  name: string;
  level: string; // low|medium|high（注解 readOnly→low/destructive→high/其余 medium）
}

export interface McpServerView {
  name: string;
  command: string;
  enabled: boolean; // 有效状态 = 配置启用 ∧ 运行时未禁用
  overridden?: boolean; // 配置启用但被运行时禁用
  tools: string[];
  granted_by: string[];
  used_by_skills?: string[]; // requires_mcp 反查的技能名（血缘）
  manifest_version?: string; // tool_manifest 契约版本（无清单为空）
  declared_tools?: string[]; // 清单声明面
  undeclared_tools?: string[]; // 显式授予但清单未声明（灰色 Tag）
  // 状态面（批次五十六 B，对标 ZCode /mcp status）
  conf_enabled?: boolean; // 配置层启用
  runtime_enabled?: boolean; // 运行时启停（bq_mcp_toggle）
  status?: string; // connected|failed|disabled|off|unknown
  transport?: string; // stdio|http
  tool_count?: number; // 目录实列工具数（未建连=0）
  last_error?: string; // 最近探活错误内联
  failure_kind?: string; // failed 归类 timeout|connection|protocol|unknown
  tool_risks?: ToolRisk[];
  auth_url?: string; // authorization_required 时的在途授权 URL（按钮跳转）
  has_auth?: boolean; // conf 配置了 OAuth2 授权
}

export interface ListMcpResult {
  servers: McpServerView[];
}

export interface McpDepView {
  name: string;
  min_version?: string;
}
