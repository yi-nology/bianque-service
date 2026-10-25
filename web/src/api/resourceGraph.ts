// 被诊断资源图谱 API（批次四百四十八）：平台诊断过哪些机器/集群、每个资源被哪些
// 专家覆盖过。与装配血缘（/api/v1/lineage）正交：血缘=会什么，本图=在哪些机器上用过。
// 类型单源：IDL 生成件（types/api/resourcegraph.ts，idl/resourcegraph.thrift）。
import type { ResourceGraphView } from '../types/api';
import { BASE, get } from './client';

export type { ResourceGraphView } from '../types/api';

/** 拉取被诊断资源图谱（days=统计窗口；缺省 7，上限 30）。 */
export function getResourceGraph(days = 0): Promise<ResourceGraphView> {
  const q = days > 0 ? `?days=${days}` : '';
  return get(`${BASE}/resource-graph${q}`);
}
