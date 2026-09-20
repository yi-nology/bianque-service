# 批次三十一：前端 web/src 整合（样板收敛 + 单源化 + 死代码清理）

状态：已实施
日期：2026-09-20
前置：批次 27-30（后端四轮）；本轮转向前端 web/src（12.2k 行）与前端测试基线（vitest 119）

## 0. 范围与边界

探索代理 14 项候选 → 逐项核实 → 11 项实施（P1-P11）。**e2e 脚本样板收敛（P12/P13）
留批次三十二单独做**——1808 行脚本自身是回归网，与前端改动混在一次 e2e 验证里会
混淆回归定位。P14（视图壳 padding/空态包装）纯外观价值低，不做。

历史裁定沿用：hash 路由/routes.ts、zustand 单 store+applyEvent、vocab.ts 与路由卡
人话文案、buildTimeline 纯函数设计、typewriter/SSE 方案均不动。

## 1. 清理：死导出/死类型/死 action（零风险）

- utils：`stepTree.treeIsEmpty`、`planReport.parseLlmAssessment` 删（全仓零引用）；
  `assetView.impactTitle`、`charts.CHART_COLORS` 收回 export（仅同文件使用）
- types：`api.Envelope<T>`、`api.LineageResult`、`domain.OperationVerdict` 删（零引用；
  client.ts 信封解包为内联实现）
- store：`setSessions`/`setReport` 两 action 删（组件/hook/测试零调用；sessions 刷新走
  refreshSessions，report 只由 applyDetail/fetchReport 内部写；`session.report` 状态本身
  保留只读消费）

## 2. 单源：utils/datetime.ts 时间格式化（三套实现+无守卫内联收口）

现状三套同义实现（AutomationsView fmtTime / ApprovalsView fmtTime / EventTimeline+
ThoughtStream 逐字节相同的 timeOf + UserMessage 内联）+ 5 处无守卫
`new Date(v).toLocaleString()`（脏时间串渲染 "Invalid Date"）。
新建 `utils/datetime.ts`：`fmtDateTime(v, fallback='-')` + `fmtClock(v, fallback='')`
（统一 NaN 守卫），全仓替换。

## 3. 单源：api/client.ts errMsg（27 处 `instanceof Error` 兜底）

15 文件 27 处 `e instanceof Error ? e.message : '…'` → `errMsg(e, fallback)`。

## 4. 单源：审批状态词表（StatusTag 扩展）

StatusTag 自称「状态词表唯一出处」但只管 session/step；审批状态映射两份拷贝
（ApprovalsView 内联 map / ApprovalCard STATUS_VIEW）。导出 `APPROVAL_STATUS_VIEW`
入 StatusTag.tsx，两处消费；ApprovalsView Tabs 标签一并引用。

## 5. 单源：assetNavStore.openSession（跳会话三处三写）

AutomationsView/ApprovalsView 逐字相同（navigate→selectSession）、OverviewView 顺序
相反——同帧执行无观察面差异。收敛为 `openSession(id)`。

## 6. 收敛：confirmOnDisable（「停用需确认、启用直通」四连抄）

CredentialsView/AutomationsView/McpView/ExpertsView 四份 modal.confirm 骨架 →
`components/shared/confirmOnDisable`（文案参数化，原文保留）。

## 7. 收敛：useListResource（7 个列表页 fetchList 五连样板）

`setLoading(true) → api → setRows → catch(message.error) → finally(false)` +
`useEffect(mount)` + eslint-disable，7 处（Credentials/Automations/Skills/Plugins/Mcp/
Chains/Approvals）。新建 `hooks/useListResource(apiFn, errMsg)`。ChainsView 顺带统一
空态为 BianqueEmpty（Spin 与 Empty 双轨并存）。**本轮最大回归面，逐 View 迁移+跑测。**

## 8. 收敛：usePolling（三套手写轮询，hidden 语义参数化）

useSessionPolling（10s 不判 hidden——「多操作者要看得见变化」刻意语义）/
ApprovalsView（10s+hidden 跳过）/ OverviewView（30s+hidden+alive 旗标）→
`hooks/usePolling(fn, ms, { whenHidden })`；**各处现行为保持不变**（参数化而非统一）。

## 9. 拆分：utils/noticeText.ts（buildTimeline 的 5 段大号通知文案）

operation_audited/alert_received/tool_identity_violation/tool_pairing_leak/
session_finished 五段「payload→通知文案/级别」纯逻辑从 buildTimeline switch 拆出
（纯移动，签名与输出不动，timeline.test.ts 523 行原样全绿）。

## 10. 验收

- `pnpm vitest run` 119 例全绿 + eslint 净 + `make console-build`
- e2e 全量 8933 隔离实例（内嵌 console 冒烟随 e2e 覆盖）
