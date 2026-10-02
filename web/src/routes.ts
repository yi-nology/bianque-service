// 页面注册表：导航顺序、分组、标签文案、AssetView 类型从这里唯一派生。
// 新增页面 = 在 ROUTES 追加一项 + App.tsx 页面映射表补一格（漏补编译报错）。
// 分组语义（spec 2026-09-19-console-workbench-simplify）：workbench=运维用户日常
// （默认直接可见），platform=平台作者工具（收进「平台管理」下拉，降低默认认知面）。
// adminOnly（2026-09-29 权限面收口）：页面全部 API 均挂 requireAdmin，导航对非 admin
// 隐藏（后端 403 兜底仍在）；未登录（anonymous）连 platform 组一起隐藏——侧栏不再
// 给无身份用户展示必然 401/403 的入口。
export const ROUTES = [
  { key: 'overview', label: '总览', group: 'workbench' },
  { key: 'sessions', label: '会话', group: 'workbench' },
  { key: 'approvals', label: '审批', group: 'workbench' },
  { key: 'automation', label: '自动化', group: 'workbench' },
  { key: 'knowledge', label: '知识', group: 'workbench' },
  { key: 'experts', label: '专家', group: 'platform' },
  { key: 'skills', label: '技能', group: 'platform' },
  { key: 'mcp', label: 'MCP', group: 'platform' },
  { key: 'plugins', label: '插件市场', group: 'platform' },
  { key: 'chains', label: '诊断链', group: 'platform' },
  { key: 'memory', label: '记忆档案', group: 'platform', adminOnly: true },
  { key: 'im', label: 'IM 通道', group: 'platform', adminOnly: true },
  { key: 'webhooks', label: '事件源', group: 'platform', adminOnly: true },
  { key: 'credentials', label: '配置', group: 'platform' },
  { key: 'accesslogs', label: '访问日志', group: 'platform', adminOnly: true },
  { key: 'invites', label: '邀请码', group: 'platform', adminOnly: true },
  { key: 'teams', label: '团队', group: 'platform', adminOnly: true },
  { key: 'evals', label: '评测', group: 'platform', adminOnly: true },
  { key: 'settings', label: '设置', group: 'platform', adminOnly: true },
] as const;

export type AssetView = (typeof ROUTES)[number]['key'];
export type RouteGroup = (typeof ROUTES)[number]['group'];

export const VIEW_KEYS: readonly AssetView[] = ROUTES.map((r) => r.key);

// 工作台组（AppHeader Segmented 直出）与平台管理组（Dropdown 菜单），顺序即展示顺序。
// 批次五十三续：技能/MCP 已作为「插件市场」页的内嵌资产 Tab（扩展中心），不再占顶级
// 导航；路由与 hash 深链（#/skills、#/mcp，专家抽屉/市场页跳转落点）保留。
export const HIDDEN_NAV: readonly string[] = ['skills', 'mcp'];

export function routeLabel(key: AssetView): string {
  return ROUTES.find((r) => r.key === key)?.label ?? key;
}

// adminOnly 判定（in 收窄：as const 联合类型上部分成员才有该字段）。
export function isAdminOnly(r: (typeof ROUTES)[number]): boolean {
  return 'adminOnly' in r && r.adminOnly === true;
}

// hash 形态 '#/<key>'；非页面形态（含旧 #approval=/#session= 深链）返回 null，由调用方决定回落。
export function parseViewHash(hash: string): AssetView | null {
  const m = hash.match(/^#\/([a-z]+)$/);
  if (!m) return null;
  return (VIEW_KEYS as readonly string[]).includes(m[1]) ? (m[1] as AssetView) : null;
}
