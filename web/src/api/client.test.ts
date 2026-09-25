// @vitest-environment jsdom
// request() 的 401 分流回归（2026-09-22 215 首日实弹）：
// 1) 业务端点 401 → 全局登录框回调 + 通用文案（未登录或登录已过期）；
// 2) /api/v1/auth/* 自身的 401 → 原样信封（用户名或密码错误），不触发全局回调
//    ——登录框里输错密码必须看到表单内联的真实原因，而不是被劫持的 dev 话术。
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, post, setUnauthorizedHandler } from './client';

function mockFetchOnce(status: number, body: unknown) {
  const fn = vi.fn().mockResolvedValue(
    new Response(JSON.stringify(body), {
      status,
      headers: { 'Content-Type': 'application/json' },
    }),
  );
  vi.stubGlobal('fetch', fn);
  return fn;
}

describe('request 401 分流', () => {
  beforeEach(() => {
    localStorage.removeItem('bianque_token');
    localStorage.setItem('bianque_client_id', 'test-cid');
  });
  afterEach(() => vi.unstubAllGlobals());

  it('业务端点 401 → 触发全局回调 + 通用文案', async () => {
    mockFetchOnce(401, { code: 401, message: 'x' });
    const spy = vi.fn();
    setUnauthorizedHandler(spy);
    await expect(post('/api/v1/sessions', {})).rejects.toMatchObject({
      status: 401,
      message: '未登录或登录已过期，请重新登录',
    });
    expect(spy).toHaveBeenCalledTimes(1);
  });

  it('登录接口 401 → 保留服务端原因（用户名或密码错误），不触发全局回调', async () => {
    mockFetchOnce(401, { code: 401, message: '用户名或密码错误' });
    const spy = vi.fn();
    setUnauthorizedHandler(spy);
    await expect(post('/api/v1/auth/login', { username: 'a', password: 'b' })).rejects.toMatchObject({
      status: 401,
      message: '用户名或密码错误',
    });
    expect(spy).not.toHaveBeenCalled();
  });

  it('登录接口 200 正常返回 token', async () => {
    mockFetchOnce(200, { code: 0, data: { token: 't', username: 'a', role: 'admin' } });
    await expect(post('/api/v1/auth/login', { username: 'a', password: 'b' })).resolves.toMatchObject({
      token: 't',
    });
  });

  it('登录竞态：发出时无 token、响应处理时已登录（迟到匿名 401）→ 抛错但不弹全局框', async () => {
    // 2026-09-25 215 实弹：登录成功的 set() 清了 anonEscaped 闩，登录前在途请求的
    // 迟到 401 随即把刚关上的登录框又拉起且永不关闭。
    const fn = vi.fn().mockImplementation(async () => {
      localStorage.setItem('bianque_token', 'fresh'); // 响应回来前登录已生效
      return new Response(JSON.stringify({ code: 401, message: 'x' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      });
    });
    vi.stubGlobal('fetch', fn);
    const spy = vi.fn();
    setUnauthorizedHandler(spy);
    await expect(post('/api/v1/sessions', {})).rejects.toMatchObject({ status: 401 });
    expect(spy).not.toHaveBeenCalled();
  });

  it('真实过期：发出时带 token 仍 401 → 照常弹全局框', async () => {
    localStorage.setItem('bianque_token', 'expired');
    mockFetchOnce(401, { code: 401, message: 'x' });
    const spy = vi.fn();
    setUnauthorizedHandler(spy);
    await expect(post('/api/v1/sessions', {})).rejects.toMatchObject({ status: 401 });
    expect(spy).toHaveBeenCalledTimes(1);
  });
});

// ApiError 兜底口径（isAuthError 消费面）。
describe('ApiError', () => {
  it('status 字段保留 HTTP 码', () => {
    expect(new ApiError(401, 'x').status).toBe(401);
  });
});
