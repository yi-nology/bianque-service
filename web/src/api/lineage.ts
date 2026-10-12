// 装配血缘端点（批次三百二十三，octop 三面对标轮）：GET /api/v1/lineage 焦点子图。
// 后端 LineageHub 单源（used_by/granted_by 反查字段与 lineage 端点共享读）自建好起
// 前端零消费者（仅类型定义）——本模块接线，LineageDrawer 为唯一消费面。
// 类型单源：IDL 生成件（types/api，idl/lineage.thrift）——本模块只 re-export。
import type { LineageView } from '../types/api';
import { BASE, get } from './client';

export type { GetLineageReq, LineageEdgeView, LineageNodeView, LineageView } from '../types/api';

// getLineage 焦点查询：focus=专家 slug / 技能名 / MCP server 名（未知焦点后端 404）；
// depth ∈ {1,2}（越界后端钳制）。
export function getLineage(focus: string, depth: number): Promise<LineageView> {
  return get(`${BASE}/lineage?focus=${encodeURIComponent(focus)}&depth=${depth}`);
}
