// 页面注册表：导航顺序、分组、标签文案、AssetView 类型从这里唯一派生。
// 新增页面 = 在 ROUTES 追加一项 + App.tsx 页面映射表补一格（漏补编译报错）。
// 分组语义（批次一百二十五信息架构重排，学 ZCode 极简侧栏）：
//   workbench=侧栏导航（运维日常五项）；settings=设置页内嵌 Tab（sub 分「能力/集成/管理」
//   三小节，经侧栏底部齿轮进入）。旧资产深链（#/experts 等）由 assetNavStore 统一翻译为
//   #/settings?tab=<key>，外链/自动化回链不断。
// adminOnly（2026-09-29 权限面收口）：页面全部 API 均挂 requireAdmin，菜单对非 admin
// 隐藏（后端 403 兜底仍在）；未登录（anonymous）只见个人段——必然 401/403 的入口不展示。
export const ROUTES = [
  { key: 'overview', label: '总览', group: 'workbench' },
  { key: 'sessions', label: '会话', group: 'workbench' },
  { key: 'approvals', label: '审批', group: 'workbench' },
  { key: 'workflows', label: '工作流', group: 'workbench' },
  { key: 'knowledge', label: '知识', group: 'workbench' },
  { key: 'experts', label: '专家', group: 'settings', sub: '能力' },
  { key: 'skills', label: '技能', group: 'settings', sub: '能力' },
  { key: 'mcp', label: 'MCP', group: 'settings', sub: '能力' },
  { key: 'plugins', label: '插件市场', group: 'settings', sub: '能力' },
  { key: 'myplugins', label: '我的插件', group: 'settings', sub: '能力' },
  { key: 'im', label: 'IM 通道', group: 'settings', sub: '集成', adminOnly: true },
  { key: 'webhooks', label: '事件源', group: 'settings', sub: '集成', adminOnly: true },
  { key: 'tickets', label: '工单源', group: 'settings', sub: '集成', adminOnly: true }, // 批次一百一十七补页（端点九十二起）
  { key: 'memory', label: '记忆档案', group: 'settings', sub: '集成', adminOnly: true },
  { key: 'extapi', label: '外部接入', group: 'settings', sub: '集成', adminOnly: true }, // 批次四百五十四：工作流 → 可嵌入小气泡（网关挂件 + REST + SSE）
  { key: 'credentials', label: '凭证', group: 'settings', sub: '管理' },
  { key: 'accesslogs', label: '访问日志', group: 'settings', sub: '管理', adminOnly: true },
  { key: 'auditlogs', label: '审计日志', group: 'settings', sub: '管理', adminOnly: true }, // 批次二百七十一：管理动作哈希链面（批266 端点消费）
  { key: 'users', label: '用户', group: 'settings', sub: '管理', adminOnly: true }, // 批次二百七十一：全局角色变更+GDPR 导出/删除（批267/268 端点消费）
  { key: 'invites', label: '邀请码', group: 'settings', sub: '管理', adminOnly: true },
  { key: 'teams', label: '团队', group: 'settings', sub: '管理' }, // 批次一百一十四：非 admin 可见（团队长自治视图；名册仍 admin）
  { key: 'evals', label: '评测', group: 'settings', sub: '管理', adminOnly: true },
  { key: 'feedback', label: '反馈', group: 'settings', sub: '管理', adminOnly: true }, // 批次五百五十六 C：后端 GET /api/v1/feedback 已有读面，此前界面零出口
  { key: 'diagnostics', label: '诊断包', group: 'settings', sub: '管理', adminOnly: true }, // 批次四百四十七：早实现但零曝光的能力（台账 §1.5）
  { key: 'settings', label: '设置', group: 'settings' },
] as const;

export type AssetView = (typeof ROUTES)[number]['key'];
export type RouteGroup = (typeof ROUTES)[number]['group'];

export const VIEW_KEYS: readonly AssetView[] = ROUTES.map((r) => r.key);

// 设置菜单里不展示、但路由保留（深链可达）的键：skills/mcp 已作为「插件市场」页的
// 内嵌资产 Tab（扩展中心）；settings 是本页自身。批次五十三续 + 批次一百零五。
export const HIDDEN_NAV: readonly string[] = ['skills', 'mcp', 'settings'];

export function routeLabel(key: AssetView): string {
  return ROUTES.find((r) => r.key === key)?.label ?? key;
}

// adminOnly 判定（in 收窄：as const 联合类型上部分成员才有该字段）。
export function isAdminOnly(r: (typeof ROUTES)[number]): boolean {
  return 'adminOnly' in r && r.adminOnly === true;
}

// 设置组内小节标题（能力/集成/管理）；工作台组无小节。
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

// ── 设置页内嵌资产 Tab（批次一百二十五）──
// group=settings 且不在 HIDDEN_NAV 的键 = 设置页左菜单的资产段；旧深链翻译目标。
export const SETTINGS_TAB_KEYS: readonly AssetView[] = ROUTES
  .filter((r) => r.group === 'settings' && !HIDDEN_NAV.includes(r.key))
  .map((r) => r.key);

