// 页面注册表：导航顺序、标签文案、AssetView 类型从这里唯一派生。
// 新增页面 = 在 ROUTES 追加一项 + App.tsx 页面映射表补一格（漏补编译报错）。
export const ROUTES = [
  { key: 'overview', label: '总览' },
  { key: 'sessions', label: '会话' },
  { key: 'experts', label: '专家' },
  { key: 'skills', label: '技能' },
  { key: 'mcp', label: 'MCP' },
  { key: 'credentials', label: '配置' },
  { key: 'plugins', label: '插件' },
  { key: 'automation', label: '自动化' },
  { key: 'chains', label: '诊断链' },
  { key: 'knowledge', label: '知识' },
  { key: 'approvals', label: '审批' },
] as const;

export type AssetView = (typeof ROUTES)[number]['key'];

export const VIEW_KEYS: readonly AssetView[] = ROUTES.map((r) => r.key);

// hash 形态 '#/<key>'；非页面形态（含旧 #approval=/#session= 深链）返回 null，由调用方决定回落。
export function parseViewHash(hash: string): AssetView | null {
  const m = hash.match(/^#\/([a-z]+)$/);
  if (!m) return null;
  return (VIEW_KEYS as readonly string[]).includes(m[1]) ? (m[1] as AssetView) : null;
}
