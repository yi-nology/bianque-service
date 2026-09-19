# 批次二十七——后端高内聚低耦合收敛设计

日期：2026-09-19 ｜ 类型：纯重构（行为保持） ｜ 状态：已实施

## 0 背景与目标

用户指令：后端布局混乱、复用度低，深度优化为高内聚低耦合。全量只读审计（19 组重复、
包依赖矩阵）后按收益/风险比选型。三条原则：

1. **行为保持**——除 §3 列出的两处已确认语义分叉修复外，其余逐字节等价；
2. **不破坏既有裁定**——handler 文件不拆（hz 约定）、biz 生成层不碰、`internal/llm/mock.go`
   有用户未提交改动不碰；
3. **有据可查**——每个收敛点都有 file:line 证据（见各节）。

## 1 范围（做）

### A 服务侧事件发布唯一出口（10 拷贝 → 1）
「脱敏 → InsertEvent 落库拿 bq_event 自增 ID → Bus.Broadcast」三步曲散布 10 处
（service×8 + scheduler.pub 规范版 + EmitSystemEvent 规范版）。收敛为
`service/systevent.go: publishEvent` 单一出口，各 svc `emit` 方法退化为薄委托
（调用点零改动）。**顺带修复**：automation/chain 两份 emitAudit 缺 logredact 脱敏、
且用请求 ctx（§3）。

### B 审批决策收敛（approval_svc）
`Decide`/`DecideSystem` 逐字重复的 decision 校验、过期 deny 红线、token 签发抽
`validateDecision`/`rejectExpired`/`mintToken`；「stopTimer→重读行→emit→notify→唤醒
waiter」收尾四连 ×4（Decide/DecideSystem/CancelPending/expireOne）抽 `settle`。

### C scheduler 编排样板收敛
- `symptomLine(host,input)`：`"检测对象：host。input"` 拼接 12 处；
- `guidanceReport`：调度引导话术 Report 构造 4 份（scheduler.go:447-500）；
- `annotateJudgeVeto`：合议否决留痕逐字同 2 份（flows.go:107-111 vs 600-604，
  含被复制的修复注释——漂移隐患本体）；
- `finalizeWithPlan`：终局组装逐字同 2 份（flows.go:120-125 vs 614-617）；
- `finalizeStepReport`：报告落库+环节终态+事件三连 3 份（faultChain/packChain/
  finalizePatrolStep 泛化）；
- `fanoutReports`：并行扇出块 2 份（flows.go:49-59 vs 219-229）；
- `openFlowStep`：四流顶部建步+created→running 4×6 行；
- `finalizeCancelled`：取消收敛三连 3 份（scheduler.go×2 + recovery.go）；
- ErrSteered 内联收尾（scheduler.go:505-512）改调既有 `finalizeSteered`（同文件一份
  逻辑两份实现）；
- flows.go 私有 `unwrapMCPText` 删除，改用 `protocol.UnwrapMCPText`（规范版逐段容忍，
  单 text 信封下等价）。

### D model 单源（状态与机器身份）
`internal/model/status.go`：会话状态 7 常量、审批状态 5 常量（无类型字符串常量，
替换不改值）；`CreatorAutomation`/`CreatorAlerts` 前缀常量 + `IsMachineCreator`
（现为 session_svc 与 scheduler 逐字双份，前缀字面量散布 8 处）。环节状态不另设源
——statemachine.StepStatus 已是 single source，TransitionStep 裸字面量登记为已知
缺口不做。

### E service 小件
- 技能写回骨架 `writeSkill`（SetSkillContent/SetSkillMode 25 行逐字同）；
- `slicesContains`/`containsStr` 同文件孪生合一；
- rand 三份（randHex/randToken/randChars）归 `service/random.go`（实现不动，仅归拢）。

### F repo 锚点 CAS 事务骨架
`AdvanceAutomationNext`/`CompleteAutomationIfAnchor` 事务+锁定+锚点比对完全同构
（repo_automation.go:93-135），抽 `withAutomationAnchor`。

### G main.go 装配收敛与拆分（1112 行 → 5 文件）
- `buildRunner`/`buildIntentRouter` 唯一出口：boot（:505-516）与 reload rebuild
  （:607-619）双构造链必须同步是最大漂移面；`WithSkillOverrides(nil)` 等价于不调
  （runner.go:108-111 直存），boot 统一传 nil；
- Notifier 单实例共享（无状态：url/channel/baseURL/client，notifier.go:28-33）；
- `loopTicker`/`consumeBus`/`consumeBusWithTicker` 后台循环助手（ticker×6、
  Subscribe×5 同构）；初始 sweep 语义由助手前置回调保持；
- `flagValue` 合一 envFlagValue/mintFlagValue 孪生；
- 按关注点拆文件：`main.go`（入口/flag/种子合并）、`run.go`（runApp 编排骨架）、
  `wiring_engine.go`（引擎装配）、`wiring_services.go`（服务/HTTP/健康/路由）、
  `background.go`（后台任务）；注释与装配顺序（停机顺序即正确性等）随代码原样迁移。

### H handler 请求样板收敛（单文件 bianque_api.go，不拆文件）
- `operatorOf`：匿名回退 4 行块 ×14；
- `bindReq`：BindAndValidate+400 统一 ×39（两种文案「请求体非法/请求参数非法」以
  参数保留）；
- `parseRunAt`、Automation 构造、AuditItemView 映射同文件逐字双胞胎各合一；
- `nonNil[T]` 泛型归一 thrift list 零值 nil→`[]`（25 处，替代逐字段 3 行 if）。

## 2 明确不做（收敛否决记录）

| 项 | 理由 |
|---|---|
| intent.go 词表扫描七连（G9） | 各层判据有意差异（P0 守门/路由词/症状层），强行抽象造参数泥球 |
| MCP JSON 解包三变体（unwrapMCPJSON/parseProbeResult/parseShellResult） | 信封优先序与契约谓词各不相同（map 误命中防护 vs success/local 键判别），统一需顺序参数=更复杂 |
| handler 文件拆分 | hz 约定（2026-09-19 裁定） |
| boot 与 expert_svc.buildNextLocked 的 toggle→map 跨包重复 | boot 时点 ExpertSvc 未建，收敛需倒装配顺序，风险>收益 |
| steps.go runAgentStep 的 ReportValidated 载荷 | 与 finalizeStepReport 键不同（agent vs evidence），语义不同不硬合 |
| tools/、web/、biz 生成层 | 不在本次范围 |

## 3 行为变更点（仅两处，均为缺陷收敛）

1. **automation/chain emitAudit 补 logredact**：与其余 8 处发布点同一脱敏标准——
   审计面一致性修复；
2. **服务侧事件发布 ctx 统一 detached 短超时**：原 automation emitAudit 用请求 ctx，
   请求取消会连坐丢审计——与 scheduler.pub 既有语义对齐。

## 4 验证门

`go build ./...` + `go vet ./...` + `go test ./...` 全绿；golangci-lint（已装则跑）；
`scripts/e2e-acceptance.sh`（BQ_E2E_PORT=8933 隔离端口）全绿。分域 5 笔提交 +
spec/changelog 各 1 笔；不推送（remote 空）。
