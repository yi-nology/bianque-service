---
name: argus-diff-prescreen
description: Argus 提交前本地 diff 预审方法论（双形态）：同步 review_diff（≤120KB 阻塞一把出，交互场景）与异步 review_diff_async（≤48KB 秒回 task_id+get_report 轮询，提交方不等待/hook 场景）、diff 来源与体量预检、LLM 单轮 5-60s+ 的超时对策、结果形态判读与失败语义——pre-commit 与「先自查再提 PR」场景（argus /mcp 工具面）。
mode: on_demand
version: 0.2.0
maturity: experimental
requires_mcp:
  - server: argus
    tools: [review_diff, review_diff_async, get_report]
---

## 触发条件

- 意图关键词：提交前帮我看看、pre-commit 审一下、这段 diff 有问题吗、先自查再提 PR、
  暂存区审查一下；
- 判别要点：审查对象是**尚未成 PR 的本地 diff**——已有 PR/MR 序号走 argus-review-drive
  （review_pr），本技能只吃 diff 文本。

## 数据来源（argus /mcp 工具面）

- `review_diff(diff)`：本地 diff **同步**快审。`diff` 必填=完整 diff 文本，**≤120KB
  （超限服务端按字节截断）**；不建任务、不落库、不回帖（零副作用，无 task_id）；
  阻塞返回 markdown 意见列表或「✅ 未发现问题」；**LLM 单轮实测 5-60s+**（215 深度
  思考模型）——平台 mcp.tool_timeout 偏紧时可能先被掐；
- `review_diff_async(diff)`：本地 diff **异步**预审（提交方不等待形态）。**≤48KB**
  （落库面上限，超限报「diff 为空或超过 48KB 上限」，更长分块提交）→ 秒回
  `{task_id, status, note}` → 服务端 runner 执行（与 review_diff 同一执行体）→
  报告落库 → `get_report(task_id)` 轮询（建议 15-30s 间隔，10min 上限语义）；
  同样不回帖、无 PR 语义；
- 失败语义：服务端未配 LLM 时 error `模型未配置（ARGUS_LLM_*）`（两形态同）——
  部署面问题，转告勿重试。

## 方法论（固定顺序）

1. **取 diff**：标准来源 `git diff --staged`（暂存区）；用户指定范围时按其语义取
   （工作区 `git diff`、对某分支 `git diff <base>...HEAD`）。取到的就是喂给工具的
   原文，不加工不改写（上下文行被裁剪会影响审出位置）。
2. **形态选型**（先量体量再选形态）：
   - **交互场景（用户在等）**：≤120KB 走同步 `review_diff` 一把出；平台超时被掐
     （LLM 单轮 5-60s+，tool_timeout 偏紧的部署会发生）→ 改走异步形态重提，不改参
     硬重试同步；
   - **提交方不等待（hook/脚本/批量自查）**：走异步 `review_diff_async` 立即拿
     task_id，用户继续手头事，本会话挂轮询或转告 task_id 由用户稍后取报告；
   - **体量预检是硬前置**：>48KB 不能走异步（落库面上限，报错不截断）；>120KB 走
     同步会**尾部静默截断=漏审**——按文件拆分多次预审（每次一个文件的完整 diff，
     顺序过），汇总时按文件归组；单文件超限（生成物、lockfile）如实标注「该文件
     超限未审」，不静默丢弃。
3. **预审执行**：同步形态单调用收口；异步形态秒回后按 15-30s 间隔 `get_report`
   轮询至 `done/failed/stale`（done 的 report 字段即意见列表，格式与同步一致）。
   这是 R4 通用审查形态（无需求复核、无多专家编队）——预期与完整审查的差异要讲清：
   没有验收清单判定、没有需求源对照。
4. **结果转呈**：意见列表逐条转述（file:line/severity/说明），保持原行结构；
   「✅ 未发现问题」原样转告并注明「单轮快审、非全量」——预审绿≠审查过，提 PR 后
   完整审查仍会跑。
5. **收口建议**：有问题→修完可再预审（零副作用随便重跑）；用户想立 PR→提示提 PR
   后由 argus-review-drive 走全流程（含需求复核与多专家）；异步任务转告 task_id
   供用户或后续会话用 `get_report` 自取。

## 判读基准

- **两形态同源**：review_diff_async 与 review_diff 是同一执行体的两种触发时序，
  findings 口径（severity 分级、意见行格式）一致；差异只在落库与上限（120KB 内存面
  vs 48KB 落库面）与是否可轮询——没有指纹去重、没有 best-of-N、没有交叉编队，
  意见数多于正式审查属正常（无去重），不作为「预审更严」的证据；
- **零副作用纪律**：同步形态不产生任何平台侧状态；异步形态建任务落库但**不回帖、
  无 PR 语义**——「会不会在 PR 上留痕」如实回答不会（任务只在 list_tasks/get_report
  可见）；
- **截断是静默的（同步 120KB）**：超限按字节截断且不报错——所以体量预检不可跳，
  尾部截断=漏审而非报错；异步 48KB 是显式报错面，两形态超限行为不同，别混。

## 输出要求

- 意见逐条带 `file:line [severity]` 原格式转述，不合并不改写；
- 声明预审边界一句：单轮、无需求对照、非全量——放在结论前，防用户拿预审绿当
  合并依据；异步形态附 task_id（轮询入口）；
- diff 里有密钥/内网地址等敏感内容时提示「diff 全文已发送至 argus 服务端（异步形态
  另落任务库）」——保密仓库确保 argus 与调用方同在内网（工具面安全前提，如实告知
  用户）。
