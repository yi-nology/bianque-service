// localStorage 安全包装单源：隐私模式/禁用存储/配额满时 getItem/setItem 会抛
// SecurityError/QuotaExceededError。此前 9 个文件各自内联 try-catch（OverviewView 的
// lsGet/lsSet、authStore/themeStore 各写一份、client.ts 甚至裸调），三套形态并存。
// 约定：读不到/不可用返回 null（JSON 变体同），写失败静默；形状校验与业务兜底留给
// 调用方，这里只管「不抛」。

export function lsGetString(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function lsSetString(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    /* 隐私模式/配额满：静默降级为会话内状态 */
  }
}

export function lsRemove(key: string): void {
  try {
    localStorage.removeItem(key);
  } catch {
    /* 同上 */
  }
}

// JSON 读：缺失/解析失败/不可用一律 null；「是不是数组/对象」等形状校验留给调用方。
export function lsGetJSON(key: string): unknown {
  const raw = lsGetString(key);
  if (raw === null) return null;
  try {
    return JSON.parse(raw) as unknown;
  } catch {
    return null;
  }
}

export function lsSetJSON(key: string, value: unknown): void {
  lsSetString(key, JSON.stringify(value));
}
