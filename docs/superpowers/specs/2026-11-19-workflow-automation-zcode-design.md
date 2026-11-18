# 扁鹊工作流自动化对标 ZCode 重构设计(方案 A)

- 日期:2026-11-19
- 状态:**草案,待用户审批**(实现动手前必须经用户明确批准;本文件只承载设计,不改任何代码)
- 参考源:zai-org/ZCode v3.18.2(本地 `/Users/zhangyi/my_project/ZCode-ref`)
- 关联文档:`docs/superpowers/specs/2026-10-22-workflow-orchestration-v3-design.md`(v3 图内核,本轮不动其执行面)、`docs/ZCODE_RESEARCH.md`(会话引擎对标,本轮补自动化面缺口)

## 1. 背景与对比结论

用户令:深度参考 zai-org/ZCode 源码,重构扁鹊「自动化(自定义工作流)」面,重前端、兼顾后端。

两轮深度探查(ZCode 自动化实现 vs 扁鹊工作流现状)的对比结论:

| 维度 | ZCode Automations | 扁鹊现状 | 重构动作 |
|---|---|---|四个批次|
| 调度语义 | `scheduleRule` 权威 + `cronExpr` 兼容展示 + `anchorAt` 锚点 | 仅 5 字段 cron + run_at | 批1 补 scheduleRule |
| 生命周期 | active/paused/completed/failed 四态 + 自动转移 | active/completed 两态 | 批1 补四态 |
| run 台账 | runId 幂等 + 派发状态(重试驱动)与执行结果(展示)双轨 | 每拍一行,created/skipped_overlap/failed_enqueue | 批1 补 trigger/退避/结果回写 |
| 会话工具面 | CronCreate/Update/List/Delete/PauseSelf(LLM 会话内建任务) | 无 | 批2 补五工具 |
| 前端形态 | 卡片列表+编辑页双 tab+schedule builder+dirty 确认+Run now 单飞 | 表格+表单抽屉 | 批3 ZCode 化 |
| 前端工程 | 组件分层清晰 | ChainDagEditor 1238 行 god 组件、spec.ts 1052 行、v2 尸体 5 文件、触发器视图层 join | 批4 拆分清理 |

**定性:ZCode 的 automation 是「定时触发 prompt」的触发壳,扁鹊真正的编排内核(v3 图)更强;缺的是自动化语义层和前端形态。重构 = 把 ZCode 的语义层与 UI 形态移植到扁鹊底座上。**

## 2. 定界:不动面与不抄面

### 2.1 不动面(扁鹊优势,重构不得打破)

- **「工作流执行=会话」治理零旁路**:执行一个工作流 = `entry=chain` 开会话,审批闸门/审计/策略模式全程生效。任何重构不得旁路。
- **v3 图引擎**(`execGraph` 波次执行/变量池/节点级 on_error/retry/预算,校验=执行同一份 GraphBudget):刚对标 Dify 落地,本轮零改动。
- **多副本调度**(`automation_runner.go` 链式续约/锚点校验/takeover/补偿续约/SweepDue 兜底):语义整段保留,scheduleRule/lifecycle 只叠加在其上。
- 200 配额+团队闸、告警路由、嵌入挂件、FR-12 IM 终态推送。

### 2.2 不抄面(ZCode 有、扁鹊刻意不取,防重复调研)

- **20 条上限**:ZCode 是桌面端单机任务索引语义;扁鹊保留 200 配额+团队闸。
- **targetTaskId 会话复用**(后续触发投回同一会话):扁鹊「每拍新会话」是治理/审计面(每拍独立会话行),复用会话会混流。只留 `source_session_id` 留痕 + 会话轮尾 cron 结果卡跳转。
- **Off-Peak 闲时任务**:扁鹊无低峰额度域。
- **botDeliveryTarget**:扁鹊 FR-12 IM 终态推送已等价(失败/needs_review 必推,成功静默)。
- **画布换栈(ReactFlow)**:自研画布(373 行)可用,换栈是大行为面变更——列后续独立批次,本轮画布与布局器(611 行)不动。
- **Saved Workflows(动态脚本工作流)**:ZCode 自己也把「定时触发」与「工作流」当两个东西;扁鹊 v3 DAG 更适配运维诊断。
- 桌面拖拽区/手机 remote 形态:扁鹊是 web 控制台。

