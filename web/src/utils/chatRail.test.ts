// 会话历史栏开合初值解析单测（对标 octop chatSidebarDefaultOpen.test.ts 的同款用例集）。
// 钉住的是**决策点**：把 resolveChatRailDefaultOpen 里的分支改掉（偏好优先 / 断点值）
// 必须变红——否则这层保护形同虚设。
import { describe, expect, it } from 'vitest';
import { CHAT_RAIL_WIDE_BREAKPOINT, resolveChatRailDefaultOpen } from './chatRail';

describe('resolveChatRailDefaultOpen', () => {
  it('显式偏好「开」压过视口宽度', () => {
    expect(resolveChatRailDefaultOpen('1', 800)).toBe(true);
    expect(resolveChatRailDefaultOpen('1', CHAT_RAIL_WIDE_BREAKPOINT - 1)).toBe(true);
  });

  it('显式偏好「关」压过视口宽度', () => {
    expect(resolveChatRailDefaultOpen('0', 2000)).toBe(false);
    expect(resolveChatRailDefaultOpen('0', CHAT_RAIL_WIDE_BREAKPOINT)).toBe(false);
  });

  it('无偏好时宽视口默认展开', () => {
    expect(resolveChatRailDefaultOpen(null, CHAT_RAIL_WIDE_BREAKPOINT)).toBe(true);
    expect(resolveChatRailDefaultOpen(null, 1600)).toBe(true);
  });

  it('无偏好时窄视口默认收起（1024 实弹断点）', () => {
    expect(resolveChatRailDefaultOpen(null, CHAT_RAIL_WIDE_BREAKPOINT - 1)).toBe(false);
    expect(resolveChatRailDefaultOpen(null, 1024)).toBe(false);
  });

  it('空串等同无偏好（不当作「关」）', () => {
    expect(resolveChatRailDefaultOpen('', 1400)).toBe(true);
    expect(resolveChatRailDefaultOpen('', 900)).toBe(false);
  });
});
