# 控制台总览页 + 审批中心（对标 OpenOcta 前端）设计

> 日期：2026-09-13。背景：OpenOcta 前端调研（docs/OPENOCTA_RESEARCH.md + ui/ 源码复核）显示其控制台有三块扁鹊缺失的产品面：总览仪表盘（overview.ts + usage widgets）、跨会话审批中心（approvals.ts）、知识库浏览。本批次借前两块；知识库列表价值低（会话列表+distill 已覆盖大半）不做，技能在线编辑器扁鹊已有（SkillsView 正文抽屉），IM 渠道维持独立 spec 路线。

## 1. 范围与非目标

**做**：
1. `GET /api/v1/overview` 聚合端点 + 前端总览页（统计卡、7 日趋势、资产健康栅格、最近审计事件）。
2. `GET /api/v1/approvals` 列表端点 + 前端审批中心页（按状态分组、pending 行内决策、跳会话）。

**不做**（含理由）：
- 知识案例库页：cases=有终报告的会话，列表页与总览/会话页重叠；K1 语料是机器消费面。留路线。
- WebSocket 实时推送、Swarm 拓扑图、模型广场、setup wizard：无对应后端语义或无运维价值。
- 权限模型不变（沿用现有 JWT/operator 注入）。

## 2. 后端设计

### 2.1 Overview 聚合端点

`GET /api/v1/overview`（无参数）→ `OverviewView`：

```
{
  sessions: { total, running, waiting_approval, succeeded, failed, cancelled, today },
  usage:    { prompt_tokens, completion_tokens, llm_calls, cost_usd, sessions_7d, since },   // 近 7 天
  trend:    [ { date: "09-07", sessions, tokens, cost_usd } ],   // 近 7 天逐日（Go 应用层聚合）
  assets:   { experts_enabled, experts_total, skills, mcp_enabled, mcp_total, credentials, automations_active },
  approvals_pending: int64,
  recent_audit: [ { id, type, level, payload, created_at } ]     // 复用 CredentialSvc.Audit，limit 8
}
```

实现要点：
- repo 新增（均双方言安全：纯 SQL 聚合/参数比较，不用数据库时间函数，遵守 §6.0）：
  - `CountSessionsByStatus` — `SELECT status, COUNT(*) GROUP BY status`
  - `SumSessionUsage(ctx, since)` — `SUM(prompt_tokens),SUM(completion_tokens),SUM(llm_calls),SUM(cost_usd),COUNT(*) WHERE created_at >= ?`
  - `ListSessionsSince(ctx, since)` — 取近 7 天 `(created_at, tokens…, cost)` 摘要行，**趋势在 Go 应用层按日分桶**（跨库一致，量级=单机日会话数十条，全量拉行可接受）
  - `CountApprovals(ctx)` — pending 计数（`status='pending'`，含过期未决：过期由 ExpireDueApprovals 兜底改状态，这里只读不写）
- service 新增 `OverviewSvc.Aggregate(ctx)`：串上述 repo + 复用 `Inventory`(skills/plugins 计数)、`Experts`/`MCP` 启停态、`Automations`(active 计数)、`Credentials.Audit`。资产计数容忍单面失败（该面降级 0 并在 payload 附 `degraded` 数组），总览页永不 500。
- trend 日期桶以本地时区 `time.Format("01-02")` 切（与控制台展示时区一致）。

### 2.2 审批列表端点

`GET /api/v1/approvals?status=&limit=&offset=` → `ApprovalListView{ items: [ApprovalView], total }`：
- `status` 可选过滤（pending/approved/rejected/expired/cancelled）；缺省返回全部近 `limit` 条。
- 默认 `limit=50`（≤200），`offset` 分页；`ORDER BY created_at DESC`。
- 复用现有 `toApprovalView`（不回显 decide_token_hash）。
- repo：`ListApprovals(ctx, status, limit, offset)`（bq_approval 已有 status 索引）+ `CountApprovalsByStatus`。
- ApprovalSvc 新增 `List`，语义纯读，无副作用。

决策动作不新增端点：前端直接调既有 `POST /approvals/:id/decide`（含 L4 双确认 confirm_phrase 语义与 409 幂等提示）。

## 3. 前端设计

### 3.1 导航与路由

- `assetNavStore.AssetView` 增加 `'overview' | 'approvals'`，默认视图仍 `'sessions'`（运维主战场不变）。
- `AppHeader` 导航顺序：总览 | 会话 | 专家 | 技能 | MCP | 凭证 | 插件 | 自动化 | 审批。
- App.tsx 按视图分支渲染 `OverviewView` / `ApprovalsView`（总览页无 Sider；审批页无 Sider）。

