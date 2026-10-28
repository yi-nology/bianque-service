// 工具名匹配判据（批次四百五十五）。
//
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { isToolNamed } from './toolName';

describe('isToolNamed', () => {
  it('命中带 server 命名空间的暴露名（mcpkit v0.9.0 的事件面形态）', () => {
    expect(isToolNamed('ask-ops.get_performance_snapshot', 'get_performance_snapshot')).toBe(true);
    expect(isToolNamed('terminal-assistant.file_manager', 'file_manager')).toBe(true);
  });

  it('命中裸名（升级前的事件面形态）', () => {
    expect(isToolNamed('get_performance_snapshot', 'get_performance_snapshot')).toBe(true);
  });

  it('不命中别的工具', () => {
    expect(isToolNamed('ask-ops.probe_host', 'probe_credential')).toBe(false);
  });

  it('空值不判命中（不把空当命中）', () => {
    expect(isToolNamed('', 'file_manager')).toBe(false);
    expect(isToolNamed(undefined, 'file_manager')).toBe(false);
    expect(isToolNamed('file_manager', '')).toBe(false);
  });

  it('同名跨 server 不可区分（必须用全名比较）——本判据不越界', () => {
    // 'a.x' 与 'b.x' 都以 '.x' 结尾 ⇒ 本判据无法区分 ⇒ 文档已写明该边界。
    expect(isToolNamed('a.thing', 'thing')).toBe(true);
    expect(isToolNamed('b.thing', 'thing')).toBe(true);
  });
});
