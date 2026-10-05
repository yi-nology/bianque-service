// ── 评测面（批次九十七 G5；admin-only 真实 LLM 额度面，与 idl/eval.thrift 对应）──
export interface EvalSet {
  id: number;
  name: string;
  case_count: number;
  created_by: string;
  created_at: string;
}

export interface EvalRun {
  id: number;
  set_id: number;
  set_name: string;
  status: string;
  total: number;
  done: number;
  route_hits: number;
  note: string;
  created_at: string;
  updated_at: string;
}

export interface EvalCase {
  case_id: string;
  entry: string;
  host: string;
  session_id: string;
  status: string;
  route_hit: boolean;
  prompt_tokens: number;
  completion_tokens: number;
  llm_calls: number;
  cost_usd: number;
  error: string;
}
