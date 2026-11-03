// 用户可读错误文案（批次四百七十）。
//
// 缺陷本体：服务端 5xx 经 middleware 折叠成**英文黑话**（"internal server error"），
// 前端 `errMsg` 直接透传 ⇒ 用户在工作台面板里看到一串英文，既不知道发生了什么、
// 更不知道该做什么（实弹：目标主机文件面不可用 ⇒ 面板裸显 "internal server error"）。
//
// ⇒ 判据：① 通用 5xx 码 ⇒ 翻译成可行动的中文；② 服务端已给中文 ⇒ 原样透传
//   （不覆盖具体原因）；③ 业务错误码（4xx）⇒ 不翻译（服务端已说清原因）。
import { describe, expect, it } from 'vitest';
import { ApiError, errMsgUser } from './client';

describe('errMsgUser 用户可读错误（批次四百七十）', () => {
  it('服务端 500 英文黑话 ⇒ 译成中文可行动提示，并保留原文', () => {
    const msg = errMsgUser(new ApiError(500, 'internal server error'), '目录加载失败');
    expect(msg).toContain('服务端内部错误');
    expect(msg).toContain('internal server error'); // 原文保留，供排障
  });

  it('服务端已给中文 ⇒ 原样透传（不覆盖具体原因）', () => {
    const msg = errMsgUser(new ApiError(500, '目标主机文件面不可用'), '目录加载失败');
    expect(msg).toBe('目标主机文件面不可用');
  });

  it('业务错误码（4xx）⇒ 不翻译（服务端已说清原因）', () => {
    expect(errMsgUser(new ApiError(404, '会话不存在'), '目录加载失败')).toBe('会话不存在');
    expect(errMsgUser(new ApiError(403, '无权访问该团队'), '目录加载失败')).toBe('无权访问该团队');
  });

  it('503/504 各自有对应的中文说法', () => {
    expect(errMsgUser(new ApiError(503, 'service unavailable'), 'x')).toContain('暂不可用');
    expect(errMsgUser(new ApiError(504, 'gateway timeout'), 'x')).toContain('超时');
  });

  it('非 Error 抛出 ⇒ 回落 fallback（与 errMsg 同语义）', () => {
    expect(errMsgUser('裸字符串', '目录加载失败')).toBe('目录加载失败');
    expect(errMsgUser(null, '目录加载失败')).toBe('目录加载失败');
  });

  it('英文 message 判据只看「是否纯英文」——含中文即视为可读', () => {
    // 混合文案：含中文 ⇒ 视为服务端已给可读信息
    expect(errMsgUser(new ApiError(500, 'failed: 目标主机不可达'), 'x')).toBe('failed: 目标主机不可达');
  });
});
