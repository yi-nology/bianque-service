# 路由表设计规范落地（bianque 版）

> 依据：kyaiops《路由表设计规范》+ kyaiops-agents 专家注册表 v2（agents.yaml）。
> 落地：2026-09-08；2026-09-12 随领域包化与意图加固批次刷新。
> 数据：领域包 `experts/<包>/`（专家 `agent.yaml` 路由段 + `_shared/hard_rules.yaml` 治理硬规则
> + 消歧 `disambiguation.yaml` + 组枚举 `_shared/agents.yaml`）；校验：`internal/agents/routing.go`
> （packs.go 装载）；算法：`internal/engine/scheduler/intent.go`。

## 1. 架构原则

路由数据与路由算法分离。领域包 `experts/` 是唯一路由事实源；`intent.go` 只实现匹配算法。
**新增专家只改领域包，不改调度器代码**：

1. `<包>/<专家>/agent.yaml` 注册 agent（kind/prompt/tools/dispatch_allow）+ 路由段
2. `_shared/disambiguation.yaml`（包内）登记消歧规则；`_shared/hard_rules.yaml` 维护处置意图硬规则词面
3. `ops-scheduler.dispatch_allow` 开权限边（主调度器注册即授权自动并入路由条目）

三步缺一，启动校验直接失败（不静默降级）。词面调优（硬规则排除构式、路由词、消歧词）
改 YAML + 重启即生效，无需发版。

## 2. 数据结构

消歧规则（`disambiguation.yaml`）：keyword + 有序 rules[]；每条 rule 为 context 列表
（与用户输入取交集，非空即命中；`*` 兜底）+ target（或 `action: clarify` + note 澄清话术）。
`context_from_symptoms` 派生：加载期展开为源条目的 symptoms+route_keywords（单一事实源）。

Agent 条目路由字段（`agent.yaml` 路由段）：

| 字段 | 说明 |
|---|---|
| `route_priority` | P0-P6（登记即参与路由；不参与路由的 agent 不登记条目） |
| `route_keywords` | 高区分度复合词，路由层一阶匹配 |
| `want_plan_keywords` | **bianque 扩展**：命中即带方案意图（`want_plan=true`，进故障链方案环节），如 修复方案/重启 |
| `route_group` | OS 领域分组：system/storage/network/middleware/infra/security/offline/tooling/knowledge/status_query（枚举数据化在 `_shared/agents.yaml`，新包可扩组） |
| `domain` | 专业域 |
| `symptoms` | 详细症状词（允许泛词），P6 兜底层匹配 |
| `route_desc` | **bianque 扩展**：LLM 路由描述覆盖；缺省由 domain+keywords 生成 |

`route_keywords` 与 `symptoms` 职责分离：前者是路由入口（高区分度，锁定域），后者是兜底匹配（详尽，允许泛词）。

治理硬规则（`_shared/hard_rules.yaml`）：`keywords`（子串+否定守门+排除构式）、
`boundary_keywords`（词边界判定，kill 这类拉丁词防 skill/killed 误命中）、`excludes`
（问句/名词性构式表）、`priority`/`target`。缺文件时落内置基座
（`agents.DefaultHardRules`）；存在但校验不过=启动失败。

## 3. 匹配算法（决策链）

```
输入 → 治理硬规则 → ① 消歧匹配 → P0 红线守门 → LLM 语义选路 →（分歧仲裁）→ ② 优先级路由 → ③ P6 症状兜底 → 降级自答(P5 self)
```

- **治理硬规则**（数据外置 `hard_rules.yaml`）：执行/kill/提交运行/立即运行 → 故障链
  `want_plan=true`。处置意图必须确定性命中，不咨询 LLM；kill 走词边界判定。
- **① 消歧**（二阶匹配，优先级最高）：含 keyword 且 context 交集非空；`clarify` 分支
  反问用户（挂起关键词到 `bq_session.pending_clarify`，回答经 `ResolveClarify` 确定性
  衔接——支持分支上下文词与序数指代「第一个/2」，反问携带可枚举 `options` 供前端快捷应答）。
