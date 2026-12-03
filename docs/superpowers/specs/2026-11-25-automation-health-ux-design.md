# 定时任务优化设计：健康信号 · 可选熔断 · 操作效率（批681）

- 日期：2026-11-25
- 批次：六百八十
- 触发：用户令「定时任务这块需要你好好优化下」；经 Clarify 选定四个面全做（界面与操作体验 / 可靠性 / 能力增强 / 代码与架构整理）
- 定案：缺省只告警；自动暂停=规则级开关、缺省关；健康扫描套 leader 门

## 1. 背景与目标

定时任务（自动化域）已具备完整生命周期：cron/schedule_rule 双调度、扫描兜底、多副本唯一约束、
运行台账、终态通知、会话侧五工具、控制台列表/编辑页。但四个面各有一处真实缺口：

| 面 | 缺口（代码取证） |
|---|---|
| 可靠性 | 会话跑失败后没有任何**任务级**健康信号：`outcome` 只回写台账（`bq_automation_run.outcome`），规则照常跑，列表卡看不到「最近一直失败」。建会话死信有通知（`notifier.AutomationFailed`），会话级失败没有 |
| 可靠性 | `repo.FailAutomationIfActive`（active→failed 留痕）只有测试调用，**生产零接线**＝死码 |
| 可靠性 | 停机跨拍补跑（`ArmAll` 保留过期锚点交 `SweepDue`）语义正确，但运行记录看不出「这一拍是补跑」 |
| 界面 | 列表无搜索/排序/批量操作；健康信息只有单点 `next_run_at` 与 `last_session_id` |
| 界面 | 运行历史埋在 `AutomationEditView.tsx`（1254 行）内部，列表卡没有入口 |
| 能力 | 无连续失败熔断、无任务复制、模板仅 4 个 |
| 代码 | `automation_svc.go` 750 行（CRUD+通知+sweep 混杂）；`AutomationEditView.tsx` 1254 行（表单/调度 builder/草稿/NL/RunHistory 全挤一个文件） |

**目标**：把「定时任务是否健康」变成一等公民——数据面有健康摘要、跨阈值有可靠通知、可选自动熔断；
列表页支持搜索/排序/批量与健康可视化；编辑页拆分并纳入失败处理配置。

**非目标**：
- 不做规则级会话重试策略（重跑诊断会重复执行，语义风险大；`failed_enqueue` 的 3×5s 重试维持现状）。
- 不做任务依赖/串联（与链模板触发面重叠，串联应走链）。
- 不改 `outcome` 只写一次、`(automation_id, fire_ts)` 唯一约束等既有幂等语义。
- 不改 `enabled` 兼容读面与四态状态词表。

## 2. 数据与契约

### 2.1 表结构（`internal/model/automation.go`，AutoMigrate 自动加列）

| 列 | 类型 | 语义 |
|---|---|---|
| `failure_threshold` | int | 连续失败阈值。0=缺省 3；有效 1..20（越界 400） |
| `auto_pause_on_failure` | bool | 熔断开关。**缺省 false**；true=跨阈自动置 failed |
| `consecutive_failures` | int | 当前连败数（健康扫描维护；成功清零）。列表直接读，避免 N 次查询 |
| `health_notified_streak` | int | 通知节流游标（内部字段，不暴露 view）；成功清零 |

`model.Automation` 另加 `AutoPauseSet bool `gorm:"-" json:"-"``（部分提交语义的携带标记，
沿用既有 `ClearScheduleRule bool `gorm:"-"`` 先例）：Update 路径用 nil/未携带区分「不改」与「显式 false」。

`AutomationRun` 不加列：补跑由 `created_at - fire_ts` 前端派生（>5min 即补跑），
手动拍 `fire_ts` 为负占位（既有语义），不参与补跑判定。

### 2.2 IDL（`idl/automation.thrift`）

- `AutomationSpecReq` / `UpdateAutomationReq`：
  - `optional i64 failure_threshold`（Create：缺省/0=3；Update：nil/0=不改，想恢复默认传 3）
  - `optional bool auto_pause_on_failure`（Update：nil=不改；thriftgo 生成 `*bool`）
