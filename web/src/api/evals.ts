// 评测面端点（批次九十七 G5；admin-only 真实 LLM 额度面）：案例集导入/跑批/运行
// 矩阵/逐案详情。此前 EvalsView 直调 client（全项目唯一绕过 api 域模块的组件，
// 2026-10-04 收敛进域模块——后端契约变动自此有单点类型防漂移）。
import { BASE, get, post } from './client';
import type { EvalCase, EvalRun, EvalSet } from '../types/api';

export interface EvalRunDetail {
  run: EvalRun;
  cases: EvalCase[];
}

export async function listEvalSets(): Promise<EvalSet[]> {
  return (await get<{ items: EvalSet[] }>(`${BASE}/evals/sets`)).items ?? [];
}

export async function listEvalRuns(): Promise<EvalRun[]> {
  return (await get<{ items: EvalRun[] }>(`${BASE}/evals/runs`)).items ?? [];
}

export function getEvalRun(id: number): Promise<EvalRunDetail> {
  return get(`${BASE}/evals/runs/${id}`);
}

export function importEvalSet(body: { name: string; tsv: string; team_id?: string }): Promise<void> {
  return post(`${BASE}/evals/sets`, body);
}

export function startEvalRun(setId: number): Promise<void> {
  return post(`${BASE}/evals/runs`, { set_id: setId, note: '' });
}
