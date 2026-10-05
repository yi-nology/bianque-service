// 平台总览聚合端点（控制台仪表盘）。
import type { OverviewView } from '../types/api';
import { BASE, get } from './client';

// getOverview days=聚合窗口天数（7/14/30 档位，服务端钳制；批次一百五十八窗口化）。
export function getOverview(days?: number): Promise<OverviewView> {
  const q = days && days > 0 ? `?days=${days}` : '';
  return get(`${BASE}/overview${q}`);
}
