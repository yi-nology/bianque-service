# Run→Node 分层语义（M1b 成文，spec 2026-12-02-loopforge-full-lifecycle §4.2）

- 日期：2026-12-02
- 状态：概念分层成文（非新表新端点——现状资产盘点后分层语义已基本齐备，本文钉口径）
- 对标：LoopForge run/node 双层状态机（源码级对读见 m0-verdicts §2 #10）

## 1. 分层映射

| LoopForge | bianque 现状资产 | 分层语义 |
|---|---|---|
| Run（顶层运行） | session（bq_session） | 一次诊断交互 = 顶层 run；终态 succeeded/failed/cancelled/timed_out |
| Sub-Run（子运行） | chain（链编排轮） | 链=子运行；**子运行不计耗时分母**（M5 口径，本文先钉语义） |
| Node（节点） | step（bq_case_step） | 链内步=节点；状态词表与 events kind 同源 |
| Node 状态徽标 | 前端事件投影（projections） | 呼吸灯（running）/check（succeeded）/alert（failed/timeout） |
| Node 产物快照 | step 快照 + artifacts 面 | JSON 产物字段=step 快照列 + bq_artifact_version 交付物 |
| Node 实时日志 | SSE events（session 键控） | 事件流按 step 维可滤（M2 前端消费面） |

## 2. 状态机口径（成文）

- 会话（Run）状态词表：`created/running/waiting_approval/succeeded/failed/cancelled/timed_out`
- 步骤（Node）状态词表：created→running→succeeded/failed/skipped/cancelled（与 events kind 单源）
- **运行态派生**：需求的 run_state（running/awaiting_approval/pesc clarify）从关联会话派生（`RequirementSvc.RunStates`），不落表——LoopForge 同构（运行态由 run 掆导，不落需求表）
- 耗时分母口径：只采终态顶层 run（session 终态），链（子运行）不入分母——M5 聚合面执行口径

## 3. 节点级重跑（M3 范围，本文只钉判据）

- M0 裁定（m0-verdicts #2）：改挂 kernel checkpoint.BuildPlan+Reconcile 判据面（宿主 StoreCAS 已就位 engine_store.go:18-96）；上游 API 缺口=kernel#561（终态运行显式重开无 API 出口，提案 BuildPlanWithOptions Reopen/ForceRun）已提
- 宿主 chain_resume 的 path+ref 自算信任边界（无依赖闭包/无对账/无单调闸+「同输入」硬门）是**被替换对象**，M3 实施时替换，不在 M1b
- 回放验证（RSI 前置）：M5 范围，判据=成对样本统计（LoopForge EvoReplay 同构）

## 4. 需求域衔接（M1b 同批）

- 需求域（bq_requirement）FK 翻转：sessions.requirement_id（可空）——需求跨多会话；会话=run 历史
- 零 session DTO 变更：关联面全在需求侧端点（link/unlink + detail.session_ids）；session DTO 不透出 requirement_id（前端消费面=M2）
- 运行态徽标：需求列表/看板的 run_state 徽标=关联会话状态派生，M2 前端消费
