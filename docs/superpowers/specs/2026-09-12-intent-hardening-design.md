# 意图识别加固（2026-09-12）设计

> 状态：已实施——加固三修随 a7da8f7 槽位化批次落地（2026-09-19 登记复核）

## 背景与实锤弱点

对 `internal/engine/scheduler/intent.go` 决策链（硬规则 → 消歧 → P0 守门 → LLM →
优先级关键词 → P6 兜底 → 自答）做弱点盘点，确定性路径（nil 模型可重放）逐一实锤
三处误路由，均为「某一层先命中的词静默吞掉同句中更明确的意图」：

| # | 弱点 | 实锤输入 | 实际（改前） | 期望 |
|---|------|----------|--------------|------|
| A | want_plan 全表扫被 route 词抢跑，方案意图静默丢失 | 「nginx 挂了，帮我重启一下」 | fault + wantPlan=false（挂了先中） | fault + wantPlan=true |
| A' | 同上，P6 route 词 | 「磁盘满了，给个修复方案」 | io-analysis + wantPlan=false | 目标不变 + wantPlan=true |
| B | 硬规则「执行」误报：问句/名词性构式当处置命令 | 「怎么执行这个脚本」「查看可执行文件权限」 | keyword-hard → fault+plan | 不触发执行链 |
| C | 消歧「检查」"*"兜底吞工具生成意图 | 「写个脚本批量检查异常进程」 | 巡检 | script-assistant |

弱点 A 的危害在真实模式同样存在：LLM 面胜出时 WantPlan 恒为 false（want_plan 词表
从未参与 LLM 胜出分支），「服务不对劲，重启一下试试」即使 LLM 正确路由故障链也拿不到
方案+审批环节。

## 备选方案与取舍

1. **确定性小改三处（选定）**：WantPlan 改为跨层意图槽位 + 硬规则排除构式表 + 消歧
   补脚本分支。零架构变更，决策链顺序不动，全部可单测重放。
2. **LLM/词表置信度仲裁**（conf 阈值分层，低置信时词表抢回）：推翻已拍板的「LLM 面
   优先于词表层」决策链顺序，实弹回归面不可控，弃。
3. **意图槽位化重构**（want_plan/action 独立于目标分类）：架构级变更，超出本次范围；
   已于同日下批落地，见 [2026-09-12-intent-slots-design.md](2026-09-12-intent-slots-design.md)。

## 设计

### A. WantPlan 跨层意图槽位

`firstWantPlanHit(lower)` 一次全表扫 want_plan_keywords（复用 KeywordHit 含否定守门），
各层胜出时随决策补带：LLM 胜出、P0 守门、优先级 route 词命中、P6 兜底四处
`WantPlan: wpHit`；消歧胜出在后处理补带（clarify/self 除外）。留痕上由
`wantPlanSuffix` 在胜出节点 Detail 标注「方案意图『重启』」——目标出自所在层、
意图槽位来源分离，决策树可直接复盘。

语义边界：路由目标完全由所在层决定，槽位只补 flag 不改目标；无 route 词命中时既有
want_plan 全表扫（路由到故障链属主）原样保留。下游仅 faultChain/runPackChain 消费
（衔接方案+审批闭环，审批闸门兜底），非链目标不受影响。

### B. 硬规则非处置构式守门（位置感知）

`keywordRule` 增 `excludes` 字段（数据化，仅「执行」规则配置）：问句构式
（怎么执行/如何执行/能否执行/执行吗…）与名词性短语（可执行/执行计划/执行结果/
执行日志…）。判定在 agents 层新增 `KeywordHitExcept(lower, kw, masks)`：逐处扫描
关键词命中，命中位置**落在任一排除构式短语内部**该处才作废（继续找下一处），
否定守门与 KeywordHit 一致——「先看下执行结果，怎么执行再定」两处均作废，
而「kill 掉进程，稍后看下执行结果」的 kill 不受「执行结果」牵连（整条规则让位的
朴素做法会误伤共句真处置词，实现时已弃）。硬规则让位时决策树留痕
（layer=hard，Label=排除构式「X」）。真执行意图（立即执行/kill/提交运行）不受影响。

### C. 消歧「检查」补脚本生成分支

`os-basics/disambiguation.yaml` 的「检查」规则**头部**（先于安全/IO/内存/网络域分支）
加 script-assistant 分支（context: [脚本]）：「写个脚本检查X」是工具生成诉求，域词
（磁盘/内存…）只是脚本对象，不应判域内检查。无「检查」二字的工具诉求
（「写个巡检脚本」）仍落既有路径，见残差。

### 校验与兼容

- 新增单测：`TestClassifyWantPlanCoExist` / `TestClassifyLLMWantPlanSlot` /
  `TestClassifyHardRuleExcludes`，并扩 `TestClassifyCheckDomain` 脚本分支用例。
- e2e 全部 17 个会话输入逐一核对：执行类输入均不含排除构式、无 route 词+方案词
  共现、无「检查+脚本」共现——既有断言零路径变化。
- 决策链顺序、agents.yaml 唯一事实源、插拔闸门、否定守门均不动。

## 残差（记录不处理）

- 「巡检报告里显示 io 高」「写个巡检脚本」类：巡检 P1 入口词过强，确定性模式误归
  巡检；真实模式由 LLM+history 接住。治本需给「巡检」加消歧规则，但会让巡检 route
  词变死词、trace 层位移波及 e2e 断言，留待实弹再证。
- 硬规则排除表是枚举，未覆盖的构式仍可能误报；审批闸门兜底，安全面无损。
