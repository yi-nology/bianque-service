# 对话面 ZCode 对标改进设计（批次二百五十~二百五十四）

日期：2026-10-09。台账基线：批次二百四十九（bd058c8）。
用户拍板：①正交双轴（路由轴 conv_mode × 权限轴 policy_mode）②模型选择器全量开放 ③web 闭环为主、事件载荷预留 IM 消费字段 ④四面全做（模式体系/交互卡与消息操作/输入台/呈现密度）。

> 后续拆批/挂账清偿进度（2026-10-09 收口注记）：§5 ②@专家拆批=二百五十五（已提交）；
> §2 IM 推送=text_render 消费批二百五十六（已提交）；§3.6/§6 自带端点凭证=批二百五十七
> （已提交 e83a67f，形态见 docs/CREDENTIALS_GUIDE.md §6）；§6 extra_body=批二百五十八
> 跨仓领号（调研中）。

## 0. 勘探定案（设计前的事实修正）

原评估假设「需新建 permission_mode 轴」——**勘探证伪**：执行策略四档
`policy_mode`（confirm|auto|plan|full）已全链存在：

- 模型列 `internal/model/models.go:59-62`（Session.PolicyMode）+ 自动化继承
  （models.go:384）；IDL `idl/session.thrift:23/:133`（SessionView+CreateSessionReq）。
- 执法点在拓扑层：`internal/engine/runner/tools_plane.go:203/:331`（OpToolCall 逐调用
  裁决）、`plan.go:84/:216/:397`（OpPlanSubmit/OpExecuteStep）、恢复路径同语义
  （`recovery.go:252-258`，「恢复不得比活流程更宽」）。裁决词表含 `VerdictPlanOnly`
  （`internal/engine/policy/policy.go:36`，policykit 单源）。
- 前端仅创建弹窗选档（CreateSessionModal.tsx:64-79）+ 会话头只读徽标
  （SessionHeader.tsx:282-283「创建时定死，运行中不可变更」）。

**缺口因此重定义为三件**：运行中不可切换（无 SetPolicyMode 端点）；plan 档无 ZCode 式
「批准→执行」出口（现状=批准也仅认可不执行，执行需重开会话）；四档无运行中教育面。

`ModePlan` 既有语义（spec 2026-09-14 §6 + 自动化契约复用）**不推翻**——本设计在其上
加出口，不改裁决矩阵本身。

## 1. 批二百五十 · 权限档运行中可切换 + 计划执行出口（对话模式骨架，P0）

### 后端

- **SetPolicyMode 端点**（照 SetThinking 全套模板：列已有零 DDL 增量）：
  `idl/session.thrift` 加 `SetPolicyModeReq/View`；`idl/bianque.thrift` 加
  `POST /api/v1/sessions/:session_id/policy-mode`；handler 收口=会话属主或 admin；
  service `session_meta.go` 校验 `policy.ValidMode` 归一后单列直写（repo 既有单列直写
  先例）；切换落 `operation_audited` 事件（op_type=policy_mode_switch，from/to，
  决策人）——切 full 档附 WARN 日志（「配置齐即激活须显性化」纪律）。
- **计划执行出口**（交接判定扩一分支，不动裁决矩阵）：
  `adviceHandoffDecision` 现要求 `lastStepIsGeneralist`；扩为
  `lastStepIsGeneralist || policy.Normalize(sess.PolicyMode)==policy.ModePlan`，
  底稿条件不变（FinalReportJSON 在场）。构式清单补「按计划执行」。**切档在引擎侧
  原子完成**（switchPlanToConfirm）：交接进场先把会话从 plan 切回 confirm 再进
  planAndApprove——原方案「前端先 PATCH 再发构式」有次序悖论（先切档则交接判据
  PolicyMode==plan 随即失效，构式反被软分诊处置词族劫走直派面），服务端单点切换
  兼治 IM 手打构式形态。只向 confirm 回落属安全方向，审批分离钳制不触。
