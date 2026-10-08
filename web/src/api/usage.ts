// 模型策略+用量报表端点（批次八十七，admin 面）。
// 类型单源：IDL 生成件——模型策略在 settings 域（idl/settings.thrift），用量报表在
// overview 域（idl/overview.thrift）；本模块只 re-export + 请求体锚 IDL Req。
import type {
  GetModelPoliciesView,
  ModelPolicySetView,
  UpdateModelPoliciesReq,
  UpdateModelPoliciesView,
  UsageReportView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  GetModelPoliciesView,
  ModelPolicySetView,
  UpdateModelPoliciesReq,
  UpdateModelPoliciesView,
  UsageCreatorRowView,
  UsageDailyRowView,
  UsageModelRowView,
  UsageReportView,
  UsageTeamRowView,
} from '../types/api';

export function getModelPolicies(): Promise<GetModelPoliciesView> {
  return get(`${BASE}/model-policies`);
}

export function updateModelPolicies(policies: ModelPolicySetView): Promise<UpdateModelPoliciesView> {
  const body: UpdateModelPoliciesReq = { policies };
  return post(`${BASE}/model-policies/update`, body);
}

// days 为查询参数（IDL GetUsageReportReq.days，缺省 7 钳 1~90），非请求体。
export function getUsageReport(days: number, teamSlug = ''): Promise<UsageReportView> {
  // teamSlug=团队切片（批次二百四十四：admin 空=全量；团队长传本队 slug）
  const q = teamSlug ? `&team_slug=${encodeURIComponent(teamSlug)}` : '';
  return get(`${BASE}/overview/usage-report?days=${days}${q}`);
}

// 人读体积（与附件/产物面同口径）。
export function humanSize(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}
