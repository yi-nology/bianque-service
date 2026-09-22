// 401 全局处置回归（2026-09-22 215 开鉴权首日实弹）：登录框关闭后闩住自动弹起。
// 场景还原：会话列表 10s 轮询在未登录态每次 401 → 无闩时登录框关掉又被拉起的死循环。
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useAuthStore } from '../store/authStore';
import { handleUnauthorized } from './unauthorized';

const reset = () =>
  useAuthStore.setState({ loginOpen: false, anonEscaped: false });

describe('handleUnauthorized 登录框闩', () => {
  beforeEach(reset);

  it('未登录首次 401 → 自动弹登录框', () => {
    handleUnauthorized();
    expect(useAuthStore.getState().loginOpen).toBe(true);
  });

  it('登录框已开时重复 401 → 幂等不抖动', () => {
    handleUnauthorized();
    handleUnauthorized();
    handleUnauthorized();
    expect(useAuthStore.getState().loginOpen).toBe(true);
  });

  it('用户关闭登录框（置闩）→ 后续 401 不再自动弹', () => {
    handleUnauthorized();
    // 用户点「暂不登录」/右上角 ×：LoginDialog onCancel 路径
    useAuthStore.getState().setAnonEscaped(true);
    useAuthStore.getState().setLoginOpen(false);
    // 跨至少两个 10s 轮询周期
    handleUnauthorized();
    handleUnauthorized();
    handleUnauthorized();
    expect(useAuthStore.getState().loginOpen).toBe(false);
  });

  it('登录成功自动清闩 → token 再次失效（401）会重新提示', () => {
    useAuthStore.getState().setAnonEscaped(true);
    // 登录成功路径置 anonEscaped=false（与 store.login 成功分支同形态）
    useAuthStore.setState({ loginOpen: false, anonEscaped: false });
    handleUnauthorized();
    expect(useAuthStore.getState().loginOpen).toBe(true);
  });
});
