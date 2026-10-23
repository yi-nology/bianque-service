// 编辑辅助纯函数单测（变量插入 / when.value 文本↔值 / default_value 类型化 / 长边曲线）。
import { describe, expect, it } from 'vitest';
import {
  EDGE_LONG_DX,
  convertDefaultValue,
  defaultValueFromText,
  defaultValueKind,
  defaultValueToText,
  edgeCurve,
  insertVarToken,
  whenValueFromText,
  whenValueToText,
} from './index';

describe('变量插入（插到光标处，不是追加到末尾）', () => {
  it('光标在中间 ⇒ 插到光标处，光标落在插入内容之后', () => {
    const r = insertVarToken('ab', '{{n1.output}}', { start: 1, end: 1 });
    expect(r.text).toBe('a{{n1.output}}b');
    expect(r.caret).toBe(1 + '{{n1.output}}'.length);
  });

  it('有选区 ⇒ 替换选区', () => {
    const r = insertVarToken('hello world', 'X', { start: 6, end: 11 });
    expect(r.text).toBe('hello X');
    expect(r.caret).toBe(7);
  });

  it('越界/倒序光标被夹到合法范围（不产出坏文本）', () => {
    expect(insertVarToken('ab', 'X', { start: 99, end: 99 }).text).toBe('abX');
    expect(insertVarToken('ab', 'X', { start: 5, end: 1 }).text).toBe('abX');
  });

  it('空文本 + 无光标 ⇒ 追加（退化路径）', () => {
    expect(insertVarToken('', 'X', { start: 0, end: 0 }).text).toBe('X');
  });
});

describe('when.value 文本 ↔ 值', () => {
  it('in/contains ⇒ 列表（逗号分隔，空白剔除）', () => {
    expect(whenValueFromText('in', 'a, b，c')).toEqual(['a', 'b', 'c']);
    expect(whenValueFromText('contains', 'io,disk')).toEqual(['io', 'disk']);
  });

  it('eq/ne ⇒ 标量字符串', () => {
    expect(whenValueFromText('eq', 'low')).toBe('low');
    expect(whenValueFromText('ne', ' 1 ')).toBe(' 1 ');
  });

  it('值 ⇒ 文本：列表逗号连接，布尔显式 true/false，缺省空串', () => {
    expect(whenValueToText(['a', 'b'])).toBe('a,b');
    expect(whenValueToText(true)).toBe('true');
    expect(whenValueToText(false)).toBe('false');
    expect(whenValueToText(undefined)).toBe('');
    expect(whenValueToText(3)).toBe('3');
  });
});

describe('default_value 类型化', () => {
  it('类型判定：数字/布尔/字符串', () => {
    expect(defaultValueKind(1)).toBe('number');
    expect(defaultValueKind(true)).toBe('boolean');
    expect(defaultValueKind('x')).toBe('string');
    expect(defaultValueKind(undefined)).toBe('string');
  });

  it('文本形态：数字/布尔显式化，字符串原样', () => {
    expect(defaultValueToText(5)).toBe('5');
    expect(defaultValueToText(false)).toBe('false');
    expect(defaultValueToText('abc')).toBe('abc');
    expect(defaultValueToText(undefined)).toBe('');
  });

  it('文本 ⇒ 值：按类型序列化（回写 YAML 即标量而非字符串）', () => {
    expect(defaultValueFromText('number', '42')).toBe(42);
    expect(defaultValueFromText('boolean', 'true')).toBe(true);
    expect(defaultValueFromText('boolean', 'FALSE')).toBe(false);
    expect(defaultValueFromText('string', '42')).toBe('42');
    expect(defaultValueFromText('number', '')).toBeUndefined();
    expect(defaultValueFromText('number', 'abc', 7)).toBe(7);
  });

  it('切换类型时尽量保住已填内容', () => {
    expect(convertDefaultValue('12', 'number')).toBe(12);
    expect(convertDefaultValue('true', 'boolean')).toBe(true);
    expect(convertDefaultValue(12, 'string')).toBe('12');
    expect(convertDefaultValue(undefined, 'number')).toBe(0);
  });
});

describe('长边曲线（中点偏移）', () => {
  it('短边（横向跨度小）保持竖向 S 形三次贝塞尔', () => {
    const c = edgeCurve(100, 0, 120, 200);
    expect(c.d).toContain('C');
    expect(c.mid.x).toBe(110);
    expect(c.mid.y).toBe(100);
  });

  it('长边走中点偏移的二次贝塞尔：中点明显偏离直线（绕开中间节点）', () => {
    const c = edgeCurve(0, 0, 400, 200);
    expect(c.d).toContain('Q');
    const straightMid = { x: 200, y: 100 };
    const off = Math.hypot(c.mid.x - straightMid.x, c.mid.y - straightMid.y);
    expect(off).toBeGreaterThan(10);
    // 中点仍在两端点的包围盒附近（别飞出去）
    expect(c.mid.x).toBeGreaterThan(-50);
    expect(c.mid.x).toBeLessThan(450);
  });

  it('分界：横向跨度恰好等于阈值走短边形态', () => {
    expect(edgeCurve(0, 0, EDGE_LONG_DX, 100).d).toContain('C');
    expect(edgeCurve(0, 0, EDGE_LONG_DX + 1, 100).d).toContain('Q');
  });
});