- 钳制一致性：`admitSessionPolicy`（session_svc.go:275 审批分离钳制）对切换同样生效
  ——切换走 service 层同一入口，禁止 handler 直写列。

### 前端

- Composer 第二档 Segmented（权限档：确认/自动/计划/全放，带释义 Tooltip）与路由档
  并列；切换即时生效（同 setSessionMode 通道形态）。
- 终报卡/审批卡区：plan 档且终报含 RequiresApproval 方案时出「按计划执行」按钮
  （与批 207「发起审批」按钮同构，话术常量单源防漂移）。
- SessionHeader 徽标文案去「不可变更」改「点击切换」。

### 测试

service 包 SetPolicyMode 归一/守卫/钳制单测；handler IDL 契约测试（make idl-gen &&
ts-gen 成对）；交接扩分支 scheduler 单测（plan 档底稿在场/缺席/非 plan 档三态）；
前端组件测试（Segmented 切换、按钮编排顺序断言）；e2e 新段：plan 档创建→批准仅认可→
点按计划执行→审批单再现→deny 收敛（沙盘 mock）。

## 2. 批二百五十一 · 通用提问卡 ask_user（P0）

ZCode 的 AskUserQuestion 形态：运行中任何专家可发起结构化提问（问题+选项+说明），
执行挂起等待回应。

- **后端**：内置工具 `ask_user`（注册于 internal/engine/tools/，platform 容器治理
  词表进 internal/agents 单源）；payload={question, options:[{label,description}],
  multi_select}。实现形态=**审批闸同构**：runApprovalGate 的挂起原语（created→
  waiting→终态 + sweep 超时）复用，request_type=ask_user，决策选项=选项 label 或
  自由文本（消费走 bq_session_input 单源通道，非审批单表）。超时收敛纪律：
  **不允许无限等待**（诊断会话烧预算硬约束）——缺省 30 分钟窗（与审批窗同量级，conf
  可调），超时按声明假设继续（`ask_user_expired` 事件 + 工具返回「按假设 X 继续」
  文本，不炸会话）。
- **事件**：`ask_user_requested / ask_user_answered / ask_user_expired` 三词进
  eventbus 单源；payload 含 `text_render` 纯文本形态（IM 预留字段，批 247 TeamTag
  先例：字段先行消费后续）。
- **前端**：独立 QuestionCard（从 IntentRouteCard 澄清面分家），选项按钮点击=直投
  input；「其他」=预填 composerDraftStore；与审批卡同入「待响应卡族」定位+闪烁
  （EventTimeline 审批定位逻辑参数化复用）。分享页只读显卡不显按钮。
- **工具面授权**：ask_user 缺省只授对话型入口（ask-ops/generalist/直派专家），链内
  节点不授（链=确定性拓扑，提问会破坏无人值守语义——巡检/自动化在案形态）。

## 3. 批二百五十二 · 会话级选模（全量开放，P0，工程最重）

粒度=平台模型档案名（非任意模型名）。九块缺口（勘探在案）逐块处置：

1. 数据/契约面：Session 加 `model_profile` 列 + `SetModelReq/View` 端点 +
   `CreateSessionReq.model_profile`（thinking 模板第三次照抄）。
2. 路由器：`routerState` 快照加「档案名→装饰链」map（`BuildRoleModelRouter` 装配期
   顺手留存，`internal/llm/router.go:33-44/:87-198`）；`Resolve` 加档案参数，
   For/ModelName/Resolve 三口径同源。
3. 透传：steps_llm.go `Model: sess.ModelProfile`（thinking 同通道）；子派工
   （dispatch_agent/dispatch_explore 硬编码 off 的先例位置）本期仍平台角色，不动。
4. 用户面 `/models` 端点：仅 名称+能力标签+可选标记（不带 base_url/key 掩码，
   非 admin 门）。
