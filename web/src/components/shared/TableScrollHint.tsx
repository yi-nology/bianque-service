// 表格横向滚动提示（批次四百七十二）。
//
// 缺陷本体：给表格加了 `scroll.x` 后，列宽总和 > 容器宽 ⇒ 出现横向滚动；
// 但 macOS 默认「滚动条只在滚动时绘制」⇒ **用户看不到「右边还有内容」**，
// 表现为「操作列的按钮凭空消失」（实弹：用户页「变更角色」按钮被裁在屏外，
// 页面无任何提示 ⇒ 像是渲染坏了）。
//
// ⇒ 本组件在表格容器右侧画一道**渐隐阴影**：内容被裁时出现、滚到底消失
//   （纯 CSS 渐变 + class 切换，不改表格本身）。
//
// ⚠️ **表格是异步渲染的**：组件挂载时表格可能还没有数据（首个 effect 里
//   querySelector 找不到 .ant-table-content）⇒ 只在挂载时查一次 ⇒ 提示永远不出现
//   （实弹：设置页用户表数据到达后仍无提示）。⇒ 用 MutationObserver 监听
//   表格出现，并在其尺寸变化时重算。
import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';

const SCROLL_SELECTOR = '.ant-table-content, .ant-table-body';

export function TableScrollHint({ children }: { children: ReactNode }) {
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const [scrollable, setScrollable] = useState(false);

  const update = useCallback(() => {
    const el = wrapRef.current?.querySelector(SCROLL_SELECTOR);
    if (!el) {
      setScrollable(false);
      return;
    }
    // 可横向滚动且**还没滚到底** ⇒ 需要提示（滚到底了右侧没被裁，提示应消失）。
    const canScroll = el.scrollWidth > el.clientWidth + 2;
    const atEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 2;
    setScrollable(canScroll && !atEnd);
  }, []);

  useEffect(() => {
    update();
    const wrap = wrapRef.current;
    if (!wrap) return;

    // 绑定滚动监听（表格出现后再绑）。
    let bound: HTMLElement | null = null;
    const bind = () => {
      const el = wrap.querySelector(SCROLL_SELECTOR);
      if (!el || el === bound) return;
      bound?.removeEventListener('scroll', update);
      bound = el as HTMLElement;
      bound.addEventListener('scroll', update, { passive: true });
      update();
    };
    bind();

    // 表格出现/内容变化的兜底：DOM 变动 ⇒ 重查并重绑。
    const mo = typeof MutationObserver !== 'undefined' ? new MutationObserver(bind) : null;
    mo?.observe(wrap, { childList: true, subtree: true });

    // 表格尺寸变化（列宽随数据变化、容器 resize）⇒ 重算可滚性。
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(update) : null;
    if (bound) ro?.observe(bound);
    mo?.observe(wrap, { childList: true, subtree: true });

    const winResize = () => update();
    window.addEventListener('resize', winResize);

    // 兜底轮询：数据异步到达后 DOM 尺寸变化不一定触发 ResizeObserver（表格行数
    // 变化可能不改变容器尺寸）⇒ 轻量定时重算（1.5s，页面存活期）。
    const timer = window.setInterval(update, 1500);

    return () => {
      bound?.removeEventListener('scroll', update);
      mo?.disconnect();
      ro?.disconnect();
      window.removeEventListener('resize', winResize);
      window.clearInterval(timer);
    };
  }, [update]);

  return (
    <div ref={wrapRef} className={`bq-table-scroll-hint${scrollable ? ' is-scrollable' : ''}`}>
      {children}
    </div>
  );
}
