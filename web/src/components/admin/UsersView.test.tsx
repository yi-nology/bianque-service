// UsersView 组件测试（jsdom，批次二百七十一）：名册角色标签渲染 + 本人行角色按钮
// 禁用（服务层「不可改自己」守卫的前端镜像）+ 导出/删除入口在位。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { App as AntApp } from 'antd';

vi.mock('../../api/auth', async (orig) => {
  const actual = await orig<typeof import('../../api/auth')>();
  return {
    ...actual,
    listUsers: vi.fn(async () => ({
      users: [
        { username: 'admin', role: 'admin' },
        { username: 'alice', role: 'user' },
        { username: 'vic', role: 'viewer' },
      ],
    })),
    setUserRole: vi.fn(async () => ({ username: 'alice', role: 'viewer' })),
    exportUserData: vi.fn(async () => ({ username: 'alice', bundle: '{}' })),
    eraseUserData: vi.fn(async () => ({ username: 'alice', anonymized_as: 'erased-2', total_rows: 7, report: '{}' })),
  };
});

vi.mock('../../store/authStore', () => ({
  useAuthStore: (sel: (s: unknown) => unknown) => sel({ identity: 'admin', role: 'admin', refresh: () => {} }),
}));

import { UsersView } from './UsersView';

describe('UsersView', () => {
  beforeAll(() => {
    window.matchMedia = ((q: string) => ({
      matches: false, media: q, onchange: null,
      addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
      dispatchEvent() { return false; },
    })) as unknown as typeof window.matchMedia;
  });
  afterEach(() => cleanup());

  it('名册三档角色标签渲染（管理员/用户/只读）', async () => {
    render(<AntApp><UsersView /></AntApp>);
    expect(await screen.findByText('admin')).toBeTruthy();
    expect(screen.getByText('管理员')).toBeTruthy();
    expect(screen.getByText('用户')).toBeTruthy();
    expect(screen.getByText('只读')).toBeTruthy(); // viewer 档标签（批267 词表）
  });

  it('本人行角色按钮禁用 + 导出/删除入口在位', async () => {
    render(<AntApp><UsersView /></AntApp>);
    expect(await screen.findByText('角色（本人不可改）')).toBeTruthy();
    expect(screen.getAllByText('变更角色').length).toBe(2); // 除本人外两行可改
    expect(screen.getAllByText('导出数据').length).toBe(3);
    // antd 双字 CJK 按钮自动插空格（「删 除」，批187 在案坑）——正则容差匹配。
    expect(screen.getAllByText(/删\s*除/).length).toBe(3);
  });
});
