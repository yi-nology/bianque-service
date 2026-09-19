# 批次三十：后端全面整合第四轮（外围面收敛 + 超长函数分段）

状态：已实施
日期：2026-09-20
前置：批次二十七/二十八/二十九（scheduler/service-automation/repo/handler 样板已深扫）

## 0. 目标与边界

本轮探索扫描聚焦前三轮覆盖不足的面：agents/、runner、protocol、credentials、conf、
llm、service 存量文件（inventory/expert/credential/host/runbook/overview/chain/
session）、cmd/bq-markettool、run.go。候选 12 项 → 人工逐项核实 → 9 项实施。

历史裁定沿用：intent.go 结构、MCP 解包三变体、审批闸门硬合否决、biz/handler 不拆文件、
runAgentStep OnEvent 闭包拆分（暂缓在案）、分页两口径合一。

## 1. chore：死代码与微死码清理

| 目标 | 位置 | 处置 |
|---|---|---|
| `ExpertRow.ToggleDigest` | expert_svc.go:487 | 删（导出「日志/调试用」全仓零调用） |
| `agents.LoadRoutingTable` | routing.go:211 | 保留+显式标记「测试装配入口，生产走 LoadExperts→ValidateAndBuild」（仅外部测试包 agents_test 引用，降级非导出会破坏测试） |
| 死分支 `if IsZero{} else {}` 两臂同值 | expert_svc.go:464 | 直接赋值 |
| 孤儿注释「Validate schema 白名单…」 | report_repair.go:459 | 删（Report.Validate 实际在 report_validate.go，搬迁残留；且注释内容与现函数无关） |
| 恒等分支 `if Confidence != Low { = Low }` | report_repair.go:83 | 直接赋值 |
| `strings.Repeat(" ", 0)` 恒空串 | llm/mock.go:236 | 删尾巴 |

## 2. chore：slices.Contains 三份手写拷贝替换

`credentials/stage.go containsStr`、`service/inventory_svc.go slicesContains`（注释自辩
「避免引入 slices 依赖」已失——仓库其他包均直接用 slices，三处手写才是不一致）、
`cmd/bq-markettool/mcp.go slicesContains` → 全部换 `slices.Contains` 删本地 helper。

## 3. refactor：状态字面量漏网四点（批次二十九后复查残留）

- overview_svc.go:109 同 switch 内 `"created","running"` 与 `model.SessionWaitingApproval`
  两套口径并存 → `model.SessionCreated/SessionRunning`
- runbook_svc.go:76 / automation_suggest.go:28 `sess.Status != "succeeded"` →
  `model.SessionSucceeded`
- automation_svc.go:592 环节 `st.Status == "failed"` → `statemachine.StatusFailed`

值不变纯替换。

## 4. refactor：llm ModelRouter 前缀选链单源

`For` 与 `ModelName` 各自手写「精确→最长前缀→缺省」循环（llm/router.go:134/153）。
抽 `bestPrefixKey[T](map[string]T, slug)` 泛型小函数共用——两段漂移会直接造成「用的
模型」与「计费归因模型名」不一致。同长度前缀不可能同时命中同一 slug，遍历顺序无关，
行为等价。

## 5. fix：boot 期 ReloadPacks 双扫 + 注释时序失实

`setupMCPPool`（run.go:165）已做凭证 pack boot 首扫；run.go:471 又无条件重扫一遍并打
告警——每 boot 全目录重扫、告警双份；且注释宣称「先于 MCP 装配」实际在其后执行。
删除 run.go:471 段（ReloadPacks 幂等原子换面，reload 闭包不受影响）。

## 6. refactor：agents 路由词跨包冲突判定单源（主拷贝两份归一）

packs.go:235（链条目）与 packs.go:623（专家条目）逐字节同构的「同层失败/跨层警告」
判定（仅变量名与返回形态差异）。抽 `registerRouteKeyword(kwOwner, kw, pack, prio, warns)`
单源；错误/警告文案逐字节保留（routing_test 有断言）。两处语义变体不动：
_shared 只查同层失败不写 owner（兜底目录不参与竞争）、WithExtraEntries 按条目列表扫描
（非 kwOwner 累积面）——是语义差异不是重复。

## 7. refactor：protocol walkNormalize 分段（139 行五类归一拆分）

按键簇抽 normalizeDecision / normalizeScope / normalizeCharts / normalizeBoolField /
fixRecommendationContradiction，主函数只留分发与递归（嵌套 5 层→每段独立可读）。
tolerance_test + report_test 覆盖充分，逐段搬运。

## 8. refactor：credentials Stager.Stage 分段（213 行五阶段）

抽 resolveRoots / expandRefs / materialize / assembleEnv / pruneStale 五个私有方法，
Stage 只保留锁+顺序编排。staging 是凭证安全面，stage_test.go 覆盖，逐段搬运不改语义。

## 9. refactor：bq-markettool cmdConvert 分段（270 行四阶段）

抽 convertStandaloneSkills / convertEmployee 两函数，主函数降为编排（离线生成工具，
markettool_test golden 兜底）。附带 `localEmployeeID(siteID, cfgID)` 首参恒忽略——删
包装或内联。

## 10. 暂缓（本轮不做）

- **runApp 再分节**：批次二十八已抽三段+段注释八节已承载定位性；「引擎装配」段返回面
  太宽（sched/policyGate/bus 被后续多段消费），抽函数=巨型签名伪收益+顺序敏感风险。
- runner toolsFor/InvokeTool 审计包装 8 行近似段：Mutating 判定语义不同（readonly 白名单），
  假重复不收敛。

## 11. 验收

go build/vet、全量 go test、e2e 全量（8933 隔离实例）。重点回归：agents 包路由校验
（文案断言）、protocol 容错归一、credentials staging、markettool golden。
