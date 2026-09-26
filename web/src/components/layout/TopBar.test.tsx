// TopBar 断连胶囊布局测试（jsdom）：胶囊须与标题同属左簇（曾是 space-between 中间
// 子元素、被顶到栏中央悬着），连接正常时不渲染。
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
    const firstCluster = container.querySelector('.topbar > div');
    expect(firstCluster?.querySelector('.conn-chip')).not.toBeNull();
    expect(firstCluster?.querySelector('.topbar-title')).not.toBeNull();
  });

  it('连接正常不渲染胶囊', () => {
    render(<TopBar view="overview" showDisconnect={false} />);
    expect(document.querySelector('.conn-chip')).toBeNull();
  });
});
