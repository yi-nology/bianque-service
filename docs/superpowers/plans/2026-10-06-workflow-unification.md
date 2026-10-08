# 批次一百七十一：工作流统一面（诊断链+定时任务 → 工作流）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:executing-plans（本会话内联执行）。
> 步骤用 checkbox 跟踪。

**Goal:** 诊断链与定时任务两张割裂管理面统一为一个「工作流」侧栏面（编排 + 触发器 + 运行史），对标 ZCode 的自动化/工作流模型；产品词全面正名（诊断链→工作流、自动化→定时任务）。

**Architecture:** 纯前端 IA 统一，零后端/wire 变更（后端执行底座本就同源：链/自动化/告警全部收敛为 SessionSvc.Create + Dispatcher）。routes.ts 新增 `workflows` workbench 键，撤 `automation`/`chains` 两键；旧深链经 LEGACY_VIEW_HASH 原地翻译；ChainsView/AutomationsView 原地演化为 WorkflowsView 的两个 Tab 体；触发器显性化 = 对既有 automation(entry=chain)+alert route 数据的 UI 收拢，零 schema 变更。

**Tech Stack:** React 19 + antd 5 + zustand + vite；vitest；hash 路由（无 router 库）。

**Spec:** 本会话勘探结论（对话记录）+ AGENTS.md 纪律。后端锚点：chain_svc.go:399/414（Run→Create）、automation_runner.go:328（fireSession）、alert_svc.go:181-196（路由三层）。

## Global Constraints

- **hz regen 冻结**：聚合器 biz/model 有并行挂账，一切需要 IDL/hz regen 的方案禁止——本计划零后端改动。
- 改 web/ 后 `make console-build` 与 go build **成对**（控制台 embed 进二进制）。
- 提交前 `make architecture-check`；go 命令带 `CGO_ENABLED=0`。
- `git add <具体路径>`，禁 `git add -A`；批次号先领（一百七十一）再提交。
- types/api 生成件（含 chains.ts/settings.ts 的注释）禁手编——里面的「诊断链」注释不动。
- e2e 不跑：纯前端展示面零触面（e2e 全 API 驱动已核实，批一百六十八/一百七十先例）。
- 内部命名分层：组件名（ChainsView/AutomationsView）、store 名、slug 前缀 `workflow/`、API 路径不改，只改产品词与 IA。

---

### Task 1: 路由注册表——workflows 键 + 旧深链翻译 + tab 参数

**Files:**
- Modify: `web/src/routes.ts`（ROUTES 换键、LEGACY_VIEW_HASH 新增）
- Modify: `web/src/store/assetNavStore.ts`（resolveHash 别名翻译；navigate 加 tab 参）
- Modify: `web/src/components/layout/navIcons.tsx`（workflows 图标）

**Interfaces:**
- Produces: `AssetView` 含 `'workflows'` 不含 `'automation'/'chains'`（tsc 会揪出全部漏改点）；
  `LEGACY_VIEW_HASH: Record<string,string>`；`navigate(view, focus?, tab?: string)`。

- [ ] routes.ts：`{ key: 'automation', label: '自动化', group: 'workbench' }` → `{ key: 'workflows', label: '工作流', group: 'workbench' }`；删 chains 行；新增：

```ts
// 旧页面键深链翻译（批次一百七十一工作流统一面）：#/automation、#/chains 原地翻译到
// 工作流页对应 Tab，外链/书签不断。键已从 ROUTES 撤除，parseViewHash 不再认领。
export const LEGACY_VIEW_HASH: Record<string, string> = {
  automation: '#/workflows?tab=schedules',
  chains: '#/workflows?tab=flows',
};
```

- [ ] assetNavStore.ts resolveHash：parseViewHash 为 null 时先查 LEGACY_VIEW_HASH：

```ts
const v = parseViewHash(hash);
if (!v) {
  const m = hash.match(/^#\/([a-z]+)(?:\?.*)?$/);
  const legacy = m ? LEGACY_VIEW_HASH[m[1]] : undefined;
  // 别名目标必是工作流页（query 形态 hash 再走一次正常解析取 view）
  if (legacy) return { view: 'workflows', hash: legacy };
  return null;
}
```

- [ ] assetNavStore.ts navigate 签名加 tab：`navigate: (view, focus?, tab?: string)`，写 hash
  `#/${view}` 或 `#/${view}?tab=${tab}`（经 resolveHash 解析不变）。
