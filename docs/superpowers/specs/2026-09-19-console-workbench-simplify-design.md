# 控制台认知成本收敛（工作台/平台管理分层 + 渐进披露）设计

> 2026-09-19。**状态：已实施并冒烟验收（批次二十六）**——前端 vitest 119/119（新增 vocab 3 例
> +总览行动台 5 例重写）、`make console-build`（tsc + vite）绿、eslint 绿；内嵌控制台 8951
> 隔离实例实弹：/console 200、/assets/* 200、/api/v1/overview 透出 llm.mock（系统状态行数据源）、
> mock 会话全链 created→succeeded + SSE 回放正常。来源：用户指令「简化用户使用体验，
> 目前给用户的认知成本太高了」。盘点证据：11 项导航中 5 页为平台作者视角文案
> （ExpertsView.tsx:194 / PluginsView.tsx:63 / McpView.tsx:63 等）；读懂一轮诊断需 ~12 个概念，
> 时间线节点层混入引擎调试视角；总览 9 模块中 3 个纯状态无行动项；顶栏暴露 SSE 传输层状态，
> 鉴权框教 localStorage 键名。方案 B（角色分层+渐进披露）经用户拍板，A（纯文案）/C（平台页撤出）否决。

## 0. 目标与非目标

目标：新用户报障→读懂一轮诊断 ≤4 个核心概念（状态/主机/结论/批不批）；平台词汇只在平台管理组出现；默认视图信息密度减半。

非目标（YAGNI）：不合并 9 个 View（与 09-19 路由收敛决策一致）；不做 RBAC；不做新页面框架；**不动后端**（全部纯前端）；平台管理组页面内部文案不动（包作者工具，准确性优先）。

## 1. 批次一：角色分层骨架

### 1.1 导航分组（routes.ts 唯一源）
- `ROUTES` 每项加 `group: 'workbench' | 'platform'`：
  - 工作台（默认可见）：总览 / 会话 / 审批 / 自动化 / 知识
  - 平台管理（收进下拉）：专家 / 技能 / MCP / 插件 / 诊断链 / 配置
- AppHeader：Segmented 只渲染工作台 5 项；平台管理用 Dropdown（菜单 6 项，当前页高亮，
  按钮文案「平台管理·{页名}」）。hash 路由形态不变（`#/<key>`），深链/血缘跳转/浏览器前进后退不受影响。
- 顶栏 SSE 常驻 Badge 改为「异常才亮」：已连接不显示任何东西，断连显示红点+Tooltip。

### 1.2 时间线降噪（默认层=人话，引擎词进详情）
- IntentRouteCard 卡面改一行人话：「已路由到 {slug 短名} 专家 · {依据人话}」+
  一句 reason；target/priority/source 原值、槽位标签、决策树全部收进「路由详情」折叠。
  clarify 反问与快捷选项**必须留在卡面**（用户交互点）。source 人话映射：
  keyword/keyword-hard→症状关键词；llm→语义理解；disambig/clarify→追问确认；pinned→指定专家；fallback→兜底。
- VerdictCard 保持（徽章文案已是人话）。

### 1.3 SessionHeader 收敛
- TokenBar 从默认 badge 行移入次行（case_id · 入口）前的弱化悬浮项：默认只显示
  「⚡ N tok」，明细（prompt/completion/缓存/按模型/按环节/成本）保持悬浮 Tooltip。
- 头部默认 badge 只留：状态 / 待复核 / 主机 / 执行策略 / 绑定专家。

## 2. 批次二：总览改行动台

- 新 Row1 四卡：**快速发起**（报障/巡检两个主按钮，打开新建弹窗并预置入口）|
  待审批（可点跳审批中心，保留）| 会话动态（今日 +N · 进行中 M · 失败 K，点击跳会话）| 7 日成本（保留）。
- 删除：LLM 调用卡、7 日 Token 趋势图。保留：7 日会话趋势、专家调用分布、资产健康栅格。
- 新增「最近会话」面板（sessionStore 既有轮询数据取前 8：标题/主机/状态，点击直达会话）。
- 最近审计事件列表收进默认折叠的 Collapse「系统活动（审计）」。
- mock / 资产降级两条 Alert 收敛为一行「系统状态」紧凑条：**全部正常时不渲染**，
  异常项显示琥珀点+短词，详情进 Tooltip。SSE 断连在顶栏同语义（1.1）。
- AuthModal：localStorage 键名与 `bianque -mint` 命令收进「如何获取令牌？」折叠帮助，
  输入框 placeholder 去掉内部键名。
- CreateSessionModal 增加 `initialEntry` prop（总览按钮预置 报障/巡检）；App 的
  createOpen 状态统一迁入 `createSessionStore`（仿 automationDraftStore 先例），
  SessionList 新建 / 空态新建 / 总览快捷入口三处共用。

## 3. 批次三：词汇人话化 + 列表精简

- 新增 `web/src/utils/vocab.ts` 唯一术语映射：policy_mode 四档主标签口语化
  （执行前需我确认 / 低风险自动执行 / 只出方案不执行 / 仅高危需确认——明细留在原 Tooltip
  与新建表单选项说明，语义不减）；「粘性直派」→「指定专家处理」（CreateSessionModal/
  SessionHeader/AutomationsView）；「deny by default 自动过期」→「超时未批自动驳回」（ApprovalsView）。
- SessionList 列表项：默认行只留 标题+状态+主机；case_id / token / 成本收进整行悬浮 Tooltip。

## 4. 测试与验收

- vitest：OverviewView.test 更新（行动台断言：快速发起按钮/待审批跳转/成本卡/资产栅格/降级紧凑条）；
  新增 vocab 映射用例；assetNavStore/assetView 用例随 group 字段回归。
- `make web-test`、`pnpm build`（tsc+vitest+构建）、`make check` 后端门禁不受影响（未动 Go）。
- 验收口径：工作台五页默认渲染路径 grep 不到 pack/契约/路由词；时间线折叠不丢信息
  （详情全部可达）；全站 hash 深链回归不变。
