// 会话附件端点（批次八十三，spec COMPETENCE_UPLIFT_SPEC §2）：multipart 上传与
// 鉴权下载（<a> 直链带不了 Bearer——fetch→blob→objectURL 下载）。
// 类型单源：IDL 生成件（types/api，idl/file.thrift）——本模块只 re-export。
import type { UploadFileView } from '../types/api';
import { BASE, getBlob, postForm } from './client';

export type { DownloadFileReq, UploadFileReq, UploadFileView } from '../types/api';

export function uploadFile(file: File): Promise<UploadFileView> {
  const form = new FormData();
  form.append('file', file, file.name);
  return postForm<UploadFileView>(`${BASE}/files`, form);
}

// 下载：拉 blob 后经临时 objectURL 触发浏览器保存（文件名以 a.download 传入；
// 后端 Content-Disposition 同名，浏览器保存框以响应头优先）。
export async function downloadFile(fileId: string, filename: string): Promise<void> {
  const blob = await getBlob(`${BASE}/files/${encodeURIComponent(fileId)}`);
  const objURL = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objURL;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(objURL);
}

// 人读体积（与后端 humanSize 同口径：B/KB/MB 一位小数）。
export function humanSize(n: number): string {
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}