- [ ] navIcons.tsx：删 automation/chains 两行，加 `workflows: <ApartmentOutlined />`。
- [ ] 验证：`cd web && npx tsc --noEmit` —— 预期一批 `'chains'/'automation'` 类型错误 =
  Task 4 的精确改动清单（先记下再改）。

### Task 2: WorkflowsView 统一页

**Files:**
- Create: `web/src/components/workflows/WorkflowsView.tsx`
- Modify: `web/src/App.tsx`（VIEW_PANES 换映射）

- [ ] 新建 WorkflowsView：Tab 事实源 = hash `?tab=`（`flows` 缺省 | `schedules`），hashchange
  同步（仿 useSettingsTab readTab 模式）；Segmented（工作流 | 定时任务）+ 条件渲染
  `<ChainsView />` / `<AutomationsView />`（两组件原地演化为 Tab 体）。

```tsx
function readTab(): 'flows' | 'schedules' {
  try {
    const m = window.location.hash.match(/[?&]tab=([a-z]+)/);
    if (m && m[1] === 'schedules') return 'schedules';
  } catch { /* hash 不可读落缺省 */ }
  return 'flows';
}
```

- [ ] 切 Tab 写 hash：`#/workflows` / `#/workflows?tab=schedules`（hashchange 回读，前进后退可用）。
- [ ] App.tsx：`automation: <AutomationsView />, chains: <ChainsView />` → `workflows: <WorkflowsView />`；
  imports 更新。

### Task 3: 触发器显性化（链行徽标 + 触发器抽屉 + 过时横幅退役）

**Files:**
- Create: `web/src/utils/workflowTriggers.ts`（纯函数聚合，可单测）
- Create: `web/src/components/chains/ChainTriggersDrawer.tsx`
- Modify: `web/src/components/chains/ChainsView.tsx`

**Interfaces:**
- Consumes: `listAutomations()`（api/automations）、`getChainAlertRoutes()`（api/chains）、
  `AutomationSuggestDraft`（types/domain）、`useAutomationDraftStore` 不用——抽屉本地挂
  `AutomationFormDrawer`（带 onSaved 回刷徽标）。
- Produces: `collectWorkflowTriggers(slug, automations, routes): { schedules: AutomationView[]; alertRoutes: ChainAlertRouteView[] }`

- [ ] workflowTriggers.ts：

```ts
import type { AutomationView } from '../types/api';
import type { ChainAlertRouteView } from '../types/api';

// 工作流触发器聚合（批次一百七十一）：定时触发=automation(entry=chain, expert_slug=链slug)；
// 事件触发=告警路由(chain=链slug)。纯数据收拢，后端零变更——两张既有清单的视图。
export function collectWorkflowTriggers(
  slug: string,
  automations: AutomationView[],
  routes: ChainAlertRouteView[],
): { schedules: AutomationView[]; alertRoutes: ChainAlertRouteView[] } {
  return {
    schedules: automations.filter((a) => a.entry === 'chain' && a.expert_slug === slug),
    alertRoutes: routes.filter((r) => r.chain === slug),
  };
}
```

- [ ] ChainsView：挂载时并拉 `listAutomations()` + `getChainAlertRoutes()`（失败静默归空，
  徽标是增强不是门禁）；表格加「触发」列（⏰ N 定时 / ⚡ N 告警路由 Tag，点击开抽屉）。
- [ ] ChainTriggersDrawer：props `{ chain: ChainTemplateView; open: boolean; onClose: () => void; onChanged: () => void }`。
  两段：定时触发器（行=标题/触发/cron/下次/启停徽标 + 编辑走本地 AutomationFormDrawer(editing) +
  「添加定时触发」走 draft 预填 `{ title: `${chain.name} 定时触发`, entry: 'chain', input: '', host: '', cron_hint: '0 9 * * *', expert_slug: chain.slug }`）；
  事件触发（告警路由行复用 ROUTE_STATUS + 条件串渲染；admin 显示「到事件源页管理」链接 → navigate('webhooks')）。
- [ ] AlertRoutesPanel 横幅退役：整体迁入 ghost Collapse「告警→工作流路由总览」缺省收起，
  文案勘误（DB 化现状：「规则管理在设置→事件源；conf 种子规则启动时同步入库」），置于表格下方。

### Task 4: 产品词改名 + 引用点换键

**Files（全部 tsc/grep 双清单驱动）:**
- `web/src/components/automation/AutomationsView.tsx`：Alert/按钮/空态/提示「自动化」→「定时任务」
- `web/src/components/automation/AutomationFormDrawer.tsx`：抽屉标题、entry 选项 label「诊断链」→「工作流」、
  链字段 label/placeholder/notFoundContent、提示文案
