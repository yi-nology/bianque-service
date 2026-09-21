// 诊断质量反馈（批次四十七，对标 ZCode feedback 现场预填）：报告卡一键提交。
import { BASE, post } from './client';

export interface CreateFeedbackResult {
  id: number;
  session_id: string;
}

export function createFeedback(sessionID: string, kind: 'helpful' | 'issue', comment = ''): Promise<CreateFeedbackResult> {
  return post(`${BASE}/sessions/${encodeURIComponent(sessionID)}/feedback`, { kind, comment });
}
