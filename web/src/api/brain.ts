// 诊断大脑横向参照面 API（批次二百二十三，P2 参照系）：基线上云（localStorage 桶
// 的服务端对偶）+ 会话事件直方图对比（同类失败对比取数）。wire 类型为 IDL 生成件。
import { get, post, token } from './client';
import type {
  BrainBaselineSample,
  CompareBrainSessionsResp,
  GetBrainBaselinesResp,
  SaveBrainBaselineReq,
  SaveBrainBaselineResp,
} from '../types/api/brain';

export type { BrainBaselineSample, CompareBrainSessionsResp };

const BASE = '/api/v1/brain';

// getBaselines 桶内样本（≤20 升序）。未登录（分享页访客）直接空返回——服务端桶是
// 登录态共享面，匿名不打 401 白费一轮。
export async function getBaselines(target: string): Promise<BrainBaselineSample[]> {
  if (!token()) return [];
  const r = await get<GetBrainBaselinesResp>(`${BASE}/baselines?target=${encodeURIComponent(target)}`);
  return r.samples ?? [];
}

// saveBaseline 样本上报（upsert 幂等）。失败静默（本地桶仍可用，云桶是增强不是依赖）。
export async function saveBaseline(req: SaveBrainBaselineReq): Promise<number> {
  if (!token()) return 0;
  const r = await post<SaveBrainBaselineResp>(`${BASE}/baselines`, req);
  return r.samples ?? 0;
}

// compareSessions 会话事件直方图（≤8 ids；越权会话=空 counts 占位）。
export async function compareSessions(ids: string[]): Promise<CompareBrainSessionsResp> {
  return get<CompareBrainSessionsResp>(`${BASE}/compare?ids=${ids.map(encodeURIComponent).join(',')}`);
}