## 3. 批次结构与依赖

| 批 | 内容 | 依赖 |
|---|---|---|
| 批1 | 后端 automation 语义升级(模型+scheduleRule+四态生命周期+run 台账+IDL) | — |
| 批2 | 会话侧 Cron 五工具(platform 工具面+授予+防递归双防线) | —(与批1 并行可) |
| 批3 | 前端 ZCode 化(store 化+卡片列表+编辑页+运行历史+轮尾卡片+深链) | 批1(wire 生成件) |
| 批4 | 编辑器拆分(ChainDagEditor/spec.ts)+清 v2 尸体 | 独立(建议排批3 后) |

批次号按仓库纪律从 `BATCHES.md` 领用(多会话并行共用 master,先领号再提交)。

## 4. 批1:后端 automation 语义升级

### 4.1 数据模型(`internal/model/automation.go` + 迁移)

- `bq_automation` 新列:
  - `schedule_rule`(text,JSON,可空):`{unit, interval, hour, minute, anchor_at, weekdays?, month_days?, months?, monthly_mode?}`,unit ∈ minute|hourly|daily|weekly|monthly|yearly
  - `status` 扩展:active|paused|completed|failed(存量 active/completed 不变)
  - `scheduled_run_count`(生命周期口径)与 `run_count`(展示口径)分离
  - `last_error`(size:512)终态留痕
- `bq_automation_run` 扩展:
  - `trigger`(schedule|manual)
  - `retry_at` + `attempts`(派发失败指数退避,同拍重试复用同 run 行)
  - `outcome`(执行结果回写列:succeeded|failed|needs_review;由会话终态推送面回写,run 台账双状态)
- **幂等键形态不动**:`(automation_id, fire_ts)` 唯一约束 = ZCode runId(automationId:scheduledAt)的等价物,manual 拍负锚点占位保留;只加 `trigger` 列区分。

### 4.2 调度权威与展示分离(`internal/service/automation/schedule_rule.go` 新文件,纯函数)

- `ParseScheduleRule`:校验正整数 interval/hour/minute 范围/单位必需日期字段;**非法整体拒绝**(ZCode 纪律:不许静默取整/填默认值——「非法规则必须整体拒绝,不能依赖计算函数静默取整、填默认值或返回 null,否则会持久化一个永远没有 next_run_at 的活动任务」)。
- `NextRunAt(rule, now, anchorAt)` 权威计算:minute/hourly/daily/weekly/monthly/yearly + interval + anchorAt;下轮计算循环上限内必须算得出,否则创建拒绝(月度 interval ≤1200 个月边界仍可计算)。
- 兼容 cron 生成(`cronExpr` 只作展示):自定义月度规则兼容 cron 固定 `month=*`,月度 interval 不编码进 cron;调度**只认 scheduleRule**。
- anchorAt 语义:每 N 分钟/小时从创建/修改时刻起算(非墙钟 cron 刻度);与扁鹊既有 fire_ts 锚点校验面同族。
- 间隔载体 1–200(ZCode carrier 对齐)。
- **存量兼容**:scheduleRule 空时回退 cron 解析(同 ZCode「旧记录缺 scheduleRule 回退解析 cronExpr」);存量规则行为逐字不变。
- one-shot(run_at)错过补偿语义保留现状(SweepDue 兜底)。

### 4.3 调度桥接线(`automation_runner.go` 链式续约不动)

- 链式续约面:HandleFire 时算下一拍:`NextRunAt` 优先 scheduleRule,cron 回退。
- 生命周期转移:
  - `scheduled_run_count ≥ max_runs`(max_runs>0)→ completed
  - paused/failed/completed 不预约下一拍
  - failed = 终态,可手动「重新启用」转 active(仅 failed→active 一条人工转移)
  - **防复活纪律**(ZCode markDispatched 同款):每条推进/结算 UPDATE 必须带当前行状态判据(`WHERE status='active' AND enabled=1`),防复活已暂停任务
