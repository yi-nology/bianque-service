// TableScrollHint 契约测试（jsdom）（批次四百七十二）。
//
// 缺陷本体：表格加了 `scroll.x` 后，列宽总和 > 容器宽 ⇒ 出现横向滚动；
// 但 macOS 默认「滚动条只在滚动时绘制」⇒ **用户看不到「右边还有内容」**，
// 表现为「操作列的按钮凭空消失」（实弹：用户页「变更角色」按钮被裁在屏外，
// 页面无任何提示 ⇒ 像是渲染坏了）。
//
// ⇒ 组件在容器右侧画渐隐阴影：可横向滚动时显示、滚到底消失。
//
// ⚠️ jsdom 没有布局引擎 ⇒ 量不出真实 scrollWidth/clientWidth ⇒
//   判据用**可造假的量**：组件读 `.ant-table-content` 的 scrollWidth/clientWidth，
//   测试里用 Object.defineProperty 定义这两个属性（jsdom 允许覆盖只读属性）。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/react';
import { TableScrollHint } from './TableScrollHint';

/**
 * 造一个假的横向滚动容器。
 *
 * ⚠️ **不能直接 return DOM 元素当 React children**（React 不接受裸 DOM 节点 ⇒
 *   报 "Objects are not valid as a React child"）。⇒ 用 JSX 渲染一个 div，
 *   再把 scrollWidth/clientWidth 定义到它的 ref 上。
 */
function FakeScrollable({ scrollable }: { scrollable: boolean }) {
  const ref = (el: HTMLDivElement | null) => {
    if (!el) return;
    Object.defineProperty(el, 'scrollWidth', { value: scrollable ? 900 : 600, configurable: true });
    Object.defineProperty(el, 'clientWidth', { value: 600, configurable: true });
  };
  return <div ref={ref} className="ant-table-content" />;
}

beforeAll(() => {
  // jsdom 没有 ResizeObserver（组件用它监听尺寸变化）⇒ 垫一个空实现。
  if (!('ResizeObserver' in window)) {
    class Stub {
      observe(): void {}
      unobserve(): void {}
      disconnect(): void {}
    }
    (window as unknown as { ResizeObserver: unknown }).ResizeObserver = Stub;
  }
});

afterEach(() => cleanup());

describe('TableScrollHint（批次四百七十二）', () => {
  it('表格可横向滚动 ⇒ 容器加 is-scrollable（显示右侧渐隐提示）', async () => {
    const { container } = render(
      <TableScrollHint>
        <FakeScrollable scrollable />
      </TableScrollHint>,
    );
    const wrap = container.querySelector('.bq-table-scroll-hint') as HTMLElement;
    // ⚠️ 组件在 useEffect 里量测并 setState ⇒ React 的状态更新需 act/waitFor 推进
    await waitFor(() => {
      expect(wrap.classList.contains('is-scrollable')).toBe(true);
    });
  });

  it('表格不需要横向滚动 ⇒ 不加 is-scrollable（不显示无谓提示）', async () => {
    const { container } = render(
      <TableScrollHint>
        <FakeScrollable scrollable={false} />
      </TableScrollHint>,
    );
    const wrap = container.querySelector('.bq-table-scroll-hint') as HTMLElement;
    await waitFor(() => {
      expect(wrap.classList.contains('is-scrollable')).toBe(false);
    });
  });

  // ⚠️ 这一条是为了钉住「滚到底 ⇒ 提示消失」这个分支：
  //   少了 atEnd 判定时，滚到底仍显示渐隐（内容其实没被裁 ⇒ 提示是假的）。
  //   判据打在**类名**上（组件对「是否滚到底」的唯一可观测出口）。
  it('滚到最右 ⇒ 渐隐提示消失（右边已无被裁内容，提示不该继续误导）', async () => {
    const { container } = render(
      <TableScrollHint>
        <FakeScrollable scrollable />
      </TableScrollHint>,
    );
    const wrap = container.querySelector('.bq-table-scroll-hint') as HTMLElement;
    const el = container.querySelector('.ant-table-content') as HTMLElement;
    // 先确认「可滚动」时提示在
    await waitFor(() => {
      expect(wrap.classList.contains('is-scrollable')).toBe(true);
    });
    // 滚到最右：scrollLeft + clientWidth >= scrollWidth
    el.scrollLeft = el.scrollWidth - el.clientWidth;
    el.dispatchEvent(new Event('scroll'));
    await waitFor(() => {
      expect(wrap.classList.contains('is-scrollable')).toBe(false);
    });
  });

  // ⚠️ 这一条钉住「**表格异步出现**后提示仍生效」：
  //   组件挂载时表格可能还没有数据（querySelector 找不到 .ant-table-content）
  //   ⇒ 只在挂载时查一次 ⇒ 提示永远不出现（实弹：设置页用户表数据到达后仍无提示）。
  //   ⇒ 组件须在表格**后来出现**时也能绑上并算出可滚性。
  it('表格在挂载后才出现 ⇒ 提示随后也能生效（异步渲染不丢）', async () => {
    const { container } = render(
      <TableScrollHint>
        <div id="placeholder">尚未加载</div>
      </TableScrollHint>,
    );
    const wrap = container.querySelector('.bq-table-scroll-hint') as HTMLElement;
    // 初始没有表格 ⇒ 无提示
    expect(wrap.classList.contains('is-scrollable')).toBe(false);
    // 表格随后出现（模拟数据到达后的渲染）
    const late = document.createElement('div');
    late.className = 'ant-table-content';
    Object.defineProperty(late, 'scrollWidth', { value: 900, configurable: true });
    Object.defineProperty(late, 'clientWidth', { value: 600, configurable: true });
    wrap.querySelector('#placeholder')?.appendChild(late);
    // ⚠️ 判据必须**排除轮询兜底**（组件有 1.5s 定时重算）：否则即便去掉
    //   MutationObserver，用例也会等到轮询生效而绿 ⇒ 变异抓不到（实测踩过）。
    //   ⇒ 这里把轮询窗口压到远小于轮询周期：MutationObserver 是**同步微任务**
    //   触发的 ⇒ 立刻就该出现；轮询要 1.5s ⇒ 100ms 内断言即可区分。
    await waitFor(
      () => {
        expect(wrap.classList.contains('is-scrollable')).toBe(true);
      },
      { timeout: 100, interval: 10 },
    );
  });
});
