// UsersView 组件测试（jsdom，批次二百七十一）：名册角色标签渲染 + 本人行角色按钮
// 禁用（服务层「不可改自己」守卫的前端镜像）+ 导出/删除入口在位。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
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

  it('本人行角色按钮禁用 + 导出/删除入口收在「更多」菜单', async () => {
    render(<AntApp><UsersView /></AntApp>);
    expect(await screen.findByText('角色（本人不可改）')).toBeTruthy();
    expect(screen.getAllByText('变更角色').length).toBe(2); // 除本人外两行可改
    // ⚠️ 批次四百七十二：导出数据/删除收进「更多」菜单（原先 4 个按钮平铺，400px 的
    //   操作列把主内容列挤成 0 宽）⇒ 断言改为「每行一个『更多』入口」。
    const more = screen.getAllByRole('button', { name: /更多操作/ });
    expect(more.length).toBe(3);
  });

  it('「更多」菜单含导出与删除两项，且删除带二次确认（收进菜单后必须补回确认）', async () => {
    render(<AntApp><UsersView /></AntApp>);
    const more = (await screen.findAllByRole('button', { name: /更多操作/ }))[0];
    // 打开菜单（antd Dropdown 默认 trigger=click，但 jsdom 下需 mousedown+mouseup
    // 才派发其内部的 open 状态变化——只 fireEvent.click 不触发）。
    fireEvent.mouseDown(more);
    fireEvent.mouseUp(more);
    fireEvent.click(more);
    // 菜单项在场。
    expect(await screen.findByText('导出数据')).toBeTruthy();
    expect(screen.getByText('删除个人数据')).toBeTruthy();
    // ⚠️ 删除是破坏性操作：菜单项点击后必须弹二次确认（Popconfirm 不再包按钮了）。
    // ⚠️ 断言写法：antd Modal.confirm 的标题被拆成多个文本节点 ⇒ 正则 findByText
    //   匹配不到整句 ⇒ 改为「确认框容器存在 + 容器内含关键片段」。
    fireEvent.click(screen.getByText('删除个人数据'));
    const confirmBox = await waitFor(() => {
      const el = document.querySelector('.ant-modal-confirm');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(confirmBox.textContent ?? '').toContain('全部个人数据');
  });
});
