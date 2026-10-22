// TopBar 断连胶囊布局测试（jsdom）：胶囊须与标题同属左簇（曾是 space-between 中间
// 子元素、被顶到栏中央悬着），连接正常时不渲染。
// octop 对标后顶栏改形态「页面标题行」（PageShell 标题行契约），类名随之从
// .topbar/.topbar-title 迁到 .page-title-row/.page-title-head/.page-title——
// 断言的是同一条纪律（胶囊不悬空），不是某个类名的字面量。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { TopBar } from './TopBar';
import { useAuthStore } from '../../store/authStore';

describe('TopBar 断连胶囊布局', () => {
  afterEach(() => {
    cleanup();
    useAuthStore.setState({ identity: 'anon', role: 'anonymous', remaining: -1, defaultPassword: false });
  });

  it('断连时渲染胶囊，且落在标题左簇容器内（不再悬在栏中央）', () => {
    const { container } = render(<TopBar view="sessions" showDisconnect />);
    expect(screen.getByRole('status', { name: /连接断开/ })).toBeTruthy();
    const titleBlock = container.querySelector('.page-title-block');
    expect(titleBlock?.querySelector('.conn-chip')).not.toBeNull();
    expect(titleBlock?.querySelector('.page-title')).not.toBeNull();
  });

  it('连接正常不渲染胶囊', () => {
    render(<TopBar view="overview" showDisconnect={false} />);
    expect(document.querySelector('.conn-chip')).toBeNull();
  });
});
