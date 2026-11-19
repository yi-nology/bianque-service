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

// 批次四百四十九：顶栏身份区（ADMIN / 用户名 / 修改密码 / 退出）整块删除——
// 它与侧栏底部用户菜单（设置 / 明暗 / 退出登录）功能重复。判据钉住两件事：
//  1. 顶栏**不再**渲染那组（避免有人「顺手加回来」造成重复入口）；
//  2. 「默认口令」红标**仍在**（服务端强制改密时它是紧急出口，删了会锁死管理员）。
describe('TopBar 身份区已删除（批次四百四十九）', () => {
  afterEach(() => {
    cleanup();
    useAuthStore.setState({ identity: 'admin', role: 'admin', remaining: -1, defaultPassword: false });
  });

  it('登录态：顶栏不渲染 ADMIN 徽标 / 用户名 / 修改密码 / 退出按钮', () => {
    render(<TopBar view="overview" showDisconnect={false} />);
    expect(screen.queryByText('ADMIN')).toBeNull();
    expect(screen.queryByRole('button', { name: '修改密码' })).toBeNull();
    expect(screen.queryByRole('button', { name: '退出' })).toBeNull();
    // 侧栏底部已有同名入口（UserMenu）⇒ 顶栏这组是重复。
  });

  it('登录态：匿名态的「登录 / 注册」入口不受影响', () => {
    useAuthStore.setState({ role: 'anonymous' });
    render(<TopBar view="overview" showDisconnect={false} />);
    expect(screen.getByRole('button', { name: /登录 \/ 注册/ })).toBeTruthy();
  });

  it('初始口令红标仍在（强制改密的紧急出口不能删）', () => {
    useAuthStore.setState({ defaultPassword: true });
    render(<TopBar view="overview" showDisconnect={false} />);
    expect(screen.getByText('默认口令')).toBeTruthy();
  });
});

// 批次六百一十五：设置页标题行从「设置 · X / 平台配置」升级为「设置 · X / 该 Tab
// 的一句话职能」。副标题此前 21 个 Tab 共用「平台配置」一句（等于没有导航信息），
// 现在与菜单文案同源（routes 的 SETTINGS_BASE_META + VIEW_SUBTITLES）。
describe('TopBar 设置页标题行（批次六百一十五）', () => {
  afterEach(() => {
    cleanup();
    window.location.hash = '';
    useAuthStore.setState({ identity: 'admin', role: 'admin', remaining: -1, defaultPassword: false });
  });

  it('基础段：标题带 Tab 名 + 一句话副标题', () => {
    window.location.hash = '#/settings?tab=governance';
    useAuthStore.setState({ role: 'admin', identity: 'admin' });
    render(<TopBar view="settings" showDisconnect={false} />);
    expect(screen.getByText('设置 · 治理')).toBeTruthy();
    expect(screen.getByText('审批超时、执行闸与语义路由')).toBeTruthy();
  });

  it('资产段：副标题取该页职能说明，不再统一「平台配置」', () => {
    window.location.hash = '#/settings?tab=diagnostics';
    useAuthStore.setState({ role: 'admin', identity: 'admin' });
    render(<TopBar view="settings" showDisconnect={false} />);
    expect(screen.getByText('设置 · 诊断包')).toBeTruthy();
    expect(screen.getByText('一键诊断包（排障取证）')).toBeTruthy();
    expect(screen.queryByText('平台配置')).toBeNull();
  });

  it('非 admin 深链平台段被钳制：标题回落「外观」（内容落哪标题写哪）', () => {
    window.location.hash = '#/settings?tab=governance';
    useAuthStore.setState({ role: 'user', identity: 'u1' });
    render(<TopBar view="settings" showDisconnect={false} />);
    expect(screen.queryByText('设置 · 治理')).toBeNull();
    expect(screen.getByText('设置 · 外观')).toBeTruthy();
    expect(screen.getByText('主题模式与品牌色板')).toBeTruthy();
  });
});
