// 专家端点（平台化）：名册 / 启停 / 重载。
// slug 是两段式（specialists/io-analysis），放 body——路径参数会与路由段数冲突。
// 类型单源：IDL 生成件（types/api，idl/expert.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  ExpertSkillsView,
  ListExpertsView,
  ReloadExpertsView,
  SetExpertEnabledReq,
  SetExpertSkillsReq,
  ExpertToggleView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  ExpertSkillsView,
  ExpertToggleView,
  ExpertView,
  ListExpertsView,
  ReloadExpertsView,
  SetExpertEnabledReq,
  SetExpertSkillsReq,
} from '../types/api';

export function listExperts(): Promise<ListExpertsView> {
  return get(`${BASE}/experts`);
}

export function setExpertEnabled(slug: string, enabled: boolean): Promise<ExpertToggleView> {
  const body: SetExpertEnabledReq = { slug, enabled };
  return post(`${BASE}/experts/enabled`, body);
}

export function reloadExperts(): Promise<ReloadExpertsView> {
  return post(`${BASE}/experts/reload`, {});
}

// 技能挂摘：reset=true 清除覆盖回文件基座；skills 为覆盖集（跨包自由组合）。
export function setExpertSkills(
  slug: string,
  skills: string[],
  reset = false,
): Promise<ExpertSkillsView> {
  const body: SetExpertSkillsReq = { slug, skills, reset };
  return post(`${BASE}/experts/skills`, body);
}