- `AutomationView` 追加：`failure_threshold`、`auto_pause_on_failure`、`consecutive_failures`、`recent_runs: list<AutomationRunView>`
  （复用既有 `AutomationRunView` 作为摘要行——手动拍负 `fire_ts` 已有 `manual` 派生，省一个新结构）
- 兼容：全部为 optional/追加；旧客户端不传开关=保持关，不改变既有行为。
- `CronPreviewReq` 追加 `optional string schedule_rule`（JSON 文本，`api.query`）：
  非空时按 schedule_rule 预览（**调度数学单源在后端**，前端不复制一套 TS 调度器）；
  空=按 `expr` 走 cron 预览，既有调用不变。
- 生成纪律：`make idl-gen && make ts-gen` 成对跑；TS 类型生成件在前端仓提交，漂移由契约测试拦截。

### 2.3 repo（`internal/repo/repo_automation.go`）

- `ListAutomationRunDigests(ctx, db, ids []string, limit int) (map[string][]model.AutomationRun, error)`：
  **一条**窗口查询取每条规则最近 N 条（默认 5），`ROW_NUMBER() OVER (PARTITION BY automation_id ORDER BY id DESC)`，
  sqlite/PG 双兼容；列表页一次取全，杜绝 N+1。只返回 `limit` 内行，按 id DESC。
- `UpdateAutomationHealth(ctx, db, id string, streak, notified int) error`：写两个健康游标（一次 UPDATE）；恢复清零=传 0/0（不另立 API）。
- 既有 `FailAutomationIfActive` 保留原语不动，仅获得生产调用方。

## 3. 健康扫描（可靠性核心）

### 3.1 连败口径（纯函数 `failureStreak`，`automation_health.go`）

输入：某规则最近至多 `threshold` 条 run（id DESC，含 status/outcome），阈值 T。从最新往回：

1. `skipped_overlap`：**跳过不计**（重叠跳过不是失败）。
2. `status=failed_enqueue`：计 1 次硬失败。
3. `outcome=failed`：计 1 次硬失败。
4. `outcome=needs_review`：**截断**（需人复核≠跑挂；通知文案单独提示，不计入硬失败）。
5. `outcome=succeeded`：截断。
6. `outcome` 为空且 status 非 failed_enqueue（pending）：**截断**（不跨在途拍）。
7. **按需回溯**：扫描取数条数 = 未通知过时取 T 条；已通知过（`health_notified_streak>0`）时取
   `health_notified_streak + T` 条，**上限 200**——支撑 T/2T/3T… 档位与列表连败数展示；
   达上限后不再升级档位（文档注明）。

### 3.2 `SweepHealth`

- 接入 `background.go` 现有 1 分钟 ticker（紧随 `SweepDue`/`SweepUnnotifiedOutcomes`）。
- **套控制面 leader 门**（`cpGate`）：通知与自动停用是副作用，多副本重复推卡不可接受；
  单副本形态无影响。与其它全局作业同款用法（照抄 `background.go` 既有 leader 作业写法）。
- 流程（仅 `enabled=true && status=active` 规则）：
  1. `streak = failureStreak(最近 T 条)`。
  2. 写回 `consecutive_failures=streak`（值未变则跳过写）。
  3. `streak < T`：若 `health_notified_streak != 0` 或 `consecutive_failures != 0` → 清零（恢复）。
  4. `streak >= T` 且（`health_notified_streak==0` 或 `streak >= health_notified_streak + T`）：
     - 推健康通知（见 §4），节流档位 = T、2T、3T…（3/6/9 次各一张）。
     - 若 `auto_pause_on_failure`：调 `repo.FailAutomationIfActive(ctx, db, id, reason)`——
       该原语已做对全部动作（`status=failed`、`enabled=false`、`next_run_at=nil`、写 `last_error`），
       并以 CAS 保证多副本只有一方生效；同一张通知追加「已自动暂停」文案。
     - 写回 `health_notified_streak = streak`。
- 幂等/崩溃语义：通知走 effects 可靠队列（幂等键 `automation_health:<id>:<streak>`）；
  熔断靠 CAS；崩溃后重放最多重复一张卡，不会重复停用。
