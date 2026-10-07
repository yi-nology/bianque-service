---
name: argus-review-drive
description: Argus PR 审查触发与结论判读方法论：list_tasks 防重（接管在跑任务勿重复建）、review_pr 两种等待形态选型（wait=true 中小 PR 一把出 / wait=false+get_report 轮询大 MR）、终态三分判读（done/stale/failed 语义与各自出口）、verdict 三档承接（APPROVE/COMMENT/REQUEST_CHANGES）、审查完整性核对（get_task_stages 六阶段）、插件面对表（list_agents）——固定顺序工作流（argus /mcp 工具面）。
mode: on_demand
version: 0.2.0
maturity: experimental
requires_mcp:
  - server: argus
    tools: [review_pr, requirement_compliance, get_report, get_task_stages, list_agents, list_tasks]
---

## 触发条件

- 意图关键词：审查这个 PR / MR、跑一下需求复核、看看过不过、审查结论是什么、
  合并前查一遍、argus 审一下；
- 组合场景：拿到结论后要看/修具体意见走 argus-finding-triage；审查对象是未提交的
  本地 diff（还没建 PR）走 argus-diff-prescreen——本技能管「建任务→等终态→判结论」
  全流程；「最近都审了啥/有没有还在跑的」巡检入口也在本技能（list_tasks）。

## 数据来源（argus /mcp 工具面）

- `review_pr(platform, owner, repo, number, kind?, wait?, timeout_seconds?)`：发起
  审查建任务，可阻塞等终态。platform ∈ gitea/github/gitlab（实际以部署接入为准，
  拿不准先 `list_agents` 对表）；kind 缺省 requirement_compliance（另有 code_review、
  visual_check）；number 一律纯数字序号；
- `list_tasks(status?, limit?)`：任务清单（status ∈ pending/running/done/failed/stale，
  created_at 倒序，limit 缺省 20 上界 100）——防重复建任务的前置面与巡检入口；
- `get_report(task_id)`：taskView（task_id/status 恒带；verdict/report/fail_reason
  非空才带），轮询终态用；
- `get_task_stages(task_id)`：R1 需求解析 / R2 变更理解 / R3 完成度判定 / R3.5 反思 /
  R4 专家委派 / R5 裁决的阶段时间线，「审得全不全」可观测；
- `list_agents(platform?, owner?, repo?)`：插件清单与生效状态；三参全传附带该仓库
  `.reviewagents.yaml` 生效视图与信任边界告警；
- 结构化意见在拿到终态后走 argus-finding-triage 的 `list_findings`，本技能不解析
  markdown 报告正文。

## 方法论（固定顺序）

1. **防重**：建任务前先 `list_tasks(status=running)`（必要时补 pending）扫同
   platform/owner/repo/number——在跑任务直接接管轮询（记下 task_id 跳到第 3 步），
   **勿重复建任务**（重复任务=重复 token 账+重复回帖）；同 PR 已有 done 终态且 head
   未变时，先和用户确认要不要重审（增量语义以服务端 staleness 判定为准）。
2. **对表（可选）**：不确定平台词表或插件生效面时先 `list_agents`——内置三类
   （requirement-compliance/correctness/security）应齐；仓库 `.reviewagents.yaml`
   只能「选」不能「增」，视图里被禁用的插件如实告知用户。
3. **发起**：`review_pr` 补全 platform/owner/repo/number——四要素从用户输入与会话
   上下文推定，推不出的反问澄清，勿猜仓。等待形态选型：
   - **中小 PR**：`wait=true`（缺省 180s 阻塞）一把拿 taskView，一次调用收口；
   - **大 MR / 首轮全量 / 平台调用超时紧**：`wait=false` 立拿 `{task_id, status}`，
     转 get_report 轮询。**不要靠拉高 timeout_seconds（上界 600s）硬等**：平台侧
     调用超时统一走 mcp.tool_timeout，长阻塞先被平台掐——轮询形态是缺省稳态。
4. **轮询**：`get_report(task_id)` 间隔 15-30s（服务端任务内 2s 起自适应放宽到 5s，
   客户端无需复刻；R1→R5 全流程中小 PR 分钟级、大 MR 实测可到 ~15 分钟）。服务端
   已做断点续审（阶段产物成功即持久化），同任务失败重试不白跑。
5. **终态三分处置**：
   - `done`：取 verdict+report，转判读基准；
   - `failed`：fail_reason 原样转告，不换参重试掩盖失败；
   - `stale`：审查完成但 PR 已有更新提交、报告未回帖——结论仅对旧 head 成立，
     必须向用户明示；要新结论需重新发起；
   - 超时返回 `{task_id, status, note:"等待超时…"}`：任务还在跑，**继续轮询，
     勿重复建任务**。
6. **完整性核对**：`get_task_stages` 过一遍六阶段——R4 专家委派为空、R3.5 反思
   跳过等形态如实标注（插件降级注明是平台语义：单插件失败不拖垮整轮，但「审得
   全不全」要让用户看见）。
7. **交接**：结论判读完成即收口；用户要看/修具体意见时转 argus-finding-triage
   （带 task_id）。

## 判读基准

- **verdict 三档承接**：APPROVE=可合；COMMENT=带意见可谈（逐条列意见位）；REQUEST_
  CHANGES=有阻断项（先讲阻断项再讲其余）。verdict 是确定性真值表产出（R5.1-R5.5
  按序短路），不临场改判——不同意 verdict 属流程外意见，如实转述平台理由；
- **需求复核面**：验收清单 AC 判定四态（implemented/partial/missing/unverifiable）
  必须带 file:line 证据位，无证据判定平台已强制降级 unverifiable——转述时保留
  证据位；scope creep（需求外改动）单列请人确认，不算失败项；
- **best-of-N 与编队标注**：「采样复现 k/n」（复现 ≥2 升级严重度）、「单次采样」、
  「仅一方报告/另一专家未复现」（交叉分歧）都是平台确定性产出，如实转述不抹平；
- **报告时效**：报告头有 head sha（list_tasks 亦带 head_sha/verdict）——用户在等
  结论期间又推了提交时主动提示结论对应哪个 head，防拿旧结论判新代码。

## 输出要求

- 结论三要素：verdict（或终态）、关键发现计数（阻断/建议分层）、task_id（后续
  处置的引用锚点）；
- 巡检形态（「最近审了啥」）：list_tasks 列表按 created_at 倒序转呈（kind/platform/
  owner/repo/number/状态/verdict），指出仍在跑与 stale 的任务；
- 报告要点转述保结构：验收清单完成度、scope creep、意见分布（按 severity/by 插件
  归组）——细节逐条转 argus-finding-triage，不在本技能铺开解析；
- 工具报错（平台词表不符、任务不存在、服务端 LLM 未配）原样转告并给下一步建议
  （对表/修正入参/检查部署），不臆测原因。