// 资产键 → 设置页 tab 深链；非资产键返回 null（assetNavStore 导航与 hashchange 同步
// 都经此处翻译，保证 #/experts 形态的外链/回链落到设置页对应段）。
export function settingsHashOf(view: AssetView): string | null {
  return SETTINGS_TAB_KEYS.includes(view) ? `#/settings?tab=${view}` : null;
}

// 设置菜单可见性（与旧侧栏规则同源）：匿名整段不可见；非 admin 隐 adminOnly 项。
export function visibleSettingsTabs(role: 'admin' | 'user' | 'anonymous'): readonly AssetView[] {
  if (role === 'anonymous') return [];
  return SETTINGS_TAB_KEYS.filter((k) => {
    const r = ROUTES.find((x) => x.key === k);
    return r ? !isAdminOnly(r) || role === 'admin' : false;
  });
}

// 页面副标题（octop PageShell 标题行契约：标题 20px/600 + 副标题 13px 次级色）。
// 写「这一页管什么」的事实短句，不写形容词——副标题是导航信息不是文案位。
// 设置页基础段（外观/账户/模型/治理/通知）不属资产 ROUTES，元数据见
// SETTINGS_BASE_META；两侧共用 settingsTabLabel/settingsTabSubtitle 读口。
export const VIEW_SUBTITLES: Partial<Record<AssetView, string>> = {
  overview: '平台运行态与近期会话',
  approvals: '执行审批队列与决策留痕',
  workflows: '编排链路与执行记录',
  knowledge: '知识库与检索索引',
  experts: '专家名册与分诊路由',
  skills: '技能包与调用记录',
  mcp: 'MCP 服务与工具面',
  plugins: '插件包与扩展能力',
  myplugins: '按我的账号启停插件（只做减法）',
  memory: '记忆档案与事实卡',
  im: 'IM 通道与消息接入',
  webhooks: '事件源与回调投递',
  tickets: '工单源与同步记录',
  credentials: '凭证引用与密钥轮换',
  accesslogs: '访问日志',
  auditlogs: '管理动作哈希链',
  users: '账号与角色',
  invites: '邀请码与注册',
  teams: '团队与成员',
  evals: '评测集与运行',
  feedback: '诊断质量反馈与用户意见',
  diagnostics: '一键诊断包（排障取证）',
  settings: '平台配置',
};

// ── 设置页基础段（非资产 Tab）元数据（批次六百一十五）──
// 单源纪律：菜单文案（SettingsView）与标题行（TopBar）此前各写一份——基础五段的
// 文案散落在两个组件里，副标题干脆只有「平台配置」一句（21 个 Tab 共用，等于没有
// 导航信息）。现在 label/subtitle/可见性都从这里取。
export type SettingsBaseTab = 'appearance' | 'account' | 'model' | 'governance' | 'notify';

export const SETTINGS_BASE_META: Record<SettingsBaseTab, {
  label: string;
  subtitle: string;
  group: '个人' | '平台';
  adminOnly?: boolean;
}> = {
  appearance: { label: '外观', subtitle: '主题模式与品牌色板', group: '个人' },
  account: { label: '账户', subtitle: '身份、口令与我的团队', group: '个人' },
  model: { label: '模型', subtitle: '模型档案、角色分配与成本定价', group: '平台', adminOnly: true },
  governance: { label: '治理', subtitle: '审批超时、执行闸与语义路由', group: '平台', adminOnly: true },
  notify: { label: '通知', subtitle: 'IM 群机器人与终态报告推送', group: '平台', adminOnly: true },
};

export function isSettingsBaseTab(key: string): key is SettingsBaseTab {
  return Object.prototype.hasOwnProperty.call(SETTINGS_BASE_META, key);
}

// 设置 Tab 可见性（菜单与标题行同源）：基础段按 adminOnly；资产段复用
// visibleSettingsTabs（匿名整段不可见）。
export function settingsTabVisible(key: string, role: 'admin' | 'user' | 'anonymous'): boolean {
  if (isSettingsBaseTab(key)) {
    const m = SETTINGS_BASE_META[key];
    return !m.adminOnly || role === 'admin';
  }
  return (visibleSettingsTabs(role) as readonly string[]).includes(key);
}

// 设置 Tab 标签/副标题（未知键回落键名/空）。TopBar 用它渲染「设置 · X / 一句话说明」。
export function settingsTabLabel(key: string): string {
  return isSettingsBaseTab(key) ? SETTINGS_BASE_META[key].label : routeLabel(key as AssetView);
}

export function settingsTabSubtitle(key: string): string | undefined {
  return isSettingsBaseTab(key) ? SETTINGS_BASE_META[key].subtitle : VIEW_SUBTITLES[key as AssetView];
}