- 派发失败:retry_at 指数退避复用同拍行,SweepDue 兼收 retry_at 到期面;永久失败→failed+last_error。
- manual run:trigger=manual,不推进生命周期口径、不推 next_run_at、不占 cron 节奏。
- Enabled/Status 关系(推荐方案,待拍板):**status 单源**,Enabled 保留兼容读面(`enabled = status==active` 映射);set-enabled 端点映射 pause/resume(completed/failed 拒 pause/resume,给出明确错误)。

### 4.4 IDL 与生成件

- `idl/automation.thrift`:AutomationSpecReq/UpdateAutomationReq 加 `optional ScheduleRule`(thrift struct);AutomationView 加 schedule_rule/status 四态/last_error;新增 pause/resume 操作端点(set-enabled 保留兼容)。
- `make idl-gen && make ts-gen` 成对跑(wire 生成件禁手编)。

### 4.5 测试

- `schedule_rule.go` 纯函数表驱动用例:anchor 语义/月度/年度边界/一次性错过/非法拒绝。
- 调度桥生命周期转移:max_runs→completed、paused 不预约、防复活 UPDATE 判据。
- 存量兼容:存量 cron-only 规则照常触发(迁移用例)。
- e2e:89xx 沙盘(外层端口 8977+),自动化触发链会话治理(审计/审批)零旁路冒烟。

## 5. 批2:会话侧 Cron 工具面

### 5.1 工具注册(`internal/engine/tools/cron.go` 新文件)

- 五工具:CronCreate/CronList/CronUpdate/CronDelete/CronPauseSelf,与 askuser/dispatchagent 同款 eino tool 形态。
- **port 窄接口组合根注入**(engine 不依赖 service 红线):`type CronPort interface {Create/List/Update/Delete/PauseSelf}`,adapter 在组合根接线 `service/automation`;调用者身份/团队作用域由组合根从 ctx 转注(工具调用者=会话创建者身份)。
- 授予面:server:platform + allow 列表钉死五名;种子 `_shared/cron.yaml` → 并入 generalist/knowledge-base/explore 等通用授予面+巡检类包;hub 内容包经 seed-sync 纪律(内容单源在 hub)。
- 描述纪律:工具 description 明示「创建即激活/上限/pauseSelf 语义」。
- **配额命中语义**:命中配额(200)=永久失败面(不自动重试),观察文本明确告知 LLM「前往工作流页手动删除后重试;不得自行选择/删除他人任务」(ZCode create-limit 的扁鹊化:业务失败仍走 errorAsObservation 降级观察回喂——不让失败冒泡,LLM 才有自纠机会;但不重试、不提供绕过入口)。
- **防递归双防线**(ZCode 同款两层):automation 执行轮(creator=`automation:` 前缀)provider 层隐藏三个写工具(CronCreate/Update/Delete),handler 层硬校验(`assertNotAutomationTurn`)。**CronPauseSelf 例外**:automation 轮保留(输入恒空,目标=executor 注入的本轮 automationId,LLM 不可指定——用于「部署成功后停止」类条件自停)。
- CronList 只读,automation 轮保留(只读面)。

### 5.2 测试

- 五工具 schema/handler 用例;防递归双防线用例(provider 隐藏+handler 硬校验各一)。
- platform 工具名与 seed 授予 allow 名对表用例(防漂移)。
- 引擎测试包形态纪律:internal/engine/tools 的测试不得 import 构成环的包(runner 不得 import tools 的既有红线同款)。

## 6. 批3:前端 ZCode 化(重前端主体)

### 6.1 store 化

- 新 zustand store(workflows domain):chains/automations/alertRoutes/体检结果共享 refetch 与失效协同;触发器 join(`collectWorkflowTriggers` 视图层 join)下沉为 store 选择器;ChainsView/AutomationsView/WorkflowRunsTab 共享。
- 写后全量重拉(ZCode 同款);v1 不做轮询(挂账)。

### 6.2 定时任务卡片列表

