// 分层记忆平面（批次八十，患者档案事实卡）：锚点聚合 + 事实卡 CRUD/裁决。
// 类型单源：IDL 生成件（types/api，idl/memory.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  CreateMemoryAtomReq,
  CreateMemoryAtomView,
  DeprecateMemoryAtomReq,
  ListMemoryAtomsReq,
  MemoryAtomListView,
  MemorySubjectListView,
  MemorySubjectPageReq,
  MemorySubjectPageView,
  ResolveMemoryAtomReq,
  SaveSubjectNotesReq,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  CreateMemoryAtomReq,
  CreateMemoryAtomView,
  ListMemoryAtomsReq,
  MemoryAtomListView,
  MemoryAtomView,
  MemorySubjectListView,
  MemorySubjectPageView,
  MemorySubjectView,
} from '../types/api';

export function listMemoryAtoms(q: ListMemoryAtomsReq = {}): Promise<MemoryAtomListView> {
  const params = new URLSearchParams();
  if (q.status) params.set('status', q.status);
  if (q.subject_kind) params.set('subject_kind', q.subject_kind);
  if (q.subject) params.set('subject', q.subject);
  params.set('page', String(q.page ?? 1));
  params.set('size', String(q.size ?? 100));
  return get<MemoryAtomListView>(`${BASE}/memory/atoms?${params.toString()}`);
}

export function listMemorySubjects(): Promise<MemorySubjectListView> {
  return get(`${BASE}/memory/subjects`);
}

export function createMemoryAtom(body: CreateMemoryAtomReq): Promise<CreateMemoryAtomView> {
  return post(`${BASE}/memory/atoms`, body);
}

export function deprecateMemoryAtom(id: number): Promise<void> {
  const body: DeprecateMemoryAtomReq = { id };
  return post(`${BASE}/memory/atoms/${id}/deprecate`, body);
}

export function resolveMemoryAtom(id: number, action: 'confirm' | 'reject'): Promise<void> {
  const body: ResolveMemoryAtomReq = { id, action };
  return post(`${BASE}/memory/atoms/${id}/resolve`, body);
}

export function getSubjectPage(kind: string, subject: string): Promise<MemorySubjectPageView> {
  return get(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page`);
}

export function generateSubjectPage(kind: string, subject: string): Promise<MemorySubjectPageView> {
  const body: MemorySubjectPageReq = { kind, subject };
  return post(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page/generate`, body);
}

export function saveSubjectNotes(kind: string, subject: string, notes: string): Promise<void> {
  const body: SaveSubjectNotesReq = { kind, subject, notes };
  return post(`${BASE}/memory/subjects/${encodeURIComponent(kind)}/${encodeURIComponent(subject)}/page/notes`, body);
}
