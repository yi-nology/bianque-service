// @vitest-environment jsdom
// 资产页 / 会话页滚动契约（批次四百七十八）。
//
// 缺陷本体：TableScrollHint 的包裹层 `.bq-table-scroll-hint` 是 Content
// （`display:flex; flex-direction:column; overflow:hidden`）的**直接子元素**，
// 但它自己**只有 `position:relative`、不是 flex 容器** ⇒ 内层滚动容器
// （`.page` 与 `.workbench-row`，二者都声明 `flex:1; min-height:0; overflow-y:auto`
// 之类）**丢了 flex 上下文** ⇒ 高度退化成内容自然高度 ⇒ 自身永不滚动
// ⇒ 超出视口的内容被 Content 的 `overflow:hidden` **静默裁死**。
//
// 实弹（批次四百七十八）：资产页（工作流等）上下滑不动，整页也不可滚
// （document scrollHeight == clientHeight）。**引入回归的提交是 94624d94**
// （批次四百七十二引入 TableScrollHint 包裹层时，未把 flex 链接回去）。
//
// ⭐ 判据读的是**CSSOM 解析后的声明值**，不是文本 grep：
//   · 改写法（`flex:1` vs `flex: 1` vs `flex:1 1 0%`）不应让判据假红；
//   · 少接一环（删掉 `min-height:0` / `display:flex` / `flex-grow`）必须让判据红。
//   · 值按 cssom 的归一化形态断言：`flex:1` ⇒ `flex-grow:1`；`min-height:0` ⇒ `0px`。
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, resolve } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
const cssText = readFileSync(resolve(here, 'styles.css'), 'utf8');

interface Rule {
  selector: string;
  decls: Map<string, string>;
}

let parsed: Rule[] | null = null;

/** styles.css → CSSOM 顶层样式规则（声明值为 cssom 归一化后的形态）。 */
function rules(): Rule[] {
  if (parsed) return parsed;
  const style = document.createElement('style');
  style.textContent = cssText;
  document.head.appendChild(style);
  const out: Rule[] = [];
  // ⭐ 同选择器可能有多条规则（CSS 里 `.chat-scroll` 就有两处）⇒ 按层叠**合并**
  // （后者覆盖前者），不能只取第一条——否则后一条的关键声明（如 min-height:0）
  // 会被漏读 ⇒ 判据假红。
  const bySelector = new Map<string, Map<string, string>>();
  for (const r of Array.from(style.sheet?.cssRules ?? [])) {
    if (!('selectorText' in r) || !('style' in r)) continue;
    const decl = (r as CSSStyleRule).style;
    const selector = (r as CSSStyleRule).selectorText.trim();
    let merged = bySelector.get(selector);
    if (!merged) {
      merged = new Map<string, string>();
      bySelector.set(selector, merged);
    }
    for (let i = 0; i < decl.length; i += 1) {
      const prop = decl.item(i);
      merged.set(prop, decl.getPropertyValue(prop));
    }
  }
  for (const [selector, decls] of bySelector) out.push({ selector, decls });
  style.remove();
  parsed = out;
  return out;
}

function declsOf(selector: string): Map<string, string> {
  return rules().find((r) => r.selector === selector)?.decls ?? new Map();
}