- `web/src/components/layout/CommandPalette.tsx`：两条 nav 合一
  `nav('workflows', '打开工作流', <ApartmentOutlined />, 'workflow 工作流 链 chain 编排 定时 automation cron 排期')`
- `web/src/components/experts/ExpertCard.tsx:185-196`：navigate('workflows', slug)；「链：」→「工作流：」；Tooltip 文案
- `web/src/components/experts/ExpertsView.tsx:61`：navigate('workflows')
- `web/src/components/plugins/PluginsView.tsx:348`：navigate('workflows', slug)
- `web/src/components/overview/overviewConstants.tsx`：AssetNavView 换 'workflows'；face
  automations：label「定时任务」、view 'workflows'、tab 'schedules'（OverviewView 导航透传 tab）
- `web/src/components/settings/SettingsView.tsx`：删 chains import+ASSET_PANES 项；
  activeTab==='chains' 时重定向 `#/workflows?tab=flows`（旧 ?tab= 深链兜底）
- `web/src/components/settings/panes/GovernancePane.tsx`：「诊断链与结论合议」→「工作流与结论合议」+ Tooltip
- `web/src/components/admin/WebhookSourceDrawer.tsx`：sink 选项与 extra 文案
- `web/src/components/chains/ChainDagEditor.tsx`：「我的诊断链」→「我的工作流」等
- `web/src/components/chains/ChainTopologyButton.tsx`：Tooltip
- `web/src/components/chains/ChainsView.tsx`：页头提示/按钮/删除确认文案
- `web/src/utils/vocab.ts`：ENTRY_PLAIN 补 `chain: '工作流'`；注释同步
- `web/src/utils/chainGraph/spec.ts`：模板 notify「诊断链完成」→「工作流完成」
- `web/src/api/chains.ts`、`web/src/utils/chainGraph/index.ts`：头注同步（注释级）

- [ ] 逐文件按上表改；`grep -rn '诊断链' web/src --include='*.tsx' --include='*.ts'` 复查残留
  （types/api 生成件白名单豁免）。

### Task 5: 调优回路（失败重跑 + 评测回归）

**Files:**
- Modify: `web/src/components/chains/ChainsView.tsx`（runs 抽屉加重跑；页头评测入口）

- [ ] 运行记录抽屉：failed/cancelled/timed_out 行加「重跑」→ 打开运行抽屉预填目标主机
  （input 留空占位提示；重跑=同链新会话，非会话级 rewind——与 checkpoint 边界一致）。
- [ ] 页头（admin 可见）「评测回归」按钮 → `navigate('evals')`（settingsHashOf 自动翻译设置页）。

### Task 6: 测试

**Files:**
- Modify: `web/src/store/assetNavStore.test.ts`（chains 用例重写 + 旧深链别名 + tab 参用例）
- Create: `web/src/utils/workflowTriggers.test.ts`
- Create: `web/src/components/workflows/WorkflowsView.test.tsx`（冒烟：Tab 切换写 hash、两 Tab 体挂载）

- [ ] assetNavStore.test：`navigate 资产键翻译` 用例改 `navigate('workflows')` → `#/workflows`；
  新增 `#/chains` → view workflows + `#/workflows?tab=flows`；`#/automation` → `#/workflows?tab=schedules`；
  `navigate('workflows', undefined, 'schedules')` → hash 断言。
- [ ] workflowTriggers.test：entry=chain+slug 命中 / 非 chain 排除 / chain 字段命中路由 / 空入参。
- [ ] WorkflowsView.test（@vitest-environment jsdom）：vi.mock api/chains、api/automations；
  断言 Segmented 双 Tab、缺省显示「新建工作流」、切「定时任务」后 hash 变化且出现「新建定时任务」。

### Task 7: 全量验证 + 沙盘目检

- [ ] `cd web && npx tsc --noEmit` && `npm run lint` && `npx vitest run`
- [ ] `make console-build` + `CGO_ENABLED=0 go build ./...`（成对）
- [ ] `make architecture-check`
- [ ] 沙盘 8931 起（config-local），目检：#/workflows 两 Tab、徽标、触发器抽屉、
  旧深链 #/chains 与 #/automation 翻译、#/settings?tab=chains 重定向
- [ ] e2e 不跑（纯前端展示面零触面，批一百六十八先例）

### Task 8: 台账 + 提交

- [ ] BATCHES.md 领号一百七十一（先追加行）
- [ ] CHANGELOG.md 补条目
- [ ] `git add <具体路径>` 提交（feat(console): 批次一百七十一 …）
