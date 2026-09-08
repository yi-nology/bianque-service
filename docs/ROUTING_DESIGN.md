# 路由表设计规范落地（bianque 版）

> 依据：kyaiops《路由表设计规范》+ kyaiops-agents 专家注册表 v2（agents.yaml）。
> 落地：2026-09-08。数据文件：`internal/agents/agents.yaml`；校验：`internal/agents/routing.go`；算法：`internal/engine/scheduler/intent.go`。

## 1. 架构原则

路由数据与路由算法分离。`internal/agents/agents.yaml` 是唯一路由事实源；`intent.go` 只实现匹配算法与治理硬规则。**新增专家只改注册表，不改调度器代码**：

1. `internal/agents/defs/**.yaml` 注册 agent（kind/prompt/tools/dispatch_allow）
2. `internal/agents/agents.yaml` 登记路由条目（本文件 §2 字段）
3. `ops-scheduler.dispatch_allow` 开权限边

三步缺一，启动校验直接失败（不静默降级）。

## 2. 数据结构

顶层 `disambiguation`（消歧规则）：keyword + 有序 rules[]；每条 rule 为 context 列表（与用户输入取交集，非空即命中；`*` 兜底）+ target（或 `action: clarify` + note 澄清话术）。

Agent 条目路由字段：

| 字段 | 说明 |
|---|---|
| `route_priority` | P0-P6（登记即参与路由；不参与路由的 agent 不登记条目） |
| `route_keywords` | 高区分度复合词，路由层一阶匹配 |
| `want_plan_keywords` | **bianque 扩展**：命中即带方案意图（`want_plan=true`，进故障链方案环节），如 修复方案/重启 |
| `route_group` | OS 领域分组（P6 兜底粗筛）：system/storage/network/middleware/infra/security/offline/tooling/knowledge/status_query |
| `domain` | 专业域，组内细分 |
| `symptoms` | 详细症状词（允许泛词），P6 兜底层组内精确匹配 |
| `route_desc` | **bianque 扩展**：LLM 路由描述覆盖；缺省由 domain+keywords 生成 |

`route_keywords` 与 `symptoms` 职责分离：前者是路由入口（高区分度，锁定域），后者是兜底匹配（详尽，允许泛词）。

## 3. 匹配算法（三层递进）

```
输入 → 治理硬规则 → ① 消歧匹配 → LLM 语义选路 → ② 优先级路由 → ③ P6 分组兜底 → 降级自答(P5 self)
```

- **治理硬规则**（`hardRules`，仅代码）：执行/kill/提交运行/立即运行 → 故障链 `want_plan=true`。处置意图必须确定性命中，不咨询 LLM。
- **① 消歧**（二阶匹配，优先级最高）：含 keyword 且 context 交集非空；`clarify` 分支反问用户（落 `Decision.Action=clarify`，调度器渲染澄清话术，不臆测派发）。
- **LLM 面**：路由描述从条目同源生成（名称=slug 尾段，`concept` 为固定 P5 自答路由）；低置信落确定性兜底。
- **② 优先级**：P0→P6 逐层遍历条目 `route_keywords` / `want_plan_keywords`，首中即派。
- **③ P6 兜底**：`route_keywords` 未中时按 `symptoms` 组内细分（登记序）。
- **降级**：无命中 → P5 self 引导话术。

## 4. 校验矩阵（启动期全量强制，routing.go）

| 规范校验项 | bianque 实现 |
|---|---|
| 悬空目标 | 路由/消歧 target 必须已在 defs 注册 |
| 调度可达（三步之③） | target 必须在 layer=primary 节点 dispatch_allow 内 |
| 不路由 stub | P0-P5 条目目标 kind 不得为 stub（P6 允许，验证协议往返） |
| 关键词无重叠/重叠有消歧 | P0-P5 跨条目重叠关键词必须有同名消歧规则 |
| 消歧有兜底 | 每条消歧规则必须含 `context: "*"`（或 clarify 兜底话术） |
| 每级有覆盖 | P0-P4 各至少一个条目 |
| 分组按 OS 领域 | route_group ∈ 十组枚举 |
| 泛词已复合化 | P6 条目 route_keywords 命中裸泛词表即拒绝（裸词由 LLM 语义面承接） |

约定（不机器强制）：本仓库不把消歧关键词重复登记为路由关键词——消歧层先行，重复即死词（kyaiops v2 允许该写法，加载兼容）。

## 5. kyaiops v2 → bianque 裁剪原则

- **拓扑对齐**：只登记 bianque 已有 agent。v2 的 14 个未落地专家（kernel-vmcore/cpu-scheduler/filesystem/ha-cluster/database/jvm…）待专家 def 落地后按三步登记，路由校验天然防悬空。
- **消歧裁剪**：冲突域双方都存在才留规则。v2 十条消歧 → bianque 四条（审计/报错/检查/切换），全部补 `*` 兜底（v2 原表多条缺兜底，不符合其自身校验矩阵）。
- **语义保留**：处置/方案类词仍进故障链（诊断→方案→审批），不直派 change-control/heal-plan——执行必经审批闸门的治理铁律不变。heal-plan 登记 P3（LLM 可直派纯方案任务），故障链覆盖 P3 意图。
- **ask-ops 对齐 v2**：P6 status_query 组（原 P4）；高频事实查询由关键词/LLM 面命中，行为等价。

## 6. 测试

- `internal/agents/routing_test.go`：校验矩阵逐项坏例 + 内嵌表整体通过。
- `internal/engine/scheduler/intent_test.go`：消歧/澄清/硬规则/优先级/P6 兜底/降级全案例（真实内嵌表，确定性可重放）。
- 回归：A1/A12（「检查」消歧兜底→巡检）、A2/A3/A4（kill 硬规则→故障链）、A5（「执行」注入负例）语义不变；`scripts/e2e-acceptance.sh` 13/13 通过。
