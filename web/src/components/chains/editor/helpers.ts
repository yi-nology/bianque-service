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

// slugHintOf 名称 → slug 片段（批617 新建态引导）：仅保留 ascii 小写/数字，其余字符
// （含中文、空格、符号）压成单个 '-'，首尾 '-' 剥掉，截断 40 字符。无可保留字符返回 ''。
// 判据：产出**必定**匹配 CUSTOM_SLUG_RE 的字符集（[a-z0-9-]），是否采用由调用方定。
export function slugHintOf(name: string): string {
  const s = name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40)
    .replace(/-+$/g, '');
  return s;
}
