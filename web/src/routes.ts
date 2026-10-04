// 页面注册表：导航顺序、分组、标签文案、AssetView 类型从这里唯一派生。
// 新增页面 = 在 ROUTES 追加一项 + App.tsx 页面映射表补一格（漏补编译报错）。
// 分组语义（批次一百零五侧栏信息架构重设计）：workbench=运维用户日常；
// platform=平台资产，sub 再分「能力/集成」两小节；admin=治理与管理。
// adminOnly（2026-09-29 权限面收口）：页面全部 API 均挂 requireAdmin，导航对非 admin
// 隐藏（后端 403 兜底仍在）；未登录（anonymous）连 platform/admin 组一起隐藏——侧栏
// 不再给无身份用户展示必然 401/403 的入口。settings 不占导航组：入口固定在侧栏底部
// （全员可见，页内个人段/平台段分层），路由保留供深链（#/settings?tab=…）。
export const ROUTES = [
  { key: 'overview', label: '总览', group: 'workbench' },
  { key: 'sessions', label: '会话', group: 'workbench' },
  { key: 'approvals', label: '审批', group: 'workbench' },
  { key: 'automation', label: '自动化', group: 'workbench' },
  { key: 'knowledge', label: '知识', group: 'workbench' },
  { key: 'experts', label: '专家', group: 'platform', sub: '能力' },
  { key: 'skills', label: '技能', group: 'platform', sub: '能力' },
  { key: 'mcp', label: 'MCP', group: 'platform', sub: '能力' },
  { key: 'plugins', label: '插件市场', group: 'platform', sub: '能力' },
  { key: 'chains', label: '诊断链', group: 'platform', sub: '能力' },
  { key: 'im', label: 'IM 通道', group: 'platform', sub: '集成', adminOnly: true },
  { key: 'webhooks', label: '事件源', group: 'platform', sub: '集成', adminOnly: true },
  { key: 'tickets', label: '工单源', group: 'platform', sub: '集成', adminOnly: true }, // 批次一百一十七补页（端点九十二起）
  { key: 'memory', label: '记忆档案', group: 'platform', sub: '集成', adminOnly: true },
  { key: 'credentials', label: '凭证', group: 'admin' },
  { key: 'accesslogs', label: '访问日志', group: 'admin', adminOnly: true },
  { key: 'invites', label: '邀请码', group: 'admin', adminOnly: true },
  { key: 'teams', label: '团队', group: 'admin' }, // 批次一百一十四：非 admin 可见（团队长自治视图；名册仍 admin）
  { key: 'evals', label: '评测', group: 'admin', adminOnly: true },
  { key: 'settings', label: '设置', group: 'admin' },
] as const;

export type AssetView = (typeof ROUTES)[number]['key'];
export type RouteGroup = (typeof ROUTES)[number]['group'];

export const VIEW_KEYS: readonly AssetView[] = ROUTES.map((r) => r.key);

// 导航隐藏但路由保留（深链可达）：skills/mcp 已作为「插件市场」页的内嵌资产 Tab
// （扩展中心）；settings 入口固定在侧栏底部（不占导航组）。
// 批次五十三续 + 批次一百零五。
export const HIDDEN_NAV: readonly string[] = ['skills', 'mcp', 'settings'];

export function routeLabel(key: AssetView): string {
  return ROUTES.find((r) => r.key === key)?.label ?? key;
}

// adminOnly 判定（in 收窄：as const 联合类型上部分成员才有该字段）。
export function isAdminOnly(r: (typeof ROUTES)[number]): boolean {
  return 'adminOnly' in r && r.adminOnly === true;
}

// 平台组内小节标题（能力/集成）；其余组无小节。
export function subOf(r: (typeof ROUTES)[number]): string | undefined {
  return 'sub' in r ? r.sub : undefined;
}

// hash 形态 '#/<key>' 与 '#/<key>?<query>'（settings 的 tab 深链）；非页面形态
// （含旧 #approval=/#session= 深链与 #/share/<token>）返回 null，由调用方决定回落。
export function parseViewHash(hash: string): AssetView | null {
  const m = hash.match(/^#\/([a-z]+)(?:\?.*)?$/);
  if (!m) return null;
  return (VIEW_KEYS as readonly string[]).includes(m[1]) ? (m[1] as AssetView) : null;
}
