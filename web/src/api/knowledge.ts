// 知识检索端点（K2 控制台知识页）：本机 rag.Local TF-IDF，与 agent 工具同源。
import { BASE, get } from './client';

export interface KnowledgeHit {
  doc: string;
  snippet: string;
  score: number;
}

export interface KnowledgeSearchView {
  enabled: boolean;
  total_docs: number;
  hits: KnowledgeHit[];
}

export function searchKnowledge(q: string, topK = 8): Promise<KnowledgeSearchView> {
  return get(`${BASE}/knowledge/search?q=${encodeURIComponent(q)}&top_k=${topK}`);
}
