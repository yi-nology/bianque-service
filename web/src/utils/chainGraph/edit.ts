// ── 编辑辅助纯函数（变量插入 / when.value 文本↔值 / default_value 类型化）──
//
// 纪律：面板里所有「文本 ↔ 结构」的换算都收在这里（纯函数、可单测），
// 组件只做渲染。这样「变量选择器插到光标处」「默认值按类型回写」这类接线
// 能被用例钉住，而不是只能在浏览器里肉眼验。
import type { GraphWhenVM } from './types';

// 光标区间（插入点）。
export interface CaretRange {
  start: number;
  end: number;
}

// 在光标处插入变量占位符（文本 + 新光标位置）。
// 越界/倒序的光标一律夹到合法范围——面板拿到的 selectionStart/End 理论上合法，
// 但夹一次比渲染出坏文本便宜。
export function insertVarToken(text: string, token: string, caret: CaretRange): { text: string; caret: number } {
  const len = text.length;
  const start = Math.max(0, Math.min(caret.start, len));
  const end = Math.max(start, Math.min(caret.end, len));
  return { text: `${text.slice(0, start)}${token}${text.slice(end)}`, caret: start + token.length };
}

// when.value 的文本形态：数组用逗号连接（面板里是一行文本输入框）。
export function whenValueToText(value: unknown): string {
  if (Array.isArray(value)) return value.map((v) => String(v)).join(',');
  if (value === undefined || value === null) return '';
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  return String(value);
}

// when.value 的值形态：in/contains 走列表（Go CompareGraphValue：in/contains 的
// want 是列表），其余走标量字符串。
export function whenValueFromText(op: string, text: string): unknown {
  if (op === 'in' || op === 'contains') {
    return text
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter((s) => s !== '');
  }
  return text;
}

// when 整体换算（面板 onChange 用）。
export function whenFromText(w: GraphWhenVM, text: string): GraphWhenVM {
  return { ...w, value: whenValueFromText(w.op, text) };
}

// ── default_value 类型化（Go 侧 DefaultValue 是 any：字符串/数字/布尔都合法）──

export type DefaultValueKind = 'string' | 'number' | 'boolean';

export const DEFAULT_VALUE_KINDS: DefaultValueKind[] = ['string', 'number', 'boolean'];

export const DEFAULT_VALUE_KIND_LABELS: Record<DefaultValueKind, string> = {
  string: '字符串',
  number: '数字',
  boolean: '布尔',
};

// 当前值的类型（缺省按字符串——面板默认给文本输入）。
export function defaultValueKind(value: unknown): DefaultValueKind {
  if (typeof value === 'number') return 'number';
  if (typeof value === 'boolean') return 'boolean';
  return 'string';
}

// 值的文本形态（面板输入框的初值）。
export function defaultValueToText(value: unknown): string {
  if (value === undefined || value === null) return '';
  if (typeof value === 'string') return value;
  if (typeof value === 'boolean') return value ? 'true' : 'false';
  return String(value);
}

// 文本 → 值（按类型序列化：数字走 Number、布尔走 true/false、字符串原样）。
// 空文本 = 未填（undefined）——Go 侧 default_value 缺省即 nil。
export function defaultValueFromText(kind: DefaultValueKind, text: string, prev?: unknown): unknown {
  switch (kind) {
    case 'number': {
      const t = text.trim();
      if (t === '') return undefined;
      const n = Number(t);
      if (Number.isFinite(n)) return n;
      return typeof prev === 'number' ? prev : 0;
    }
    case 'boolean': {
      const t = text.trim().toLowerCase();
      if (t === 'true' || t === '1' || t === 'yes') return true;
      if (t === 'false' || t === '0' || t === 'no') return false;
      return typeof prev === 'boolean' ? prev : false;
    }
    default:
      return text;
  }
}

// 切换类型时的值迁移（尽量保住用户已填的内容；保不住就落类型缺省）。
export function convertDefaultValue(value: unknown, kind: DefaultValueKind): unknown {
  switch (kind) {
    case 'number': {
      const t = defaultValueToText(value).trim();
      if (t === '') return 0;
      const n = Number(t);
      return Number.isFinite(n) ? n : 0;
    }
    case 'boolean': {
      const t = defaultValueToText(value).trim().toLowerCase();
      return t === 'true' || t === '1' || t === 'yes';
    }
    default:
      return defaultValueToText(value);
  }
}