- 性能：每条 active 规则一次索引查询（`automation_id` 索引），上限 = 规则配额 200；
  与既有每分钟 sweep 同量级。
- 政策修订：`FailAutomationIfActive` 注释「运行期不自动置 failed」改为
  「缺省不自动停；`auto_pause_on_failure` 开启时跨阈自动置 failed，并同拍通知（不静默）」。
- 恢复：`failed→active` 既有 restart 语义已清 `last_error`；补充健康游标清零（§2.3）。

## 4. 通知面

`common.Notifier` 新增：

```go
// AutomationHealth 连续失败健康告警（effects 可靠队列；key 带连败档位）。
func (n *Notifier) AutomationHealth(a *model.Automation, streak, threshold int, autoPaused bool, lastReason string) error
```

- 卡片文案：标题/ID、连续 N 次失败（阈值 T）、最近失败原因摘要、可选「已自动暂停，修复后到控制台重启」、
  运行历史深链（`#/workflows?tab=schedules&edit=<id>`）。
- 幂等键：`automation_health:<id>:<streak>`（同档重放幂等；不同档各自一条事实）。
- 注入缝：`AutomationSvc.SetHealthHook(fn)`；生产装配在 `run.go` 指向 `notifier.AutomationHealth`，
  测试注入记录器。nil=不推（退化安全）。
- 审计：自动停用复用 `eventbus.EventAutomationUpdated`，payload 带
  `{"operator":"system:health","auto_paused":true,"streak":N}`（不新增事件词表，避免 event-gen 连锁）。

## 5. 前端（`bianque-frontend`）

### 5.1 列表页 `components/automation/AutomationsView.tsx`

- **搜索**：标题 + 指令子串过滤（大小写不敏感，纯前端）。
- **排序**：默认（`next_run_at` 升序、空值排后、再按创建倒序）/ 最近运行 / 创建时间 / 标题。
- **批量管理**开关：卡片出 Checkbox；工具条=已选 N / 暂停 / 恢复 / 删除 / 全选 / 退出。
  串行 `Promise.allSettled` + 汇总 toast（成功 X / 失败 Y），删除二次确认；completed 规则禁启停。
- **健康条**：最近 5 次结果色块（succeeded 绿 / failed 红 / needs_review 橙 / failed_enqueue 深红 /
  skipped 灰 / pending 蓝），悬停显示时间与原因；`consecutive_failures >= 2` 显示「连续失败 N」红 Tag。
- **运行历史 Drawer**：卡片「更多」新增菜单项，复用提取后的 `AutomationRunHistory`。
- **未来 5 次预览**：调度 Tag 点击弹 Popover，cron 与 schedule_rule **统一走后端
  `cronPreview`**（schedule_rule 传 JSON 文本；调度数学单源在 Go，前端零复制）。
- **补跑 Tag**：运行历史行 `fire_ts>0 && created_at-fire_ts>5min` 显示「补跑」灰 Tag。

### 5.2 编辑页 `components/automation/AutomationEditView.tsx`

- 新增「失败处理」区块：`InputNumber(1..20, 默认3)` + `Switch(自动暂停)` +
  说明「缺省仅告警；开启后连续失败达阈值自动暂停并通知」；dirty 判定纳入两字段。
- 拆分：
  - `AutomationRunHistory.tsx`：运行历史组件（编辑页 tab / 列表第 Drawer 共用）——**本批已完成**。
  - `AutomationScheduleBuilder.tsx` / `useAutomationDraft.ts`：builder 与草稿逻辑的机械位移——
    **本批不做**。理由：实施期同仓并行会话正在改写 `AutomationEditView.tsx` 同族文件，
    纯位移与在途改动冲突风险高、且无行为收益；留后续批（行为面已由现有测试兜住）。
- 类型：`make ts-gen` 重生成 `src/types/api/automation.ts`（禁手编）。

### 5.3 会话侧工具（`internal/engine/tools/cron.go`）

`CronSummary` 追加 `consecutive_failures`（到点会话里的 agent 能看到自己任务在连败，配合
`cron_pause_self` 条件自停）；`cron_list` 填充。`cron_update` 不暴露新配置（保持部分语义面最小）。