5. 回落策略（拍板点已拍）：档案悬空（UpdateLLM 全量语义删档案）→ 回落角色缺省链 +
   `model_fallback` 事件 + WARN，不报错不炸会话。
6. 凭证归属：**本期不做用户自带端点**（新凭证类型+出网门，挂账独立批）——**已由批二百五十七清偿**：
   llm_api 内建类型（base_url/api_key/model）+会话选模 `cred:<实例名>` 形态+执行期 BYOCache 装链
   （独立并发闸/键含更新位点+字段摘要/judge 豁免），五闸收口（类型存在启用+使用作用域+字段齐+
   出站守卫+写面可见），详见 docs/CREDENTIALS_GUIDE.md §6。
7. per-call 推理参数：不做（agentkit 无 extra_body 钩子，跨仓改造挂账；思考强度沿用
   既有换链实现）。
8. 旁路面：意图/记忆/runbook/nl-draft 等 8+ 处固定 slug 直取 For——本期明示不覆盖
   （选模只作用专家运行链），spec 记录边界防误读。
9. 成本透出：llm_usage 已带 model+pricing；`/models` 列表带「缺省计价已配」标记；
   会话级成本汇总前端后续（看板已有 by_model 面 admin）。

配额护栏：匿名/未登录强制缺省档（anon_force_fast 同族判据）；anon/user 配额量纲不变
（token 数口径与模型无关，按模型计价差异只影响成本可见性，不做按模型额度——YAGNI）。

## 4. 批二百五十三 · 呈现密度与消息操作（P1，纯前端）

- 轮折叠头汇总行：「⏱ 3m12s · 14 工具 · 82k tokens · 2 审批」——从既有事件前端派生
  （批 235 瀑布先例，assemble 层纯函数，零后端零 IDL）。
- 连续 tool_call/tool_result 折叠组：ObservationFeed 层合并「已执行 N 步」可展开。
- 用户气泡 hover 操作：复制 / 编辑重发（预填新消息，非改史——事件不可变纪律）；
  助手文本复制。**不做重新生成**（诊断语义重、成本大）。
- 思考块默认折叠+耗时标注（对齐 ZCode Think 形态，LiveOutputStream 现形态微调）。

## 5. 批二百五十四 · 输入台（P1，前端+槽位）

- 斜杠命令面板：`/` 弹白名单指令（/快答 /深诊 /通用 /探索 切路由档；/确认 /自动 /计划
  /全放 切权限档；/新建 /帮助），纯前端动作映射，**不进 LLM 不进路由**（命令=确定性
  本地操作，无歧义面）。
- `@专家` 提及：候选=Registry 在册可见专家（团队可见性对齐 ValidateExpertSlugFor
  闸），选中写 PinnedExpert 粘性通道（既有语义复用，非新机制）。
- 会话级草稿 localStorage（切会话不丢输入）。

## 6. 全局不做清单（扁鹊特点收口）

- ZCode 本机文件编辑/diff 面不搬（对话对象=基础设施非代码）。
- plan 多轮修订循环不做（现有驳回修订 1 次已是上限）。
- 用户自带 LLM 端点凭证：挂账已由批二百五十七清偿（见 §3.6）；per-call extra_body 参数：
  批二百五十八跨仓领号推进中（agentkit transport 钩子+bianque 接线，缺省仍换链零漂移）。
- 提问无限等待不做（超时=声明假设继续）。
- 模型选择器不做 per-user 权限矩阵（ModelPolicySet role→档案集沿用）。

## 7. 执行约束（每批）

领 BATCHES.md 号即提交防撞；IDL 改动 `make idl-gen && make ts-gen` 成对（契约测试拦截
漂移）；`CGO_ENABLED=0`；web 改动 `make console-build` 与 go build 成对；提交前
`make architecture-check`；e2e 外层端口 8977+ 先 `ls -lt /tmp/bianque-e2e-*-assert.log`
辨并行；脚本改动 `bash -n` + `${VAR}` 花括号形态；中文批量 Edit 后 grep U+FFFD。
