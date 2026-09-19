# 批次二十九：后端全面整合第三轮（生命周期收敛+日志损坏修复+状态/分页单源）

状态：已实施
日期：2026-09-20
前置：批次二十七（后端高内聚收敛）、批次二十八（后端全面整合第二轮）

## 0. 目标与边界

第三轮整合以探索代理全量梳理（13 项候选）+ 逐项人工核实为输入，收敛为 10 项实施。
原则与上两轮一致：单一事实源、行为不变（除非明确标注为 bug 修复）、状态迁移与竞态
时序语义原样搬运、每笔独立可回滚。

历史裁定继续有效，本轮不触碰：intent.go 结构、MCP 解包三变体、审批闸门硬合否决、
biz/handler 不拆文件（hz 约定）、平台管理组文案。

## 1. 修复：logf 级别实参误用（隐性日志损坏 bug）

**事实**：`Scheduler.logf(format, args...)` 无级别参数、恒走 `Log.Errorf`。四处调用把
级别串写进 format 位，输出必为 `error%!(EXTRA string=成功收尾终态落库失败…)` 损坏文本：

- `scheduler.go:559`（成功收尾终态落库失败）
- `scheduler.go:659`（超时收尾终态落库失败）
- `recovery.go:253`（恢复收尾终态落库失败）
- `dialogue.go:69`（queuedInput 回读失败，语义为 warn）

**修法**：前三处去掉 `"error"` 实参（logf 本就是 error 档）；dialogue.go 语义确为告警
档，新增 `logWarn(format, args...)` 助手走 `Log.Warnf`（Log 接口已声明 Warnf），
修复档位丢失。

## 2. 清理：死代码四项（全仓 grep 含测试零调用）

| 目标 | 位置 | 处置 |
|---|---|---|
| `policy.DefaultPolicy()` | internal/engine/policy/policy.go:51 | 删转发行（policykit.DefaultPolicy 无消费方） |
| `CompleteAutomation` | internal/repo/repo_automation.go:133 | 删（被 CompleteAutomationIfAnchor 取代） |
| `runner.WithTimeout` | internal/engine/runner/runner.go:359 | 删（注释宣称调度器复用，实际全仓只用 WithTimeoutFor）；调度器真执行路径注释随迁 |
| `GetChainTemplateBySlug` | internal/repo/repo_chain.go:40 | 删（注释宣称「分派/告警路由数据源」失实：生产只走 GetChainTemplate by id）；chain_template_test.go 往返断言改走 GetChainTemplate |

另修 `repo_automation.go` ListAutomationRuns 注释与实现不符（见 §5）。

## 3. 状态字面量接常量（三面收口）

单一事实源：`model/status.go`（会话/审批）+ `engine/statemachine.StepStatus`（环节）。
本轮补齐三处漏网：

1. **model/status.go 新增 Alert 行状态组**：`AlertReceived/AlertCreating/AlertSessionCreated/AlertMerged`
   （值=历史字面量 received/creating/session_created/merged，只增不改）。
   alert_svc.go 8 处字面量替换（含 tryMerge 的 CAS Where 守卫——新增状态时最易漏改处）。
2. **repo 层**：repo_approval.go（expired/cancelled/pending/approved→model.ApprovalXxx）、
   repo_session.go（running/created→model.SessionXxx）、repo_step.go（statemachine 已 import
   却写字面量）、repo_automation.go raw SQL（'created' 与会话状态集→常量参数注入）。
3. **scheduler 混用点**：plan.go:131 `DecideSystem(ctx, id, "approved", …)` 与同函数
   `model.ApprovalApproved` 混用、plan.go 返回值三处、recovery.go 事件 status 相隔 19 行
   常量/字面量并存、dialogue.go:80 `"cancelled"`→`model.SessionCancelled`。

纯替换，值不变。

## 4. 分页钳制单源（repo 层）

现状三种口径三种写法：

- `ListAuditEvents`（repo_event.go）：`<=0 || >200 → 50`（回落型）
- `AutomationSvc.Runs`（service 层）：同回落型
- `ListApprovals`（handler 层）：`<=0 → 50; >200 → 200`（钳制型，**idl 契约口径**，勿动语义）
- `ListAutomationRuns`（repo）：无钳制；注释却宣称「limit≤200 缺省 50，对齐 ListAudit」——注释失实
- handler `ListAutomationRuns`：只给缺省不设上限

