// 链画布编辑器纯工具：兄弟插入位计算 / 路径拼接 / 宽松 JSON 解析（ChainDagEditor 拆分件）。

// "1/then/0" → { prefix: "1/then", index: 1 }；顶层 "0" → { prefix: "", index: 1 }
export function siblingInsert(path: string): { prefix: string; index: number } {
  const segs = path.split('/');
  const index = Number(segs.pop()) + 1;
  return { prefix: segs.join('/'), index };
}

export function joinPath(prefix: string, index: number): string {
  return prefix ? `${prefix}/${index}` : `${index}`;
}

export function tryParse(raw: string, fallback: unknown): unknown {
  const t = raw.trim();
  if (t === '') return '';
  try {
    return JSON.parse(t) as unknown;
  } catch {
    return typeof fallback === 'string' || fallback === undefined ? raw : fallback;
  }
}
