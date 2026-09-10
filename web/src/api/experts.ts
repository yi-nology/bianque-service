// 专家端点（平台化）：名册 / 启停 / 重载。
// slug 是两段式（specialists/io-analysis），放 body——路径参数会与路由段数冲突。
import type {
  ExpertToggleResult,
  ExpertView,
  ListExpertsResult,
  ReloadExpertsResult,
} from '../types/api';
import { BASE, get, post } from './client';

export function listExperts(): Promise<ListExpertsResult> {
  return get(`${BASE}/experts`);
}

export function setExpertEnabled(slug: string, enabled: boolean): Promise<ExpertToggleResult> {
  return post(`${BASE}/experts/enabled`, { slug, enabled });
}

export function reloadExperts(): Promise<ReloadExpertsResult> {
  return post(`${BASE}/experts/reload`, {});
}

export type { ExpertView };