- AutomationsView(表格)→ ZCode 式卡片列表:标题/指令摘要/状态胶囊(四态色)/调度摘要(优先 scheduleRule 人话,cron 回退,不可视化→「自定义」)/下次运行/运行次数。
- 状态筛选胶囊(全部/active/paused/failed/completed)。
- 卡片菜单:更多/立即运行/暂停恢复/编辑/删除(收敛操作列 5 按钮平铺——痛点 10)。
- Run now 单飞(UI 侧 Set + 后端 duplicate 拒绝——ZCode single-flight 组合)。
- 创建入口:手动表单+NL(既有)+**本地出厂模板卡**(常量;ZCode Client Scenes 远程模板目录不做)。
- 创建即激活显性化(AGENTS.md 纪律:创建确认明示「创建即生效」)。

### 6.3 编辑页化(抽屉→整页,页面内导航 list↔edit)

- AutomationFormDrawer(469 行)→ AutomationEditView 整页:Settings/History 双 tab。
- Settings tab:标题/指令复合输入+底部工具条(entry/expert/链候选/host/cluster/team/policy_mode)。
- Schedule 行:频率选择(分钟/小时/日/周/月/年/一次性)+时间/星期/月日选择+自定义重复弹窗(interval+anchor 预览「从创建时刻起算」)。
- 结束时间/有限次数(max_runs)。
- 顶部操作:Run now + Save 单飞+更多。
- History tab:run 台账表(拍锚点/trigger/状态/跳会话深链)+簿记异常显形(skipped_overlap/failed_enqueue)。
- dirty=用户触碰字段才计(ZCode automationEditDirtyState 同款);未保存返回确认。
- 深链 `#/workflows?tab=schedules&edit=<id>`(workflowTab.ts hash 单源扩展);CommandPalette 适配。
- automationDraftStore(建议卡→预填)接入编辑页深链。

### 6.4 会话轮尾 cron 结果卡

- 会话时间线新 renderer:cron 卡(按 automationId 归并形态,「去到定时任务」深链)。
- automation 执行轮用户消息来源徽标(时钟图标+「由定时任务发送」)。
- 巡检建议卡(automation_suggested)→ 编辑页深链+预填(automationDraftStore 扩展)。

## 7. 批4:编辑器拆分+清 v2 尸体

- ChainDagEditor(1238 行)拆:NL 面板/结构编辑/YAML 同步/保存面/选中态/热键 hooks 抽离,主组件目标 ≤400 行。
- `utils/chainGraph/spec.ts`(1052 行)拆:parse/dump/validate/template 四文件。
- 清 v2 尸体:`isGraphSpec` 分支 5 文件收敛单模型(PropPanels 双面板并一、buildChainGraph、flattenChainPaths、TYPE_OPTIONS);v2 运行面退役响亮失败已在后端,前端校验面单模型化。
- 画布与布局器不动(换栈另批)。

## 8. 门禁与测试总表

- `go test ./internal/service/automation/...`:schedule_rule 表驱动+生命周期转移+存量兼容。
- `go test ./internal/engine/tools/...`:五工具+防递归双防线+授予对表。
- `make idl-gen && make ts-gen` 成对;`make web-test`(输出落文件,别过管道);`make console-build` 与 go build 成对;`make architecture-check`(新依赖边先登记 policy)。
- e2e:外层端口 8977+(沙盘保留段守卫),cron 闭环段+治理零旁路冒烟。

## 9. 开放决策点(实现前拍板)

1. **Enabled/Status 语义合并面**:推荐 status 单源+Enabled 兼容读面;若倾向保留 Enabled 独立语义(与 ZCode enabled+lifecycleStatus 双字段同款),批1 实现时定。
2. **Cron 工具首批授予范围**:推荐 `_shared/cron.yaml` 并入 generalist/knowledge-base/explore+巡检类包(os-basics 等);范围多大等用户拍板。
3. **run 台账 outcome 回写接线**:FR-12 终态推送面已实时知道会话终态——回写 run 行是顺势接线(推荐),若嫌耦合可只扫描兜底回写。
4. **分支策略**:当前分支 feat/kylin-ai-plugin;四批提交落在该分支还是按仓库惯例 master+批次号领用,等用户指示。