describe('滚动容器契约（批次四百七十八）', () => {
  it('TableScrollHint 包裹层必须接回 flex 链：display:flex + column + flex-grow:1 + min-height:0', () => {
    const d = declsOf('.bq-table-scroll-hint');
    expect(d.size, '.bq-table-scroll-hint 规则必须存在于 styles.css').toBeGreaterThan(0);
    // 它是 Content(flex column) 的直接子元素 ⇒ 自己必须是 flex 容器，
    // 否则内层 `.page` / `.workbench-row` 的 flex:1 / min-height:0 全部失效。
    expect(d.get('display')).toBe('flex');
    expect(d.get('flex-direction')).toBe('column');
    // flex-grow:1 ⇒ 包裹层占满 Content 的剩余高度（内容区才有确定高度可分）。
    expect(d.get('flex-grow')).toBe('1');
    // ⭐ flex-basis 必须是 0%（`flex: 1` = `1 1 0%`）：basis 若是 auto，
    // 包裹层高度又回到「内容自然高度」⇒ **正是本次缺陷的形态**（断链复发）
    // ⇒ 只断言 flex-grow 抓不住它。
    expect(d.get('flex-basis')).toBe('0%');
    // min-height:0 ⇒ 允许被压到内容高度以下（否则被内容撑高 ⇒ 内层永不滚动）。
    expect(d.get('min-height')).toBe('0px');
  });

  it('.page 资产页容器：靠 flex 拿高度 + 纵向滚动 + min-height:0', () => {
    const d = declsOf('.page');
    expect(d.get('overflow-y')).toBe('auto');
    expect(d.get('flex-grow')).toBe('1');
    expect(d.get('min-height')).toBe('0px');
  });

  it('.chat-scroll 会话时间线：靠 flex 拿高度 + 纵向滚动 + min-height:0', () => {
    const d = declsOf('.chat-scroll');
    expect(d.get('overflow-y')).toBe('auto');
    expect(d.get('flex-grow')).toBe('1');
    expect(d.get('min-height')).toBe('0px');
  });

  it('.settings-content 设置页右列：纵向滚动 + 靠 flex 拿宽度（横向 flex ⇒ 交叉轴 min-height:auto 按规范=0，可滚）', () => {
    const d = declsOf('.settings-content');
    expect(d.get('overflow-y')).toBe('auto');
    expect(d.get('flex-grow')).toBe('1');
    // 父 `.settings-shell` 是**横向** flex 且带 min-height:0 ⇒ 交叉轴上
    // min-height:auto 解析为 0 ⇒ 本列高度由父决定 ⇒ 内容超出即内部滚动。
    const shell = declsOf('.settings-shell');
    expect(shell.get('display')).toBe('flex');
    expect(shell.get('min-height')).toBe('0px');
  });

  it('会话空态 .welcome：短视口下必须有滚动出口，且用首尾 auto 外边距做安全居中', () => {
    const d = declsOf('.welcome');
    // ⚠️ 缺陷（批次五百零一实测）：vh=300 时输入卡下沿被裁 39px、vh=260 时 165px
    // **滚不回来**——容器 `justify-content:center` 且无滚动出口，溢出部分被
    // Content 的 `overflow:hidden` 静默裁死（与批次四百七十八同族）。
    expect(d.get('overflow-y'), '.welcome 必须能滚（短视口兜底）').toBe('auto');
    // ⭐ center + overflow 会裁掉顶部（溢出时上半部落到滚动原点之上，
    // scrollTop 无法为负 ⇒ 滚不回来）⇒ 居中必须交给首尾 auto 外边距。
    expect(d.get('justify-content'), '居中由 auto 外边距承担，不能用 center').toBe('flex-start');
    const first = declsOf('.welcome > :first-child');
    const last = declsOf('.welcome > :last-child');
    // 两条配重缺一条都会让空态在正常视口下偏上（视觉回归）。
    expect(first.get('margin-top'), '首子元素 margin-top:auto（上配重）').toBe('auto');
    expect(last.get('margin-bottom'), '末子元素 margin-bottom:auto（下配重）').toBe('auto');
  });

  it('不泛化「flex 撑高的滚动容器必须 min-height:0」——横向 flex 里该判据会误报', () => {
    // ⭐ 刻意**不**做泛化扫描：CSS 声明层读不出父容器的主轴方向，而
    // `min-height:auto` 只在**纵向主轴**上等于 content-based minimum size，
    // 横向 flex 里按规范解析为 0 ⇒ 横向 flex 内的滚动列（.settings-content /
    // .traj-ledger）本就**不需要** min-height:0，泛化扫描会把它们误判成缺陷
    // ⇒ 判据恒红 ⇒ 团队开始绕过它 ⇒ 判据死亡。
    // 故：只对**上下文明确**（父容器主轴已知）的滚动容器逐条断言。
    expect(declsOf('.traj-ledger').get('overflow-y')).toBe('auto');
    const split = declsOf('.traj-split');
    expect(split.get('display')).toBe('flex');
    expect(split.get('min-height')).toBe('0px');
  });
});
