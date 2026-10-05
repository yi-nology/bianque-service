// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { lsGetJSON, lsGetString, lsRemove, lsSetJSON, lsSetString } from './localStorage';

describe('localStorage 安全包装', () => {
  beforeEach(() => {
    localStorage.clear();
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('读写字符串往返', () => {
    expect(lsGetString('bq.test.k')).toBeNull();
    lsSetString('bq.test.k', 'v1');
    expect(lsGetString('bq.test.k')).toBe('v1');
    lsRemove('bq.test.k');
    expect(lsGetString('bq.test.k')).toBeNull();
  });

  it('JSON 往返；解析失败回 null（形状校验留给调用方）', () => {
    lsSetJSON('bq.test.j', { a: [1, 2] });
    expect(lsGetJSON('bq.test.j')).toEqual({ a: [1, 2] });
    lsSetString('bq.test.j', '{not-json');
    expect(lsGetJSON('bq.test.j')).toBeNull();
    expect(lsGetJSON('bq.test.missing')).toBeNull();
  });

  it('存储抛异常时不外泄：读回 null、写静默（隐私模式降级纪律）', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('quota', 'QuotaExceededError');
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new DOMException('denied', 'SecurityError');
    });
    expect(lsGetString('bq.test.k')).toBeNull();
    expect(lsGetJSON('bq.test.k')).toBeNull();
    expect(() => lsSetString('bq.test.k', 'v')).not.toThrow();
    expect(() => lsSetJSON('bq.test.k', { x: 1 })).not.toThrow();
    expect(() => lsRemove('bq.test.k')).not.toThrow();
  });
});
