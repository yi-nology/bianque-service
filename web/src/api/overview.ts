// 平台总览聚合端点（控制台仪表盘）。
import type { OverviewView } from '../types/api';
import { BASE, get } from './client';

export function getOverview(): Promise<OverviewView> {
  return get(`${BASE}/overview`);
}
