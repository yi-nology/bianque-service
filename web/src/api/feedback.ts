// 诊断质量反馈（批次四十七，对标 ZCode feedback 现场预填）：报告卡一键提交。
// 类型单源：IDL 生成件（types/api，idl/feedback.thrift）——本模块只 re-export。
import type {
  CreateFeedbackReq,
  CreateFeedbackView,
} from '../types/api';
import { BASE, post } from './client';

export type { CreateFeedbackReq, CreateFeedbackView } from '../types/api';

export function createFeedback(sessionID: string, kind: 'helpful' | 'issue', comment = ''): Promise<CreateFeedbackView> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/feedback`, { kind, comment } satisfies Partial<CreateFeedbackReq>);
}
