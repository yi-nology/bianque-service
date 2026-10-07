---
name: argus-finding-triage
description: Argus 审查意见结构化处置方法论：list_findings 结构化通道唯一正道（勿解析 markdown 报告）、fp 短码引用锚点纪律、get_suggestion 取修复建议、search_code 工作副本受控检索核实线索（命中不等于结论）、ask_argus 对最近报告追问、fix_finding 沙箱修复（出 diff 绝不 push、分钟级耗时、超时纪律）——意见逐条分诊固定顺序与安全边界（argus /mcp 工具面）。
mode: on_demand
version: 0.2.0
maturity: experimental
requires_mcp:
  - server: argus
    tools: [list_findings, get_suggestion, ask_argus, fix_finding, search_code]
---

## 触发条件

- 意图关键词：审查意见有哪些、这条意见怎么修、为什么判 high、按 fp 修这条、
  让 argus 解释一下、修复建议给我、这条是误报吧、去代码里核实一下；
- 前提：手里有 task_id（来自 argus-review-drive 的终态任务）或用户给了一个已完成的
  任务号。没有任务先走 argus-review-drive 发起审查。

## 数据来源（argus /mcp 工具面）

- `list_findings(task_id)`：结构化意见数组，每条含 `file`、`line`、`severity`、
  `comment`、`by`（来源插件）、`fp`（指纹短码）、`suggested_fix`——**替代解析
  markdown 报告的唯一正道**；
- `get_suggestion(task_id, fp)`：单条意见的修复建议内容（fp 为 6-64 位十六进制，
  服务端统一转小写、大小写不敏感；只读取回不改代码；未命中返回提示文本，用
  list_findings 的 fp 重试）；
- `search_code(platform, owner, repo, number, pattern, glob?, ignore_case?)`：PR 工作
  副本受控全文正则检索（Go 正则；glob 无 `/` 按文件名、含 `/` 按仓库相对路径；围栏
  防注入+4000 字符截断）——核实意见上下文用；`ARGUS_CODESEARCH=0` 或工作副本池未配
  返回「search_code 未启用」，冷克隆超时返回「工作副本不可用」；
- `ask_argus(platform, owner, repo, number, question?)`：对该 PR 最近一次审查结论
  问答；不带 question=返回最近结论 JSON；number 服务端强校验纯数字；
- `fix_finding(platform, owner, repo, number, fp)`：单条意见沙箱修复（同步执行），
  返回 diff 与确定性验证结论（`ARGUS_FIX_VERIFY_CMD`）；须服务端配 `ARGUS_FIX_AGENT`；
  platform 词表含 forgejo/gitee；
- 误报抑制（`POST /findings/suppress`）需 **admin 档 token，不在 agent 工具面**——
  用户要求压掉某条意见时如实说明走人工通道，不承诺。

## 方法论（固定顺序）

1. **拉清单**：`list_findings(task_id)` 取全量结构化意见。返回为空=该任务无结构化
   意见（可能纯需求复核报告），如实说明，勿从 markdown 报告反推编造 fp。
2. **逐条分诊**（同一遍历内完成，不跳步）：
   - `severity` 三档排序：高危先讲；「采样复现 k/n」升级项优先级再提一档；
   - `by` 归组：requirement-compliance（需求面）/ correctness（通用）/ security
     （安全，lockRepoConfig 不可豁免）/ 其他插件名——安全项永不做「可以不修」暗示；
   - `fp` 短码核对：6-64 位十六进制，是后续一切单条操作的唯一引用锚点——向用户
     指认意见、取建议、修复一律带 fp，不用「第几条」指代（清单顺序不稳定）。
3. **核实线索**：用户质疑某条意见或需上下文佐证时 `search_code` 按意见里的符号/
   字面量拉命中（glob 收窄到意见涉及文件）——**命中不等于结论**：围栏文本只证
   「代码里有什么」，定性前结合意见原文与命中上下文，不把检索命中当审查背书；
   工具未启用/工作副本不可用时如实转告，不假装核实过。
4. **深挖单条**：用户圈定某条（按 fp 或 file:line+描述反查 fp）后：
   - 修复路径先走 `get_suggestion(task_id, fp)`——轻，直接给建议文本；
   - 建议不够要「为什么」：`ask_argus(platform, owner, repo, number, "为什么 <fp> 判 <severity>？")`
     ——基于最近报告回答（单轮直调，LLM 实测 5-60s+）；返回「无法回答」=服务端
     LLM 缺位或该 PR 无审查记录，照实转告，勿自己编理由替平台背书。
5. **沙箱修复**：用户明确要修（不是「看看建议」）才动 `fix_finding`——同步执行，
   **耗时分钟级（ARGUS_FIX_TIMEOUT 缺省 10m）**：发起前告知用户预期时长；平台
   mcp.tool_timeout 不足会先掐客户端——被掐时沙箱作业可能仍在服务端跑，**勿立即
   重复发起**（重复沙箱作业），改走 get_suggestion+人工路线并如实说明；报错
   「修复功能未启用（ARGUS_FIX_AGENT 未配置）」=服务端未配，转告勿重试；fp 校验
   失败（须 6-64 位十六进制）修正入参重试。
6. **汇总收口**：处置矩阵输出——每条意见一行：`fp / file:line / severity / by /
   处置态（已给出建议 / 已出补丁待确认 / 需人工判读）`，阻断项置顶。

## 判读基准

- **重复意见合并**：不同插件报同一位置是常态（指纹去重由平台做，但语义同源的意见
  可能仍成对出现）——同 file:line 同主题的归组陈述，标注「多源」（correctness 与
  security 都点名=可信度增强，不是冗余）；
- **severity 与用户判断冲突**：平台分级是确定性裁决（模型意见+确定性升级），用户
  不认可以保留但不动 verdict——降级意见的正确路径是人工误报评审（suppress 面），
  不是说服 agent；
- **stale 任务的意见**：结论仅对旧 head 成立，核实前先确认文件行号在当前 head 仍
  对得上（search_code 按当前 head 的工作副本检索——对不上的如实标注「head 已前移，
  位置需重对」，不硬套）。

## 输出要求

- 一律带结构化锚点：`fp + file:line + severity + by` 四件套，缺一不可；
- 补丁呈递三要素：diff 全文、验证结论、应用方式建议（如 `git apply` 单条命令——
  变更类动作由平台走审批，本技能只呈递不执行写操作）；
- 核实结论分两句说：检索「命中的是什么」与「据此认定什么」——引用前已读上下文
  核实的才可下定性，检索命中本身只作线索；
- 安全边界明示：修复不推送、抑制走人工、admin 能力不在面——三条边界任何一条被
  用户请求越过时，如实说明而不是变通绕行。
