// ── 平台化：技能 / MCP 资产盘点（独立管理页）──
export interface SkillMcpDepView {
  server: string;
  tools?: string[];
  min_version?: string; // 对 tool_manifest.version 的契约声明（警告级对账）
}

export interface SkillDeprecatedView {
  replaced_by?: string;
  remove_after?: string; // YYYY-MM-DD
}

export interface SkillView {
  name: string;
  description: string;
  mode: 'static' | 'on_demand' | string;
  source: string; // 来源领域包或 _shared
  used_by: string[];
  version?: string;
  maturity?: 'experimental' | 'stable' | 'frozen' | 'deprecated' | string;
  requires_mcp?: SkillMcpDepView[];
  deprecated?: SkillDeprecatedView | null;
  provides?: string[]; // 能力标签（仅登记/展示）
}

export interface ListSkillsResult {
  skills: SkillView[];
}

export interface SkillModeResult {
  name: string;
  mode: string;
}