### 3.2 OverviewView（对标 OpenOcta overview + usage widgets）

- 顶行统计卡（Statistic）：累计会话 / 7 日成本 / 待审批 / 活跃自动化。待审批 >0 时卡片红点可点击跳审批中心。
- 7 日趋势：复用 `components/charts/LineChart`（会话数+token 双序列；cost 若全 0 则不渲染成本序列）。
- 资产健康栅格：专家/技能/MCP/凭证/自动化 各一格（enabled/total + 启停态），点击跳对应资产页（走 `navigate(view)`）。
- 最近审计事件：紧凑列表（时间+type+level 色点），“查看全部”暂不做独立页（/v1/audit 已有，够用）。
- 数据获取：`api/overview.ts` + 30s 轮询（useEffect + interval，页面隐藏时暂停）；无 SSE 需求。

### 3.3 ApprovalsView（对标 OpenOcta approvals）

- Tabs 按状态：待审批（默认）/ 已批准 / 已拒绝 / 已过期；列表列：时间、请求类型（RiskTag 复用）、风险级、会话标题（session_id 跳会话页）、TTL（expires_at 倒计时）、状态。
- 待审批行内操作：
  - 批准：弹 confirm（L4 风险 ≥3 需输入 confirm_phrase，与 Decide API 现有语义一致；二批确认由后端返回 `pending` 状态驱动第二次提交）。
  - 拒绝：弹 note 输入。
  - 409（已被决策/过期）→ 刷新列表 + message。
- 深链：总览页待审批卡跳 `navigate('approvals')`。

## 4. e2e 验收（scripts/e2e-acceptance.sh，接 A31 → A32/A33）

- **A32 总览聚合**：跑 2 个会话（mock）后 GET /overview 断言：sessions.total ≥2、trend 今日桶 sessions ≥2、assets.experts_total >0、approvals_pending=0、recent_audit 非空、响应含全部键（防字段漂移）。
- **A33 审批中心闭环**：构造 waiting_approval 会话（复用 A29 类 kill 场景）→ GET /approvals?status=pending 断言含该单 → decide approve（L4 双确认走两次）→ 列表 status=approved → GET /overview approvals_pending 减 1。mock 模式确定性可测。

## 5. 风险与对策

- **hz 全量生成**：make idl-gen 只增量追加 handler 方法（common.go/bianque_api.go 已有方法体不覆盖，历史验证过）；生成后 git diff 审查无既有方法重写。
- **双方言**：所有新 SQL 只用 GROUP BY/SUM/COUNT/参数化时间比较，SQLite/PostgreSQL 同构。
- **总览页性能**：全部单表聚合 + 既有内存视图，无 N+1；7 日拉行上限 5000 条截断（超大规模降级趋势精度，不阻塞页面）。
- **时区**：trend 分桶用服务器本地时区（与控制台同一台机部署，展示一致）。

## 6. 增补（同日）：柱状图支持

报告 charts 原本只认 pie|line，真实 LLM 写 `bar_chart`/`column` 会被协议容错层直接丢弃。本增补打通柱状图三层管线并给两个真实消费场景：

1. **协议层**（report_types.go）：normalizeChartType 增加 bar/column/histogram → `bar`；UnmarshalJSON 复用 line 的 series 解析。容错语义不变（畸形只损失该图）。
2. **前端**（types/domain.ts + utils/charts.ts + charts/BarChart.tsx + ChartBlock 分派）：ChartSpecVM 增加 `{kind:'bar'}`（复用 series 形态，多系列=分组柱）；BarChart 纯 SVG 与 LineChart 同风格（同网格/hover/调色板，基线 0、支持负值）。
3. **消费场景 A·报告**：mock 样例加 TOP5 进程 CPU 柱图；四个分析专家 prompt「数据可视化」段补柱状图 bullet（分类对比语义，与饼图占比/折线时序分工）。
4. **消费场景 B·总览页**：新增 `OverviewView.agent_dist`（近 7 天 bq_case_step 按 agent_slug 分组 TOP8，repo 单表聚合双方言安全）→ 总览页「专家调用分布」柱状卡（空数据不渲染）。
5. **测试**：协议 bar 归一/容错单测、vitest pickKind/归一用例、service agent_dist 单测、e2e A33 补 agent_dist 断言。
