// UserMenu 身份菜单判据（jsdom，批次四百四十九）。
//
// 钉的是一次**差点出事**的迁移：顶栏那组「ADMIN / 用户名 / 修改密码 / 退出」整块
// 删除后，「修改密码」此前**只**存在于顶栏 ⇒ 删掉它就没有改密出口了——而服务端
// 在初始口令治理下对除改密面外的 API 一律 403 ⇒ 管理员会被锁在门外。
// ⇒ 判据钉住：改密入口在**侧栏菜单**里，且菜单同时保有设置/明暗/退出。
// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { UserMenu } from './UserMenu';
import { useAuthStore } from '../../store/authStore';

describe('UserMenu 身份菜单', () => {
  afterEach(() => {
    cleanup();
    useAuthStore.setState({ identity: 'admin', role: 'admin' });
  });

  it('展开后含设置 / 修改密码 / 明暗切换 / 退出登录', () => {
    // store 初始 role='anonymous'（authStore.ts:43）⇒ 必须在**渲染前**设成登录态，
    // 否则渲染的是「未登录 · 点此登录」分支（菜单根本没渲染）。
    useAuthStore.setState({ identity: 'admin', role: 'admin' });
    render(<UserMenu collapsed={false} onOpenSettings={() => {}} />);
    // 触发器：<button class="side-user-trigger">（Popover 触发器）
    const trigger = document.querySelector('.side-user-trigger') as HTMLElement;
    expect(trigger).toBeTruthy();
    fireEvent.click(trigger);
    expect(screen.getByText('设置')).toBeTruthy();
    // 改密出口：顶栏删除后这是唯一入口（判据在案）。
    expect(screen.getByText('修改密码')).toBeTruthy();
    expect(screen.getByText(/切换为/)).toBeTruthy();
    expect(screen.getByText('退出登录')).toBeTruthy();
  });

  it('匿名态给直白的登录入口（不弹菜单）', () => {
    useAuthStore.setState({ role: 'anonymous' });
    render(<UserMenu collapsed={false} onOpenSettings={() => {}} />);
    expect(screen.getByText(/未登录/)).toBeTruthy();
    expect(document.querySelector('.side-user-trigger')).toBeNull();
  });
});
