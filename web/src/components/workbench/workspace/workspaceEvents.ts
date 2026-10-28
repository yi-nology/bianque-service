// 工作区失效信号（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7.3）。
//
// ⭐ 补 octop 的缺口：octop 全仓 `workspace_changed` 类信号 **0 命中** ⇒ agent 写完
// 文件，工作区树**必须手动刷新**才可见。本仓补上自动化。
//
// ⭐ **不新增后端事件类型**（事件词表在上游 agent-harness，加一个类型要走上游发版
// 流程）——改为**复用已有的 `tool_call` 事件**：它本来就带工具名。判定面（哪些工具
// 会改写目标机文件系统）收在**本文件一个集合**里（单源，不散落在组件中）。
//
// ⭐ **不解析 args**：只要工具是会改写文件系统的，事件到达即失效（读文件也失效）。
// 理由：① args 在事件面被截断（CapToolArgs=500B）⇒ 解析 action 可能被切掉而
// **静默漏判**；② 读文件后多刷一次树，代价只是一次目录列举，**误失效远优于漏失效**。
import type { WireEvent } from '../../../types/domain';
import { str } from '../../../utils/coerce';
import { isToolNamed } from '../../../utils/toolName';

/**
 * 会改写目标机文件系统的工具（原始 MCP 工具名）。
 *
 * ⭐ 单源：新增此类工具时**只改这一处**（组件与判据都从这里取）。
 */
export const WORKSPACE_MUTATING_TOOLS: ReadonlySet<string> = new Set([
  // terminal-assistant 的文件管理面（read/write/delete/list/chmod）。
  'file_manager',
]);

/**
 * 一次工具调用是否可能改写了目标机文件系统。
 *
 * 判据面 = 事件的 `type` + `payload.tool`；**不解析 args**（见文件头理由）。
 */
export function isWorkspaceMutatingCall(ev: WireEvent): boolean {
  if (ev.type !== 'tool_call') return false;
  const tool = str(ev.payload?.tool);
  if (!tool) return false;
  // ⭐ 兼容带 server 命名空间的暴露名（mcpkit v0.9.0：事件面落的是
  // 'terminal-assistant.file_manager' 这类全名）——只认裸名会让失效信号
  // **静默失效**（树永远不自动刷新，而界面看不出任何异常）。
  for (const raw of WORKSPACE_MUTATING_TOOLS) {
    if (isToolNamed(tool, raw)) return true;
  }
  return false;
}
