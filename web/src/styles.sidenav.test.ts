// @vitest-environment jsdom
// 侧栏头部排版契约（批次五百零五）。
//
// 缺陷本体：折叠态侧栏宽 56px，而 `.side-head` 是**横排**（logo 22 + gap 8 +
// 折叠开关 15 = 45px）且左右内边距各 12px ⇒ 可用内容宽只有 32px。
// 实测量到（215 部署产物，anonymous 态）：head scrollWidth 57 / clientWidth 55，
// 两个子元素 x 区间 12..34 与 42..57 ⇒ 右内边距被挤成 0、开关右沿越过侧栏
// 右边界（56）贴在分隔线上；两者中心 34.5 而下方 nav-item 图标中心 28 ⇒
// 「logo 和折叠按钮挤在左上角、和下面一列图标不对齐」（用户指画在案）。
//
// ⭐ 判据读 CSSOM 归一化后的声明值，不做文本 grep：
//   · 改写法（`gap:6px` / `gap: 6px`）不该假红；
//   · 删掉整条折叠态规则、或把 column 改回 row，必须红。
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const cssText = readFileSync(resolve(here, 'styles.css'), 'utf8');

let parsed: Map<string, Map<string, string>> | null = null;

/** styles.css → 选择器 → 声明表（同选择器多条规则按层叠合并）。 */
function rules(): Map<string, Map<string, string>> {
  if (parsed) return parsed;
  const style = document.createElement('style');
  style.textContent = cssText;
  document.head.appendChild(style);
  const out = new Map<string, Map<string, string>>();
  for (const r of Array.from(style.sheet?.cssRules ?? [])) {
    if (!('selectorText' in r) || !('style' in r)) continue;
    const decl = (r as CSSStyleRule).style;
    const selector = (r as CSSStyleRule).selectorText.trim();
    let merged = out.get(selector);
    if (!merged) {
      merged = new Map<string, string>();
      out.set(selector, merged);
    }
    for (let i = 0; i < decl.length; i += 1) {
      const prop = decl.item(i);
      merged.set(prop, decl.getPropertyValue(prop));
    }
  }
  style.remove();
  parsed = out;
  return out;
}

function declsOf(selector: string): Map<string, string> {
  return rules().get(selector) ?? new Map();
}

const COLLAPSED_HEAD = '.console-sider.ant-layout-sider-collapsed .side-head';
const COLLAPSED_BTN = '.console-sider.ant-layout-sider-collapsed .side-head .ant-btn';

describe('侧栏头部排版契约（批次五百零五）', () => {
  it('折叠态头部必须竖排，且左右内边距归零（横排 45px 装不进 32px 可用宽）', () => {
    const d = declsOf(COLLAPSED_HEAD);
    expect(d.size, `${COLLAPSED_HEAD} 规则必须存在于 styles.css`).toBeGreaterThan(0);
    // ⭐ 竖排是根因修复：横排时两个 22/15px 元素 + 8px gap 必然挤满 32px 内容宽。
    expect(d.get('flex-direction')).toBe('column');
    // 左右内边距必须为 0：只要保留 12px 横向内边距，56 − 24 = 32px 又回到
    // 「两个图标塞不下」的原形态（竖排也只解决一半）。
    expect(d.get('padding-left')).toBe('0px');
    expect(d.get('padding-right')).toBe('0px');
  });

  it('折叠态折叠开关拿到 28×28 命中区（它是折叠态唯一的展开入口）', () => {
    const d = declsOf(COLLAPSED_BTN);
    expect(d.size, `${COLLAPSED_BTN} 规则必须存在于 styles.css`).toBeGreaterThan(0);
    expect(d.get('width')).toBe('28px');
    expect(d.get('height')).toBe('28px');
  });

  it('展开态头部保持横排（折叠态的竖排不得外溢成全局行为）', () => {
    const d = declsOf('.side-head');
    expect(d.size, '.side-head 规则必须存在于 styles.css').toBeGreaterThan(0);
    // 负对照：把 flex-direction:column 写进 .side-head（不带折叠态前缀）会让
    // 展开态「logo / 品牌名 / 开关」竖成一列——那是另一处视觉回归。
    expect(d.get('flex-direction')).not.toBe('column');
  });
});
