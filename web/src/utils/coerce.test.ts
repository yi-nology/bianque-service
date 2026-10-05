import { describe, expect, it } from 'vitest';
import { asRecord, num, prettyMultiline, str, strCoerce } from './coerce';

describe('str（严格版：只认 string）', () => {
  it('string 原样、非 string 一律空串', () => {
    expect(str('x')).toBe('x');
    expect(str(42)).toBe('');
    expect(str(null)).toBe('');
    expect(str(undefined)).toBe('');
    expect(str({ a: 1 })).toBe('');
  });
});

describe('strCoerce（强转版：标量转串，YAML 往返无损）', () => {
  it('string 原样、数字/布尔转串、空值回空串', () => {
    expect(strCoerce('x')).toBe('x');
    expect(strCoerce(8080)).toBe('8080');
    expect(strCoerce(true)).toBe('true');
    expect(strCoerce(null)).toBe('');
    expect(strCoerce(undefined)).toBe('');
  });
});

describe('num', () => {
  it('有限数字放行；NaN/Infinity/非数字回 undefined', () => {
    expect(num(1.5)).toBe(1.5);
    expect(num(Number.NaN)).toBeUndefined();
    expect(num(Number.POSITIVE_INFINITY)).toBeUndefined();
    expect(num('3')).toBeUndefined();
    expect(num(null)).toBeUndefined();
  });
});

describe('asRecord', () => {
  it('普通对象放行；数组/null/标量回 null', () => {
    expect(asRecord({ a: 1 })).toEqual({ a: 1 });
    expect(asRecord([1])).toBeNull();
    expect(asRecord(null)).toBeNull();
    expect(asRecord('s')).toBeNull();
  });
});

describe('prettyMultiline', () => {
  it('JSON 美化且字符串值内换行还原为真实换行', () => {
    // 值里是真实换行符（模型/运维多行输出的常态）；JSON.stringify 会把它转义成
    // 字面 \n 两字符，prettyMultiline 再还原回来。
    const out = prettyMultiline({ line: 'a\nb' });
    expect(out).toContain('"line": "a\nb"'); // 美化：键值仍在（值内已还原真实换行）
    expect(out).toContain('a\nb');
    expect(out).not.toContain('\\n');
  });
});
