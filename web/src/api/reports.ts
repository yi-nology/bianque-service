// 案例报告端点：Markdown 直出（非信封）。
import { BASE, getText } from './client';

export function getCaseReport(caseID: string): Promise<string> {
  return getText(`${BASE}/cases/${encodeURIComponent(caseID)}/report`);
}
