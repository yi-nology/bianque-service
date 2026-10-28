// 工作区失效信号判据（批次四百五十五）。
//
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import type { WireEvent } from '../../../types/domain';
import { isWorkspaceMutatingCall, WORKSPACE_MUTATING_TOOLS } from './workspaceEvents';

function ev(type: string, payload: Record<string, unknown>): WireEvent {
  return {
    id: 1,
    type,
    level: 'info',
    session_id: 's1',
    payload,
    occurred_at: new Date().toISOString(),
  };
}

describe('isWorkspaceMutatingCall', () => {
  it('文件工具的 tool_call ⇒ 判为可能改写', () => {
    expect(isWorkspaceMutatingCall(ev('tool_call', { tool: 'file_manager' }))).toBe(true);
  });

  it('非文件工具 ⇒ 不判', () => {
    expect(isWorkspaceMutatingCall(ev('tool_call', { tool: 'shell_execute' }))).toBe(false);
  });

  it('非 tool_call 事件 ⇒ 不判', () => {
    expect(isWorkspaceMutatingCall(ev('tool_result', { tool: 'file_manager' }))).toBe(false);
  });

  it('缺工具名 ⇒ 不判（不把空值当命中）', () => {
    expect(isWorkspaceMutatingCall(ev('tool_call', {}))).toBe(false);
  });

  it('⭐ 不解析 args ⇒ 截断的 args 也不影响判定（无静默漏判面）', () => {
    // args 被截断（CapToolArgs=500B）时仍应判为命中。
    const longArgs = JSON.stringify({ action: 'write', path: '/x'.repeat(400) }).slice(0, 500);
    expect(isWorkspaceMutatingCall(ev('tool_call', { tool: 'file_manager', args: longArgs }))).toBe(true);
  });

  it('集合是单源且非空', () => {
    expect(WORKSPACE_MUTATING_TOOLS.size).toBeGreaterThan(0);
    expect(WORKSPACE_MUTATING_TOOLS.has('file_manager')).toBe(true);
  });
});
