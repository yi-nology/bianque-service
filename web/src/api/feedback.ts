// 诊断质量反馈（批次四十七，对标 ZCode feedback 现场预填）：报告卡一键提交。
// 类型单源：IDL 生成件（types/api，idl/feedback.thrift）——本模块只 re-export。
import type {
  CreateFeedbackReq,
  CreateFeedbackView,
  ListFeedbackView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  CreateFeedbackReq,
  CreateFeedbackView,
  FeedbackItemView,
  ListFeedbackView,
} from '../types/api';

export function createFeedback(sessionID: string, kind: 'helpful' | 'issue', comment = ''): Promise<CreateFeedbackView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/feedback`, { kind, comment } satisfies Partial<CreateFeedbackReq>);
}

// listFeedback 反馈列表（后端 GET /api/v1/feedback，PermFeedbackRead 门）。
//
// limit 口径（**回落型**，非钳制型）：缺省 50；非正或 >200 一律**回落 50**
// （不是钳到 200）——见 repo.ClampLimitFallback。⇒ 页面按缺省取 50 条。
//
// ⚠️ 形态口径：返回**原始视图**（ListFeedbackView{items}），由调用方解包 .items ——
// 与 listInvites / listAlertRoutes / listWebhookSources 同款，不是本模块特例。
// GET 不受 api-body-types-check 约束（该门禁只判 post 的 body）。
export function listFeedback(limit = 50): Promise<ListFeedbackView> {
  const q = new URLSearchParams({ limit: String(limit) });
  return get<ListFeedbackView>(`${BASE}/feedback?${q.toString()}`);
}
