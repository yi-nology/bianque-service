---
name: zentao-pm-query
description: 禅道项目数据查询方法论（经 zentao-mini 网关）：产品→项目→执行层级导航、Bug/需求/任务/工时分域选工具与参数选择、status 词表三套判读、日期窗按日统计（新增/解决/流转）、分页（data.list/total）与工时统计语义（大产品 20-45s+约 2 分钟缓存）——固定顺序查询工作流（zentao-mini-mcp 工具面）。
mode: on_demand
version: 0.2.2
maturity: experimental
requires_mcp:
  - server: zentao-mini
    tools: [ping, get_products, get_projects, get_executions, get_bugs, get_stories, get_tasks, get_users, get_timelog, get_bug_actions]
---

## 触发条件

- 意图关键词：查禅道 / 禅道 bug / 禅道需求 / 禅道任务 / 工时统计 / bug 积压 / 迭代里
  有哪些活 / 某产品缺陷情况 / 今天新增（解决/流转）了多少 bug；
- 组合场景：查到 Bug 后要**处置**（评论/状态流转）转 zentao-bug-write——本技能只读不写。

## 数据来源（zentao-mini-mcp 工具面，10 只读）

- `ping`：连通性探活（无握手协议下的探活形态；返回 version）；
- `get_products`：产品清单（status normal|closed）——查询的起点锚；
- `get_projects(productId?)` / `get_executions(projectId?, productId?)`：项目/执行（迭代）
  层级导航；
- `get_bugs(productId?, status?, assignedTo?, severity?, 日期窗?, page?, pageSize?)`：Bug 清单，
  status ∈ active|resolved|closed（缺省=全部）；assignedTo 按**账号**精确匹配（v1.5.0 起），
  severity 1-5（1致命~5建议）；**日期窗（v1.6.0 起，YYYY-MM-DD）**：startDate/endDate/
  specificDate 按 openedDate（创建，「今天新增多少」）、resolvedStartDate/resolvedEndDate
  按 resolvedDate（解决，「今天解决了多少」），两窗可叠加；分页缺省 1/100、响应带 total——
  **勿拿首页当全量**，翻页取全或在报告标注样本口径；Lite 轻量形态 steps 剥标签截 300 字；
  字段含 severity(1-5)/pri/assignedTo/openedDate/resolvedDate/steps(截)；
- `get_stories(productId?)`：需求（status ∈ active|developing|testing|closed）；
- `get_tasks(productId?, executionId?)`：任务（status ∈ wait|doing|done|closed|pause|cancel，
  含 estimate/consumed/left 工时三件）；
- `get_users`：账号↔真实名对照（assignedTo 显示名判读依据）；
- `get_timelog(productId?, dateFrom?, dateTo?)`：工时统计（byDate/byProject/byType+efforts）；
- `get_bug_actions(bugId, dateFrom?, dateTo?)`：单个 Bug 的动作历史/流转记录（opened/
  resolved/closed/assigned/commented…，v1.6.0 起）——响应带 total 与按 action 分组计数
  counts；**「流转多少」的承接面**（按人/按日全局流转统计=逐 Bug 扇出或以状态字段近似，
  口径如实声明）。

## 方法论（固定顺序）

1. **连通与对表**：异常先 `ping` 探活；不知 productId 时先 `get_products` 列产品并让
   用户点名（产品名→id 的对照一次建立，后续复用）；
2. **层级下钻**：产品→`get_projects`→`get_executions`——用户说「这个迭代」时先落到
   executionId 再查任务，防全产品扫一遍；
3. **分域选工具**：缺陷→get_bugs、需求→get_stories、任务→get_tasks、人力→get_users、
   投入→get_timelog、Bug 处置轨迹→get_bug_actions——一次只答一个域，跨域问题拆多查；
4. **参数收敛**：status 只在用户问「未解决的/已关闭的」时才传（缺省=全量+自己分组计数）；
   assignedTo 过滤用 get_users 核对账号写法（禅道账号 vs 显示名）；
5. **按日统计（新增/解决/流转）**：日期窗参数服务端过滤，**优先传参而非拉全量自数**
   （大产品页数爆炸）——「今天新增」=get_bugs specificDate=当日（openedDate 域）；
   「今天解决」=resolvedStartDate=resolvedEndDate=当日；「今天流转」=对关注 Bug 集
   逐个 get_bug_actions dateFrom=dateTo=当日，用 counts 汇总（单 Bug 处置轨迹直接读
   list）；统计口径在报告明示（流转=动作日志条数，同单同时刻不去重）；
6. **分页判读**：清单类返回 `data.list` + `data.total`——total > len(list) 时明示「仅
   首页 N/total 条」，问是否翻页或收窄过滤条件，勿拿首页当全量下结论；
7. **工时统计**：dateFrom/dateTo 缺省=全历史（大）；先问统计窗口再调。**大产品逐任务
   扇出实测 20-45 秒**，服务端约 2 分钟缓存（重复调用快）——超时如实转告并建议收窄
   窗口或指定产品，勿重复连打。

## 判读基准

- **status 词表三套不混用**：Bug（active/resolved/closed）、需求（active/developing/
  testing/closed）、任务（wait/doing/done/closed/pause/cancel）——「active」在 Bug 与
  需求里语义不同（激活缺陷 vs 进行中需求），转述带域名；
- **severity(1-5) 与 pri 分开讲**：severity 是缺陷严重度、pri 是优先级，不为对方代偿
  解释；
- **日期窗两域不混**：startDate 族=创建（openedDate）、resolvedStartDate 族=解决
  （resolvedDate）、get_bug_actions 的 dateFrom 族=动作发生时间——「今天新增 5 个、
  解决 3 个、流转 8 次」三个数来自三个口径，报告里分开标注；
- **响应形态**：多数工具 `{"status":"ok","data":...}`——判 `status=="ok"` 后取 data；
  `status=="error"` 时 message 原样转告（含禅道侧校验错误），不臆测；
- **工时口径**：estimate=预计、consumed=已消耗、left=剩余——「还差多少」问的是 left，
  「花了多少」问的是 consumed，别混。

## 输出要求

- 清单类输出：表格（id/标题/status/负责人/日期）+ 计数与分页位（N/total）；
- 统计类输出：先总后分（totalHours→byDate/byProject/byType；新增/解决/流转三数各带
  口径注），时间窗明示；
- 负责人显示 assignedTo.realname（account 备注首查），不裸晒账号；
- 数据为空=如实「该条件下 0 条」+ 建议放宽的过滤维度，不编造条目。
