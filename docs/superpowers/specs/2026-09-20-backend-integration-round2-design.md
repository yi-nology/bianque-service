# 批次二十八——后端全面整合·第二轮（批次二十七续）

日期：2026-09-20 ｜ 类型：纯重构（行为保持） ｜ 状态：已实施

## 0 定位

批次二十七建立单源锚点后，本轮消化上批标记「二批/谨慎」的区域，并把两处上批否决项
升级为「骨架下沉、语义留在调用方」的折中收敛。原则不变：逐字节行为保持（两处文案
修正见 §3）。

## 1 范围（做）

### A MCP 信封解析骨架下沉 protocol（上批否决项的折中）
三处 JSON 解析器（credential `unwrapMCPJSON` / host `parseProbeResult` / executors
`parseShellResult`）上批否决「完全统一」：信封优先序与契约谓词各不相同。本轮抽出
信封提取骨架 `protocol.EnvelopeCandidates(raw, envelopeFirst)`：
- `envelopeFirst=true`（unwrapMCPJSON）：内层文本段在前、裸串兜底在后——目标是无谓词的
  map 直解，信封本身也是合法 map，必须先试内层防误命中；
- `envelopeFirst=false`（另两处）：裸串在前——调用方谓词（`success`/`local` 键判别）
  能识别并拒绝信封形态。
候选序列逐字节等价，谓词与目标类型留在调用方；`UnwrapMCPText` 改建于同一骨架。

### B service 侧 MCP 直调骨架（G7）
`invokeMCPTool`（host Probe / credential 连通性测试共用）：取工具→空判→InvokableTool
断言→调用+计时，opLabel 参数保留「探测/测试」两套既有文案，reason 由调用方映射进
各自结果类型。scheduler 侧不收敛：toolsForServer 已单源，runToolNode/collectSnapshot
剩余各自仅 3-4 行且失败文案按阶段不同（SetStepError 落台账），强行合并会抹平台账
文案颗粒度——收益为负。

### C 链子环节建行（G10 深化）
- `startChainStep`：链子环节建行 + created→running（runToolNode/runExecuteNode 共用；
  createErr/startErr 分开返回，tool 降级续行 / execute 致命由调用方定夺）。
- **beginApprovalStep 否决（实施中裁定）**：plan 与 chain 的闸门建行三段迁移表面同构，
  但 waiting 迁移失败口径真实分叉——TransitionStep 的 `!ok`+nil err 竞态窗口（他方已
  迁移 0 行）下 plan 严格按失败（含 SetStepError+pubStepFinished 留痕），chain 宽松仅
  看 err；硬合需 tri-state 返回+口径参数，泥球成本>8 行收益。登记为有意保留的分叉。

### D 巡检/健康检查 analyzer 双路统一（G8 深化）
- healthcheckFlow 的匿名 findings struct 与 `patrolFinding` 字段全同 → 统一用后者；
- `runSysprobeAnalyzers`：sysprobe run_analyzers 一次采集 + 信封解析（findings/运行数/
  跳过数），失败语义两路不同（patrol 回落全量、healthcheck 环节 failed）由调用方处置；
- `explainInvolvedDomains`：域指令映射 → 插拔过滤 → 逐域解释子步 fanout（「逐条对应
  analyzer_id、禁止新增 findings」解释约束两路同源），lead 文案参数化保留两路口径。

### E 假复用改真复用（G18）
- `ExpertSvc.Resync` = `swapPlugLocked(s.store.Load())`（两份 buildNext→commit→
  lineage.Resync 三连合一）；
- `validateSpec` 前半改调 `validateSessionInput`（注释自称复用会话侧规则实为复制）。
  规则本就同一（validEntry 白名单/host 正则/maxInputLen 共享变量），文案对齐见 §3。

### F 补完批次二十七缺口：环节状态裸字面量收敛
`statemachine` StepStatus 常量改为**无类型**常量（typed 用法全兼容），替换
TransitionStep 三参/pubStepFinished 终态/CaseStep `Status:"created"` 等全部环节状态
位点（scheduler 包内）；`string(statemachine.StatusXxx)` 冗余转换顺带清理。metrics
标签、StepType 字面量不在本次范围。

### G 小件
- alert `settleBackfill`：占坑行回填+事件三处（webhook 主路径/链会话/风暴合并）合一；
- runApp 抽 `setupCredentialPlane`/`setupMCPPool`/`setupDomainPacks` 三段独立装配。

## 2 明确不做

| 项 | 理由 |
|---|---|
| beginApprovalStep 闸门三段迁移硬合 | waiting 迁移失败口径真实分叉（plan 严格含竞态 0 行、chain 宽松），硬合造 tri-state 泥球 |
| scheduler 侧 MCP 直调收口 | toolsForServer 已单源，残余 3-4 行/处且 SetStepError 台账文案按阶段颗粒度不同 |
| notify/skip 链节点套 startChainStep | created→直接 succeeded/skipped，迁移形态不同 |
| intent.go 词表扫描、handler 文件拆分、boot toggle→map | 沿袭批次二十七 §2 否决 |
| truncateErr/firstLineN 合一 | 语义不同（错误串截 500 字节 vs 工具输出截 N 字符加省略号） |
| nil-safe 日志缝 5 份 | 语义重复非代码重复，抽象层成本>3 行函数 |
| service 包拆子包 | 单包多文件非反模式，import churn 巨大收益存疑 |

## 3 文案变更（两处，均为一致性修正）

1. `validateSpec` 的 input 必填/entry 非法文案对齐会话侧（entry 文案此前漏列 chain，
   但 validEntry 白名单本就含 chain——文案与实际规则不符属缺陷修正）。

## 4 验证门

同批次二十七：build/vet/lint/单测全绿 + e2e（BQ_E2E_PORT=8933）全绿；分域提交、不推送。