**收敛**：repo 包新增两个命名助手（单一实现）：

- `clampLimitFallback(limit)`：回落型（非正或越上限→50）——ListAuditEvents 与
  ListAutomationRuns（钳制下沉 repo，service.Runs 与 handler 不再重复防线）
- `clampLimitCap(limit)`：钳制型——handler ListApprovals 改用（经 repo 导出）；
  「越界钳 200」的 idl 契约口径不变

ListAutomationRuns 注释改为与实现一致。

## 5. handler：SearchKnowledge 接 bindReq

`bianque_api.go` SearchKnowledge 手写 `c.BindAndValidate` + `c.String(consts.StatusBadRequest, …)`
裸 400，是批次二十七 bindReq 收敛（39 处）漏网，也是全文件唯一 consts 消费点。
改 `bindReq(c, &req, "请求参数非法")`（统一错误信封，与其余 39 处同口径），删 consts import。

## 6. automation：run 状态常量化 + 登记/回填尾段收敛

**现状**：run 状态 4 值仅 `runPending` 有常量；`"created"/"skipped_overlap"/"failed_enqueue"`
散落 automation_runner.go（HandleFire/takeoverRun/HasLiveRunForApproval）与 automation_svc.go
（TriggerNow）；同一函数内 `runPending` 与 `"created"` 并存。错误截断两套写法
（truncateErr 手写 vs textutil.TruncEllipsis）。TriggerNow 与 HandleFire 的
「fireSession 失败落 failed_enqueue / 成功回填 created」尾段同构重复。

**收敛**（automation_runner.go 文件内常量组 + fireAndSettle）：

- 补 `runCreated/runSkippedOverlap/runFailedEnqueue` 常量，全部消费点替换（含 repo raw SQL）
- 抽 `fireAndSettle(ctx, a, run) (*model.Session, error)`：建会话→失败落 failed_enqueue
  （截断统一 textutil.TruncEllipsis，删 truncateErr）→成功回填 created；
  HandleFire 与 TriggerNow 共用。差异留在两侧：HandleFire 的 UpdateAutomationRun 错误
  上交重试、TriggerNow 忽略（`_ =`）改为一并上交（行为收紧：登记回填失败不再静默，
  操作者可见报错）

## 7. scheduler：collectAnalyzerGroups 收敛双份收集

`patrolAnalyzerFirst`（flows.go:197）与 `healthcheckFlow`（flows.go:339）同一
「遍历域→AnalyzerGroups 去重收集 group→domain 归属→排序」循环。抽
`collectAnalyzerGroups(domains []fanoutChild, wantSource bool)`（flows_helpers.go）：
返回排序 groups + groupDomain（+可选 groupSource）+ unmapped 计数。
**差异留调用方**：patrol 侧「任一域未声明→整体回落」（返回 false）vs healthcheck 侧
「未声明域计入 unmapped 继续不回落」——这是语义差异不是重复，不得统一。

## 8. scheduler：concludeFlow 收敛流收尾 + 修 judge 证据重复（bug 修复）

**现状**：faultChain（flows.go:82-97）与 runPackChain（flows.go:438-467）收尾同形：
`!wantPlan && !hasExec` 门 → judgeBlocksAutoExec 则 annotateJudgeVeto → applyDisputeCap →
planAndApprove → finalizeWithPlan。但 base 形态已分叉：

- faultChain：plan 分支 base 传原始 diagReport（finalizeWithPlan 内部 mergeJudge 一次）
- runPackChain：分支前 `report = *mergeJudge(judgeRep, &report)`，plan 分支 base 传
  **已合并报告** → finalizeWithPlan 内部再 merge 一次，**judgeRep 证据在终局报告出现两次**
  （mergeJudge 不可重入：evidence = orig + judge，重复调用 judge 段翻倍）

**收敛**：抽 `concludeFlow(ctx, sess, input, chain, judgeRep, readonly, planBase, recSource, wantPlan, hasExec)`：

- `readonly`：只读收尾分支的报告（调用方按各自时点整备好——faultChain 在此分支才
  mergeJudge、runPackChain 分支前已 merge 并做链终止修饰，形态差异保留）
