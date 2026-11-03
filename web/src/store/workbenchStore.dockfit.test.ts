// 内嵌面板窄视口降级判据（批次四百七十）。
//
// 缺陷本体：内嵌态工作台面板经 `display: contents` 参与父级 flex 布局
// （WorkbenchDock.tsx:176），面板 300px 会把主区从 804px 压到 468px
// ⇒ 会话内容轨只剩 332px ⇒ 报告卡内表格被迫横滚、行长过窄（实弹 1024px 视口）。
// 而面板自身宽度**完全合规**（workspace tab 的最小可用宽就是 300px）
// ⇒ 「面板最小宽」与「主区保底宽」两个约束互相打架，谁都不让步。
//
// 裁决：**主区保底宽优先**——放不下就降级浮窗态（覆盖在上层，不挤占主区）。
//
// ⚠️ 判据必须打在**判据真正读取的量**上：这里判的是「三个宽度的算术关系」，
//   不是「组件渲染成什么样」⇒ 纯函数单测（jsdom 量不出真实 flex 布局）。
import { describe, expect, it } from 'vitest';
import {
  fitsInlineDock,
  MAIN_CONTENT_MIN_WIDTH,
  TAB_MIN_WIDTH,
} from './workbenchStore';

describe('内嵌工作台面板的窄视口降级判据（批次四百七十）', () => {
  it('宽视口放得下 ⇒ 保持内嵌态', () => {
    // 1440 视口 + 侧栏 220 + workspace 面板 300 ⇒ 主区 920 ≫ 560
    expect(fitsInlineDock(1440, 220, TAB_MIN_WIDTH.workspace)).toBe(true);
  });

  it('窄视口放不下 ⇒ 降级浮窗态（实弹 1024px 的病态组合）', () => {
    // 1024 - 220(侧栏) - 300(workspace 面板) = 504 < 560 ⇒ 放不下
    expect(fitsInlineDock(1024, 220, TAB_MIN_WIDTH.workspace)).toBe(false);
  });

  it('侧栏折叠时多出 164px ⇒ 可能救回内嵌态', () => {
    // 1024 - 56(折叠侧栏) - 300 = 668 ≥ 560 ⇒ 放得下
    expect(fitsInlineDock(1024, 56, TAB_MIN_WIDTH.workspace)).toBe(true);
  });

  it('changes tab 最小宽 640 ⇒ 比 workspace 更早触发降级', () => {
    expect(fitsInlineDock(1440, 220, TAB_MIN_WIDTH.changes)).toBe(true);
    // 1440 - 220 - 640 = 580 ≥ 560 ⇒ 刚好放得下
    expect(fitsInlineDock(1440, 220, TAB_MIN_WIDTH.changes)).toBe(true);
    // 1300 - 220 - 640 = 440 < 560 ⇒ 放不下（changes 比 workspace 早降级）
    expect(fitsInlineDock(1300, 220, TAB_MIN_WIDTH.changes)).toBe(false);
    // 同视口下 workspace 仍放得下 ⇒ 证明降级判据确实随 tab 最小宽变化
    expect(fitsInlineDock(1300, 220, TAB_MIN_WIDTH.workspace)).toBe(true);
  });

  it('主区保底宽是判据的核心常量（改动它会改变降级时机）', () => {
    expect(MAIN_CONTENT_MIN_WIDTH).toBe(560);
  });

  it('terminal tab 最小宽 520 ⇒ 与 changes 的降级时机不同', () => {
    expect(TAB_MIN_WIDTH.terminal).toBe(520);
    // 1300 - 220 - 520 = 560 ≥ 560 ⇒ 刚好放得下（边界）
    expect(fitsInlineDock(1300, 220, TAB_MIN_WIDTH.terminal)).toBe(true);
  });
});
