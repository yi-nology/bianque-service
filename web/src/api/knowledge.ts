// 知识域端点（批次二百三十四对标升级）：检索+状态显形+文档管理面（列表/详情/新建/删除）。
// 类型单源：IDL 生成件（types/api，idl/knowledge.thrift）——本模块只 re-export。
import type {
  KnowledgeDocContentView,
  KnowledgeDocCreateReq,
  KnowledgeDocDeleteReq,
  KnowledgeDocDeleteView,
  KnowledgeDocListView,
  KnowledgeSearchView,
  KnowledgeStatusView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  KnowledgeDocContentView,
  KnowledgeDocDeleteView,
  KnowledgeDocListView,
  KnowledgeDocView,
  KnowledgeHitView,
  KnowledgeSearchReq,
  KnowledgeSearchView,
  KnowledgeStatusView,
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

export function listKnowledgeDocs(): Promise<KnowledgeDocListView> {
  return get(`${BASE}/knowledge/docs`);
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