## 6. 代码/架构整理

- `automation_svc.go`（750 行）拆：`automation_crud.go`（Create/Update/List/Runs/Delete/SetEnabled）、
  `automation_health.go`（SweepHealth/failureStreak/健康游标）；`automation_svc.go` 保留结构体、
  装配、通知与 sweep 编排。纯位移，行为不变。
- `FailAutomationIfActive` 死码接线（§3.2）。
- 模板 +2：每周安全基线检查、证书到期巡检（`automationTemplates.ts`）。
- 不新增事件词表、不改 `architecture-policy.yaml` 模块清单。

## 7. 兼容与风险

- 新增列/字段全部向后兼容；AutoMigrate 自动加列；旧客户端不传开关=关。
- **行为变化（预期）**：上线后首轮 sweep 会对「已连败 ≥3 的存量 active 规则」各推一张卡——
  历史问题首次显形，属设计目标而非误报；通知文案注明「首次健康扫描」不做区分也可接受。
- 熔断只在规则级开关开启时生效，缺省不改变「运行期不自动置 failed」的既有政策。
- 多副本：SweepHealth leader 门 + 熔断 CAS + effects 幂等键三重保证。
- 前端 `recent_runs` 为空（存量规则无运行）时健康条显示「暂无运行」占位，不渲染空色块。

## 8. 测试与验收

**后端单测**
- `failureStreak` 表驱动：成功截断 / needs_review 截断 / skipped 跳过 / pending 截断 / enqueue 计数 / 达 T 提前返回。
- `SweepHealth`：3 连败推一次；4/5 连败不推；6 连败再推；成功清零；auto_pause 置 failed+enabled=false+next=nil+last_error；多副本 CAS 只停一次；nil hook 不炸。
- repo：`ListAutomationRunDigests` 窗口查询 sqlite 实跑（多规则/limit/手动负 fire_ts）；`UpdateAutomationHealth` 写读一致。
- svc：Create 缺省阈值 3/显式 1..20/越界 400；Update nil=不改、显式 false 可关闭；view 映射含新字段。
- notifier：幂等键形态 + 文案含「已自动暂停」分支。
- tools：`cron_list` 摘要带连败数。

**前端**
- 纯函数：搜索/排序/批量汇总/健康条映射/补跑判定。
- 预览：后端 `PreviewSchedule` 单测（六种 unit + 非法规则）；前端 Popover 打开调 `cronPreview`（mock）。
- 组件：健康条渲染、批量工具条、运行历史 Drawer、编辑页新字段提交与 dirty、未来 5 次 Popover。
- 门禁：`pnpm exec tsc --noEmit`、`pnpm test`（触面文件单跑 + 全量复核）、`pnpm build`。

**后端门禁**：`make check`（gofmt+vet+race+cover-gate）、`make architecture-check`、`make fmt-check`。

**实弹验收**
- 本地起服务（CGO_ENABLED=0），造 1 分钟间隔指向不存在主机的任务 × 观察：
  第 3 次失败后推卡（本地 notifier 接收器）/ 开关开启时 status=failed 且 next=null / 恢复后清痕并重跑。
- CDP 走查：搜索/排序/批量/健康条/运行历史 Drawer/未来 5 次。

## 9. 决策记录

| 决策 | 结论 | 理由 |
|---|---|---|
| `needs_review` 是否计入硬失败 | 否（截断，文案单独提示） | 它是「需人复核」不是「跑挂」；计入会让复查建议类任务更易被熔断 |
| 告警节流 | T、2T、3T…（默认 3/6/9）各一张 | 既不每分钟刷屏，也不漏持续恶化 |
| 熔断缺省 | 关（仅告警） | 监控任务被静默停掉比继续失败更危险；开启时同拍通知，不静默 |
| 多副本副作用 | leader 门 | 通知/停用是全局副作用，重复推卡不可接受 |
| 健康游标存储 | 表内两列而非实时聚合 | 列表免 N+1；通知去重需要持久游标（内存态重启即失忆） |
| 补跑留痕 | 前端派生（不加列） | `created_at - fire_ts` 已足够，零迁移零写路径 |