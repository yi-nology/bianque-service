// 控制台工作区端点（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）。
//
// 工作区 = **会话诊断目标主机的文件系统视图**（远端只读）。与「会话产物 artifact」
// 是两个域：产物在平台侧，工作区在目标主机侧。
//
// 类型单源：IDL 生成件（types/api，idl/workspace.thrift）——本模块只 re-export。
import type {
  ListWorkspaceFilesReq,
  ListWorkspaceFilesView,
  ReadWorkspaceFileReq,
  ReadWorkspaceFileView,
  WorkspaceEntry,
} from '../types/api';
import { BASE, get } from './client';

export type {
  ListWorkspaceFilesReq,
  ListWorkspaceFilesView,
  ReadWorkspaceFileReq,
  ReadWorkspaceFileView,
  WorkspaceEntry,
};

/** 列目标主机目录（path 缺省=主机根）。 */
export function listWorkspaceFiles(
  sessionID: string,
  path?: string,
): Promise<ListWorkspaceFilesView> {
  const q = path ? `?path=${encodeURIComponent(path)}` : '';
  return get<ListWorkspaceFilesView>(
    `${BASE}/sessions/${encodeURIComponent(sessionID)}/workspace/files${q}`,
  );
}

/** 读目标主机文件（maxBytes 缺省=服务端上限）。 */
export function readWorkspaceFile(
  sessionID: string,
  path: string,
  maxBytes?: number,
): Promise<ReadWorkspaceFileView> {
  const q = new URLSearchParams({ path });
  if (maxBytes && maxBytes > 0) q.set('max_bytes', String(maxBytes));
  return get<ReadWorkspaceFileView>(
    `${BASE}/sessions/${encodeURIComponent(sessionID)}/workspace/file?${q.toString()}`,
  );
}
