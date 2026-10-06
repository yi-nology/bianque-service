// 知识检索端点（K2 控制台知识页）：本机 rag.Local TF-IDF，与 agent 工具同源。
// 类型单源：IDL 生成件（types/api，idl/knowledge.thrift）——本模块只 re-export。
import type { KnowledgeSearchView } from '../types/api';
import { BASE, get } from './client';

export type { KnowledgeHitView, KnowledgeSearchReq, KnowledgeSearchView } from '../types/api';

export function searchKnowledge(q: string, topK = 8): Promise<KnowledgeSearchView> {
  return get(`${BASE}/knowledge/search?q=${encodeURIComponent(q)}&top_k=${topK}`);
}
