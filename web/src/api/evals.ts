// 评测面端点（批次九十七 G5；admin-only 真实 LLM 额度面）：案例集导入/跑批/运行
// 矩阵/逐案详情。此前 EvalsView 直调 client（全项目唯一绕过 api 域模块的组件，
// 2026-10-04 收敛进域模块——后端契约变动自此有单点类型防漂移）。
// 类型单源：IDL 生成件（types/api，idl/eval.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type { CreateEvalRunReq, CreateEvalSetReq, EvalCaseView, EvalRunDetail, EvalRunIdReq, EvalRunView, EvalSetView } from '../types/api';
import { BASE, get, post } from './client';

export type { CreateEvalSetReq, EvalCaseView, EvalRunDetail, EvalRunIdReq, EvalRunView, EvalSetView };

export async function listEvalSets(): Promise<EvalSetView[]> {
  return (await get<{ items: EvalSetView[] }>(`${BASE}/evals/sets`)).items ?? [];
}

export async function listEvalRuns(): Promise<EvalRunView[]> {
  return (await get<{ items: EvalRunView[] }>(`${BASE}/evals/runs`)).items ?? [];
}

export function getEvalRun(id: number): Promise<EvalRunDetail> {
  return get(`${BASE}/evals/runs/${id}`);
}

export function importEvalSet(body: CreateEvalSetReq): Promise<void> {
  return post(`${BASE}/evals/sets`, body);
}

export function startEvalRun(setId: number): Promise<void> {
  const body: CreateEvalRunReq = { set_id: setId, note: '' };
  return post(`${BASE}/evals/runs`, body);
}

// cancelEvalRun 取消在途运行（后端语义：当前案例跑完即停，非立即中止）。
// body 必须带 id（后端 bindReq 绑 EvalRunIdReq），空对象会被拒。
export function cancelEvalRun(id: number): Promise<void> {
  return post<void>(`${BASE}/evals/runs/${id}/cancel`, { id } satisfies Partial<EvalRunIdReq>);
}