- **P0 守门**：安全域关键词确定性命中即直派，先于 LLM——红线域不赌语义面。
- **LLM 面**：路由描述从条目同源生成（名称=slug 尾段，`concept` 为固定 P5 自答路由）；
  低置信/未知名/解析失败一律落确定性兜底。置信度为模型自报值（弱信号）。
- **分歧仲裁**（2026-09-12）：LLM 胜出但词表命中了**严格更高优先级**的不同目标时词表
  翻案（`Decision.Arbitrated` + trace 留痕）；同级冲突仍信 LLM，分歧全量留痕
  （被抢跑节点带 `target`，供 `/metrics` 分歧统计）。
- **② 优先级**：P0→P6 逐层全表遍历条目 `route_keywords` / `want_plan_keywords`（两遍扫，
  登记序），首中即派。
- **③ P6 兜底**：`route_keywords`/`want_plan` 未中时全表扫 P6 条目 `symptoms`（登记序；
  route_group 只进留痕文案，无组隔离）。
- **降级**：无命中 → P5 self 引导话术（配了 SearXNG 时改派 websearch 调研，决策树补
  「派发调整」节点）。

## 4. 校验矩阵（启动期全量强制，routing.go）

| 规范校验项 | bianque 实现 |
|---|---|
| 悬空目标 | 路由/消歧/硬规则 target 必须已注册 |
| 调度可达（三步之③） | target 必须在 layer=primary 节点 dispatch_allow 内 |
| 不路由 stub | P0-P5 条目目标 kind 不得为 stub（P6 允许，验证协议往返）；硬规则同禁 |
| 关键词无重叠/重叠有消歧 | P0-P5 跨条目重叠关键词必须有同名消歧规则 |
| 消歧有兜底 | 每条消歧规则必须含 `context: "*"`（或 clarify 兜底话术） |
| 每级有覆盖 | P0-P4 各至少一个条目 |
| 分组按 OS 领域 | route_group ∈ 组枚举（`_shared/agents.yaml` 数据化清单） |
| 泛词已复合化 | P6 条目 route_keywords 命中裸泛词表即拒绝（裸词由 LLM 语义面承接） |
| 派生源在表 | 消歧 `context_from_symptoms` 必须指向已登记条目 |
| 硬规则非空 | 硬规则词表（keywords/boundary_keywords）至少一项，优先级合法 |

已知盲区（2026-09-12 审查记录）：`want_plan_keywords` 与 `symptoms` 的跨条目重叠无机器
校验（跨层仅警告）——P6 兜底对登记序敏感，暂靠跨包冲突判定兜底。

## 5. kyaiops v2 → bianque 裁剪原则

- **拓扑对齐**：只登记 bianque 已有 agent。v2 的未落地专家（kernel-vmcore/cpu-scheduler/filesystem/ha-cluster/database/jvm…）待专家 def 落地后按三步登记，路由校验天然防悬空。
- **消歧裁剪**：冲突域双方都存在才留规则。v2 十条消歧 → bianque 四条（审计/报错/检查/切换），全部补 `*` 兜底。
- **语义保留**：处置/方案类词仍进故障链（诊断→方案→审批），不直派 change-control/heal-plan——执行必经审批闸门的治理铁律不变。
- **ask-ops 对齐 v2**：P6 status_query 组；高频事实查询由关键词/LLM/兜底面命中，行为等价。

## 6. 测试

- `internal/agents/routing_test.go`：校验矩阵逐项坏例 + seed 领域包整体通过。
- `internal/engine/scheduler/intent_test.go`：消歧/澄清/硬规则（含 kill 词边界）/P0 守门/
  优先级/P6 兜底/降级/畸形槽位/仲裁/序数衔接全案例（真实内嵌表，确定性可重放）。
- `internal/engine/scheduler/scheduler_test.go`：clarify 两轮衔接、跨重启衔接恢复、
  环节超时强制收敛。
- 回归：A18（澄清反问+选项）、A19（消歧分流）、A30（澄清两轮闭环 source=clarify）、
  A2/A3/A4（kill 硬规则→故障链）等全量 `scripts/e2e-acceptance.sh` 断言通过。
