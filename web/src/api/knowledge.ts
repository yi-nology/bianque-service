// 知识域端点（批次二百三十四对标升级）：检索+状态显形+文档管理面（列表/详情/新建/删除）。
// 批次四百四十九：治理面（检索观测 insights / 知识组 groups / 组折叠 collapse /
// 案例提升 promote）。
// 类型单源：IDL 生成件（types/api，idl/knowledge.thrift）——本模块只 re-export。
import type {
  KnowledgeDocContentView,
  KnowledgeDocCreateReq,
  KnowledgeDocDeleteReq,
  KnowledgeDocDeleteView,
  KnowledgeDocListView,
  KnowledgeDocPromoteReq,
  KnowledgeDocPromoteView,
  KnowledgeGroupCollapseReq,
  KnowledgeGroupCollapseView,
  KnowledgeGroupListView,
  KnowledgeInsightsView,
  KnowledgeSearchView,
  KnowledgeStatusView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  KnowledgeDocContentView,
  KnowledgeDocDeleteView,
  KnowledgeDocListView,
  KnowledgeDocPromoteView,
  KnowledgeDocView,
  KnowledgeGroupCollapseView,
  KnowledgeGroupDocView,
  KnowledgeGroupListView,
  KnowledgeGroupView,
  KnowledgeHitView,
  KnowledgeInsightsView,
  KnowledgeSearchReq,
  KnowledgeSearchView,
  KnowledgeStatusView,
  KnowledgeTrendView,
  KnowledgeZeroHitView,
} from '../types/api';

export function searchKnowledge(q: string, topK = 8, mode?: string): Promise<KnowledgeSearchView> {
  // mode（批三百一十五 R10 对拍）：hybrid（缺省）| vector | keyword——回包 mode_used
  // 回显实有路（降级不冒充）。
  const m = mode ? `&mode=${encodeURIComponent(mode)}` : '';
  return get(`${BASE}/knowledge/search?q=${encodeURIComponent(q)}&top_k=${topK}${m}`);
}

export function getKnowledgeStatus(): Promise<KnowledgeStatusView> {
  return get(`${BASE}/knowledge/status`);
}

// 文档清单（批次四百四十九补分页与过滤）：生产语料已长到 5998 篇——
// 全量直返实测 5.5s/1.4MB，浏览器渲染直接崩页 ⇒ 走服务端分页 + 服务端过滤。
//
// page=0 且 pageSize=0 ⇒ 全量直返（兼容旧调用方）。
// teamSlug 非空 ⇒ 只回该团队档文档（团队详情抽屉用）。
export function listKnowledgeDocs(
  page = 0,
  pageSize = 0,
  filter = '',
  teamSlug = '',
): Promise<KnowledgeDocListView> {
  const q = filter ? `&filter=${encodeURIComponent(filter)}` : '';
  const t = teamSlug ? `&team_slug=${encodeURIComponent(teamSlug)}` : '';
  return get(`${BASE}/knowledge/docs?page=${page}&page_size=${pageSize}${q}${t}`);
}

export function getKnowledgeDoc(path: string): Promise<KnowledgeDocContentView> {
  return get(`${BASE}/knowledge/doc?path=${encodeURIComponent(path)}`);
}

export function createKnowledgeDoc(name: string, content: string, teamSlug = ''): Promise<KnowledgeDocContentView> {
  // team_slug 空=全局档（admin）；非空=团队档（admin 或本队团队长，批次二百三十九）
  return post(`${BASE}/knowledge/doc`, { name, content, team_slug: teamSlug } satisfies Partial<KnowledgeDocCreateReq>);
}

// POST 带 body 形态（credentials/delete 先例）：client.del 不带 body 且 DELETE body 有代理剥体风险。
export function deleteKnowledgeDoc(path: string): Promise<KnowledgeDocDeleteView> {
  return post(`${BASE}/knowledge/doc/delete`, { path } satisfies Partial<KnowledgeDocDeleteReq>);
}

// 检索观测（批次四百四十九 A1）：文档热度/零命中榜/趋势。days=0 缺省 7 天。
export function getKnowledgeInsights(days = 0): Promise<KnowledgeInsightsView> {
  const d = days > 0 ? `?days=${days}` : '';
  return get(`${BASE}/knowledge/insights${d}`);
}

// 知识组治理台（批次四百四十九 A2）：组视图。
export function listKnowledgeGroups(): Promise<KnowledgeGroupListView> {
  return get(`${BASE}/knowledge/groups`);
}

// 组折叠（批次四百四十九 A2）：保最新 keep 条删其余。
export function collapseKnowledgeGroup(groupKey: string, keep = 1): Promise<KnowledgeGroupCollapseView> {
  return post(`${BASE}/knowledge/groups/collapse`, {
    group_key: groupKey,
    keep,
  } satisfies Partial<KnowledgeGroupCollapseReq>);
}

// 案例提升为手册（批次四百四十九 A3）：content 空=取案例正文剥脚手架。
export function promoteKnowledgeDoc(
  path: string,
  name: string,
  content = '',
  deleteSource = false,
): Promise<KnowledgeDocPromoteView> {
  return post(`${BASE}/knowledge/doc/promote`, {
    path,
    name,
    content,
    delete_source: deleteSource,
  } satisfies Partial<KnowledgeDocPromoteReq>);
}
