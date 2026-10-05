// 案例报告端点：Markdown 直出（非信封）。
// view（批次一百四十三/一百四十四）：'summary' 时服务端重渲染受众摘要档（协议投影在位
// 才生效，无投影诚实回退完整档）；'full'/缺省=完整档。
import { BASE, getText } from './client';

export type ReportView = 'full' | 'summary';

export function getCaseReport(caseID: string, view?: ReportView): Promise<string> {
  const q = view && view !== 'full' ? `?view=${view}` : '';
  return getText(`${BASE}/cases/${encodeURIComponent(caseID)}/report${q}`);
}
