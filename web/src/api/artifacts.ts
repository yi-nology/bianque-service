// 会话产物端点（批次八十六，spec COMPETENCE_UPLIFT_SPEC §5）：登记（版本追加）/
// 聚合列表/下载（体直写，getBlob 同附件下载契约）。
// 类型单源：IDL 生成件（types/api，idl/artifact.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  ArtifactListView,
  RegisterArtifactReq,
  RegisterArtifactView,
} from '../types/api';
import { BASE, get, getBlob, post } from './client';

export type {
  ArtifactItemView,
  ArtifactListView,
  ArtifactVersionView,
  RegisterArtifactReq,
  RegisterArtifactView,
} from '../types/api';

export function registerArtifact(input: RegisterArtifactReq): Promise<RegisterArtifactView> {
  return post(`${BASE}/sessions/${encodeURIComponent(input.session_id)}/artifacts`, input);
}

export function listSessionArtifacts(sessionID: string): Promise<ArtifactListView> {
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

/**
 * 取某版本的内容**文本**（不触发下载）。
 *
 * ⭐ 与 downloadArtifact 的区别：那个走 `<a download>` 会弹浏览器保存框；
 * 差异视图要的是「读回来算 diff」，不能弹框。同一端点（体直写 + Content-Disposition）
 * 用 getBlob 取回后转文本即可——**不改后端契约、不加 IDL 端点**。
 */
export async function fetchArtifactContent(artifactID: string, version?: number): Promise<string> {
  const q = version ? `?version=${version}` : '';
  const blob = await getBlob(`${BASE}/artifacts/${encodeURIComponent(artifactID)}${q}`);
  return blob.text();
}
