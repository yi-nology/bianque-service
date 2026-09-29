// 分层记忆平面（批次八十，患者档案事实卡）：锚点聚合 + 事实卡 CRUD/裁决。
import { BASE, get, post } from './client';

export interface MemoryAtomItem {
  id: number;
  subject_kind: 'host' | 'cluster' | string;
  subject: string;
  assertion: string;
  quote?: string;
  kind: 'fact' | 'decision' | 'preference' | string;
  importance: 'high' | 'medium' | 'low' | string;
  status: 'active' | 'needs_review' | 'superseded' | 'deprecated' | string;
  superseded_by?: number;
  source_case_id?: string;
  source_session_id?: string;
  created_by: string;
  hits: number;
  created_at: string;
  updated_at: string;
}

export interface MemorySubjectItem {
  subject_kind: string;
  subject: string;
  active: number;
  needs_review: number;
  total: number;
  updated_at: string;
}

export interface MemoryAtomListResult {
  items: MemoryAtomItem[];
  total: number;
}

export interface MemoryAtomQuery {
  status?: string;
  subject_kind?: string;
  subject?: string;
  page?: number;
  size?: number;
}

export function listMemoryAtoms(q: MemoryAtomQuery = {}): Promise<MemoryAtomListResult> {
  const params = new URLSearchParams();
  if (q.status) params.set('status', q.status);
  if (q.subject_kind) params.set('subject_kind', q.subject_kind);
  if (q.subject) params.set('subject', q.subject);
  params.set('page', String(q.page ?? 1));
  params.set('size', String(q.size ?? 100));
  return get<MemoryAtomListResult>(`${BASE}/memory/atoms?${params.toString()}`);
}

export function listMemorySubjects(): Promise<{ items: MemorySubjectItem[] }> {
  return get(`${BASE}/memory/subjects`);
}

export function createMemoryAtom(body: {
  subject_kind: string;
  subject: string;
  assertion: string;
  quote?: string;
  kind?: string;
  importance?: string;
}): Promise<{ id: number; created: boolean }> {
  return post(`${BASE}/memory/atoms`, body);
}

export function deprecateMemoryAtom(id: number): Promise<void> {
  return post(`${BASE}/memory/atoms/${id}/deprecate`, {});
}

export function resolveMemoryAtom(id: number, action: 'confirm' | 'reject'): Promise<void> {
  return post(`${BASE}/memory/atoms/${id}/resolve`, { action });
}

export interface MemorySubjectPageResult {
  subject_kind: string;
  subject: string;
  content: string;
  user_notes: string;
  mock: boolean;
  dirty: boolean;
  generated_at: string;
}

export function getSubjectPage(kind: string, subject: string): Promise<MemorySubjectPageResult> {
  return get(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page`);
}

export function generateSubjectPage(kind: string, subject: string): Promise<MemorySubjectPageResult> {
  return post(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page/generate`, {});
}

export function saveSubjectNotes(kind: string, subject: string, notes: string): Promise<void> {
  return post(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page/notes`, { notes });
}
