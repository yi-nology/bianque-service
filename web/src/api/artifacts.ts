// 会话产物端点（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5）：登记（版本追加）/
// 聚合列表/下载（体直写，getBlob 同附件下载契约）。
import { BASE, get, getBlob, post } from './client';

export interface ArtifactVersionMeta {
  seq: number;
  mime_type?: string;
  size: number;
  reason?: string;
  created_at?: string;
}

export interface ArtifactItem {
  artifact_id: string;
  kind: 'script' | 'report' | 'data' | 'file';
  title: string;
  latest_seq: number;
  created_by?: string;
  created_at?: string;
  versions: ArtifactVersionMeta[];
}

export function registerArtifact(input: {
  sessionID: string;
  kind: 'script' | 'report' | 'data' | 'file';
  title: string;
  content: string;
  mime_type?: string;
  reason?: string;
}): Promise<{ artifact_id: string; seq: number; created: boolean }> {
  return post(`${BASE}/sessions/${encodeURIComponent(input.sessionID)}/artifacts`, {
    session_id: input.sessionID,
    kind: input.kind,
    title: input.title,
    content: input.content,
    mime_type: input.mime_type,
    reason: input.reason,
  });
}

export function listSessionArtifacts(sessionID: string): Promise<{ items: ArtifactItem[] }> {
  return get(`${BASE}/sessions/${encodeURIComponent(sessionID)}/artifacts`);
}

// 下载：blob 落地（文件名后端 Content-Disposition 与前端同名，带 .vN 版本号）。
export async function downloadArtifact(artifactID: string, filename: string, version?: number): Promise<void> {
  const q = version ? `?version=${version}` : '';
  const blob = await getBlob(`${BASE}/artifacts/${encodeURIComponent(artifactID)}${q}`);
  const objURL = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objURL;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(objURL);
}

// 人读体积（与附件面同口径）。
export function humanSize(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}
