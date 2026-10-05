// ── 平台化：专家名册（spec 2026-09-10 §5/§6）──
export interface ExpertView {
  slug: string;
  name: string;
  pack: string; // 来源领域包（"_shared"=平台级）
  layer: string;
  kind: string;
  route_priority: string; // 未登记路由为空串
  route_group: string;
  route_keywords: string[];
  domain: string[];
  symptoms: string[];
  route_desc: string;
  enabled: boolean;
  locked: boolean; // 基座锁定（启停接口 403）
  extras?: Record<string, string>; // ui.yaml extra_fields（卡片增强）
  skills?: ExpertSkillView[]; // 有效技能（页面挂摘 > 文件基座）
  file_skills?: string[]; // 文件基座技能名
  overridden?: boolean; // 是否存在页面挂摘覆盖
  grants?: string[]; // 授予的 MCP server（血缘：专家→server）
  chain_refs?: string[]; // 引用本专家的链 slug（包链+启用自定义链；反向血缘）
  runs?: number; // 能力画像：历史执行量（0=无数据）
  success_rate?: number; // 能力画像：成功率 0~1（0=无数据，前端显示 —）
}

export interface ExpertSkillView {
  name: string;
  description: string;
  version?: string;
  maturity?: 'experimental' | 'stable' | 'frozen' | 'deprecated' | string;
  version_required?: string; // 文件基座声明的 semver 区间（空=无约束）
  optional?: boolean; // 文件基座 optional 引用（缺失警告降级）
  provides?: string[]; // 能力标签（仅登记/展示）
}

export interface ListExpertsResult {
  experts: ExpertView[];
  groups: string[];
  all_skills?: ExpertSkillView[]; // 全库技能清单（挂摘选择器）
}

export interface ExpertToggleResult {
  slug: string;
  enabled: boolean;
}

export interface ReloadImpactView {
  type: string; // skill_version_changed|skill_maturity_changed|deprecation|tools_changed|refs_changed
  skill?: string;
  expert?: string;
  server?: string;
  from?: string;
  to?: string;
  used_by?: string[];
  tools_added?: string[];
  tools_removed?: string[];
}

export interface ReloadExpertsResult {
  expert_count: number;
  warnings?: string[];
  impact?: ReloadImpactView[]; // 结构化影响面（相对进程内上一份血缘）
}