- `planBase`：终局组装的**原始**背景报告（finalizeWithPlan 统一 mergeJudge）
- runPackChain 传原始链聚合副本为 planBase → **judge 证据回归一份**（bug 修复，
  对齐 faultChain 口径；faultChain 行为不变）

## 9. scheduler：runApprovalGate 收敛审批环节生命周期（双份 ~60 行）

**现状**：plan.go `submitForApproval` 与 chain_nodes.go `runApprovalNode` 各自手写同一
骨架：建步 created→running→waiting_approval → Gate.Submit + 会话 running→waiting_approval
+ EventApprovalRequested → AwaitDecision + 会话回迁 running → 失败 detached 收尾
（ErrUserCancelled 分流 cancelled/failed + SetStepError + TransitionStep + pubStepFinished）
→ 成功 detached 终态迁移 approvalToStep + pubStepFinished + EventApprovalDecided。
plan.go:75 注释宣称 submitForApproval 是「唯一治理管线」，chain_gate 实为第二条平行实现。

**发现的真实不一致**：chain 侧 running→waiting 迁移只查 err 不查 `ok=false`（0 行时
带病继续 Submit）；plan 侧严格（err!=nil || !ok 均收尾）且补 pubStepFinished。
收敛取 plan 侧严格口径，chain 侧错误路径补发 pubStepFinished（罕见错误路径，
台账/事件一致性修复）。

**抽法**（plan.go 内新函数）：

```go
type approvalGateSpec struct {
    step        *model.CaseStep   // 未落库环节行（Create 由 gate 函数负责）
    slug        string            // pubStepFinished 的 agentSlug（compliance/change-control vs 链 slug）
    plan        *protocol.Report  // 提审计划（链闸门=纯问语无执行面）
    risk        int
    assessment  []byte            // 链闸门 nil
    requestType string            // plan.RequestType vs "chain_gate"
    afterSubmit func(approvalID string) // 链闸门补发 EventChainGateRequested
}
func (s *Scheduler) runApprovalGate(ctx, sess, spec) (status string, err error)
```

决策后续完全不同（plan：修订重提/executeAndVerify/finalizePlanOnly；chain：继续跑链/
终止置 aborted），留在两侧调用方。EventApprovalDecided payload 统一带 `"by": note`
（chain 侧此前无此键，note 恒空串——新增空字段，前端不消费该键时无影响）。

## 10. scheduler：HandleTask 分段提取（372 行 → 三函数，时序不变）

只提取不动物结构、不动 detached ctx 与 Cause 复查时序：

1. **routeInput**：entry=healthcheck 判定 + 澄清/term 衔接状态机（switch 4 分支）+
   SetSessionPendingClarify/maybeTermClarify/updatePinned + EventIntentRouted payload
   组装（含 websearch 改道/trace）+ standardNote 注入。返回 `(flowInput string, dec Decision)`。
2. **dispatchFlow**：路由分派 switch（clarify/chain_disabled/healthcheck/fault/patrol/
   pack-chain/self/default 8 分支）。
3. **needsReviewOutcome**：成功收尾的 needs_review 判定（验证低置信/failed 环节两支）+
   MarkSessionNeedsReview 持久化 + finished payload 组装。

## 11. 暂缓清单（本轮不做）

- **runAgentStep 的 KindLLM 分支内嵌 80 行 OnEvent 闭包**（steps.go:168-209）拆
  stepEventRecorder：round 计数与 pairer 时序语义敏感、与身份守卫闭包交错，收益/风险比
  低于本轮各项，留后续批次单独做并配专项测试。
- 分页钳制两口径（回落 vs 钳制）合并为单一口径：牵 ListApprovals 的 idl 契约注释
  （huginn 契约投影 2026-09-19 O1），需过契约评审，本轮只单源不合口径。

## 12. 验收

- `go build ./...` + `go vet ./...`
- 全量 `go test ./...`
- e2e 全量（隔离端口，沿用既有 e2e 基础设施）
- 重点回归：审批分离（approval_separation）、链闸门（chain gate 相关 e2e）、
  合议（verdict judge）、自动化 HandleFire/TriggerNow、澄清衔接多轮、
  巡检 analyzer 回落、healthcheck、fault chain 收尾
