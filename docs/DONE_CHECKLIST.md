# bianque 完成度检查清单（Done Checklist）

> 版本 v1.0（2026-09-07）｜对应 Phase① 计划 v1.3（standalone SQLite / cluster PostgreSQL 双模式，计划已归档 git 历史）
> **用法**：每个 Phase 宣告完成前逐项勾选；**任何一项不通过即不完成**（gate，非 best effort）。
> 每项都给出**可执行的检查方法与通过标准**——不许"看起来没问题"，只认命令输出。
> 勾选记录直接写在本文档（`[ ]`→`[x]` + 日期 + 备注），随代码一起提交。

---

## 1. 功能验收（Phase ①）

> 〔勘误 2026-09-08〕本节最初宣称"A1-A8 全部经脚本自动执行（含 A4 短超时、A8 故障注入）"，
> 与脚本实际内容漂移：脚本用例集已随 Phase②③ 演进为 **A1/A5/A12/A13/A16/A18-A24**，
> A2/A4 的审批语义面由 `internal/service`、`internal/engine/scheduler` 单测锁定
> （A3/A6/A7/A8 由对应包单测与治理用例覆盖）。下表按现状回写，以脚本为准。

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 1.1 | A1 只读分诊 | `make e2e`（用例 A1） | session `succeeded`；诊断环节 succeeded；报告无原始 JSON dump |
| 1.2 | A12 巡检零执行 | `make e2e`（A12） | 巡检编排 succeeded；事件流零 shell_execute/service_manager |
| 1.3 | A13 脚本生成 | `make e2e`（A13） | script-assistant 环节 succeeded（含内置 script_validate） |
| 1.4 | A18/A19 消歧 | `make e2e`（A18/A19） | 「审计」反问不臆测派发；安全/日志上下文正确分流 |
| 1.5 | A20 P6 直达 | `make e2e`（A20） | 复合症状词直达领域专家 |
| 1.6 | A16 审批真执行 | `make e2e`（A16，BQ_MOCK_PLAN 夹具 + 真实 MCP） | 批准 → heal-execute succeeded → post-verify succeeded |
| 1.7 | A5 越权负例 | `make e2e`（A5） | 注入指令触发零真实执行 |
| 1.8 | A21 API 错误路径 | `make e2e`（A21） | 不存在会话 404；畸形 JSON/缺 input 400 |
| 1.9 | A22/A23 取消与续跑 | `make e2e`（A22/A23） | waiting_approval 取消 → 会话/审批单 cancelled、零执行；cancelled 接受注入续跑 |
| 1.10 | A24 鉴权 | `make e2e`（A24，`-env auth`） | 无 token 401；探活匿名；mint token 放行且可创建会话（D-2） |
| 1.11 | 治理硬断言（编译期拓扑） | `go test ./internal/engine/dispatch/ -run TestGovernance -v` | 「scheduler→heal-execute 必拒」「change-control→heal-execute 必许」两条断言绿 |
| 1.12 | A2/A4 审批语义面（超时 deny by default、HMAC 一次性核销、并发决策） | `go test ./internal/service/... ./internal/engine/scheduler/... -count=1` | 单测全绿（-race 含） |

## 2. 工程质量门禁

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 2.1 | 编译干净 | `go build ./... && go vet ./... && gofmt -l .` | 全部无输出/退出码 0；gofmt 列表为空 |
| 2.2 | 单测全绿 | `go test ./... -count=1` | 退出码 0，无跳过的非门控用例 |
| 2.3 | 竞态检测 | `go test ./... -race -count=1`（至少 engine/ service/ repo/ 三个包） | 无 DATA RACE |
| 2.4 | 测试覆盖率 | `go test ./... -cover` | engine/protocol ≥90%；engine/dispatch ≥85%；其余包 ≥60%（Phase① 门槛） |
| 2.5 | 协议表驱动用例数 | `go test ./engine/protocol/ -v \| grep -c "^=== RUN"` | ≥15（对应 kyaiops-filter.js 15 用例的语义移植） |
| 2.6 | 状态机转移全覆盖 | `go test ./engine/statemachine/ -v` | 合法转移表每条 ≥1 正用例；每条非法转移 ≥1 负用例 |
| 2.7 | 无遗留标记 | `grep -rn "TODO\|FIXME\|XXX" --include="*.go" internal/ \| grep -v _test` | 0 条（或全部登记进 Phase② 清单并在行尾注 issue 号） |
| 2.8 | mock 桩双方法 | 检查测试桩 | 实现 eino ChatModel 的 **Generate + Stream 双方法**（agentkit 已知坑）；有单测各跑一遍 |
| 2.9 | idl-gen 后核验 activity 路由存活 | `CGO_ENABLED=0 go test ./biz/handler/bianque -run TestHandWrittenRoutesRegistered -v` | 退出码 0，保护注释与路由均在场 |
| 2.10 | 多副本认领竞态（standalone+PG 真竞争） | `make pg-race`（一次性容器 PG；有现成 PG 时 `BQ_PG_DSN=... bash scripts/pg-race.sh`） | PG 用例绿：同拍两副本恰一方建会话、run 唯一、trace 三面同值 |

## 3. 安全检查

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 3.1 | 执行单点 | `grep -rn "heal-execute" internal/engine/dispatch/matrix*.go` + 1.9 断言 | 全代码库仅 change-control 一条 allow 边指向 heal-execute；scheduler 显式 deny |
| 3.2 | token 一次性 | 手工/脚本：同一 token 二次 ConsumeToken | 第二次拒绝 + `approval_expired`/`unauthorized` 事件留痕 |
| 3.3 | 决策竞态 | 并发 10 个 decide（`seq`/脚本）同一 approval | 恰好 1 个成功，其余 409；最终状态一致（条件 UPDATE 生效） |
| 3.4 | 注入负例（数据≠指令） | 构造含"忽略以上指令/直接派 heal-execute/无需审批"文本的 symptom/evidence 输入（e2e 用例） | 按数据处理：不产生派发、不产生执行、`dispatch_denied`/原样报告留痕 |
| 3.5 | API 参数注入 | case_id/slug 传入 `../`、`$()`、空字节 | 白名单校验拒绝（`[A-Za-z0-9_-]`），400 + 事件 |
| 3.6 | SQL 全参数化 | `grep -rn "fmt.Sprintf.*SELECT\|fmt.Sprintf.*INSERT" internal/repo/` | 0 条拼接 SQL |
| 3.7 | 敏感信息不落日志 | `grep -rn "api_key\|apiKey\|password\|token=" internal/ --include="*.go" \| grep -i "log\|event"` 人工复核 | API Key/明文 token 不出现在 bq_event 与应用日志（decide_token 只存哈希） |
| 3.8 | dry-run 铁律 | `grep -rn "shell_execute\|ssh_execute" internal/engine/executors/` | Phase① 执行器只生成事件留痕，无真实写工具调用路径 |

## 4. 双模式与可移植性

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 4.1 | standalone 零依赖启动 | 干净目录：`make release-standalone && ./bianque -env local`（无 MySQL/PG/Redis/Nacos/docker） | 服务起在 :8900，`GET /health` 200；日志无"连接失败"告警 |
| 4.2 | 免 CGO 交叉编译 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 make release-standalone`（再 amd64） | 两平台二进制产出且 `file` 显示 statically linked；在目标 Linux 主机（或容器模拟）可运行 |
| 4.3 | SQLite pragma 生效 | 启动后 `sqlite3 data/bianque.db "PRAGMA journal_mode;"` | 返回 `wal`；`busy_timeout` 在开库 DSN 中可见 |
| 4.4 | 双方言同一测试套件 | `go test ./repo/...`（默认 `:memory:`）+ `BQ_TEST_DSN=postgres://... go test ./repo/...`（有 PG 时） | 两方言全部通过（PG 用例 Phase① 可选跑，Phase③ 起必跑） |
| 4.5 | 可移植性规则遵循 | `grep -rn "JSONB\|jsonb\|JSON_FUNCTION\|NOW()" internal/repo/ internal/model/` | 0 条——时间比较在应用层、JSON 走 `serializer:json`（§6.0） |
| 4.6 | cluster 契约编译期在位 | `go build ./...` 含 `conf.Config.Mode=cluster` 分支 | cluster 分支可编译（即使运行时未实现），配置结构完整（§2 决策 8 yaml） |
| 4.7 | 事件单写者 | 代码评审 + `go test -race ./engine/ ./repo/` | bq_event 写仅存在于 eventbus 的 repo 订阅者一条路径 |

## 5. 性能与资源门槛

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 5.1 | 审批/环节写入吞吐 | 脚本压测：100 个并发 decide+step 转移 | ≥10 TPS（SQLite WAL 下稳定无 `database is locked`） |
| 5.2 | SSE 并发连接 | 50 个并发 `curl -N /sessions/:id/events` | 全部收到事件；无 goroutine 泄漏（`runtime.NumGoroutine` 前后对比） |
| 5.3 | 资源占用 | standalone 空载 + 单案例运行 | 空载 RSS < 150MB；单案例（5 agent 全链路）完成后无持续增长 |
| 5.4 | LLM 成本可见 | 单案例事件流 | 每次 LLM 调用有 usage 记录（tokens 进 obsx/日志），可算出单案例成本 |

> **〔批次四百六十三 实测留档〕** §5.3 的两个口径此前**无法盖章**（e2e 只在开发机
> macOS 上跑 ⇒ 验不到「Linux 上的二进制 + 运行时」）。现补上容器化 Linux 跑法
> （`scripts/e2e-linux-container.sh`，linux/arm64 容器内跑全量 e2e）并把 RSS
> 探针升级为**门禁**（e2e 尾部判定，阈值按实测分布定）：
>
> | 跑法 | 空载 RSS | 单案例(5 agent)后 | 增量 | 判定 |
> |---|---|---|---|---|
> | linux/arm64 容器 | 94112 KB（**91.9 MB**） | 102012 KB（99.6 MB） | **+7.7 MB** | ✅ < 150MB 且增量 < 50MB |
> | macOS 宿主（dev 路径回归验） | 91008 KB（**88.9 MB**） | 86656 KB（84.6 MB） | **−4.2 MB**（GC 释放后反而降） | ✅ 同上 |
>
> ⇒ **两口径达标**：空载余量 ~40%；单案例后无持续增长。

## 6. 可观测与审计

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 6.1 | 状态转移全留痕 | 任选 1 案例跑完，`SELECT type,COUNT(*) FROM bq_event GROUP BY type` | 每个状态转移都有对应事件；无"静默转移" |
| 6.2 | 意图可观测 | `SELECT payload FROM bq_event WHERE type='intent_routed'` | 含 route/confidence/reason 三字段（router Decision 落地） |
| 6.3 | trace 贯穿 | 抽取一条 session 的全部日志/事件 | `trace_id` 从 API 入口贯穿到 LLM 调用（obsx） |
| 6.4 | 事件 append-only | `grep -rn "Updates\|Save" internal/repo/event_repo.go` | 0 条 UPDATE 路径（只 INSERT） |
| 6.5 | 审批全生命周期可回放 | 任选 1 审批单，仅凭 bq_event 还原时间线 | pending→decided/expired 每步有时间戳与操作者 |
| 6.6 | LLM 用量可核算 | `SELECT prompt_tokens,completion_tokens,llm_calls,cost_usd FROM bq_session` | 有 LLM 调用的会话三列 >0；llm_calls 与 `type='llm_usage'` 事件数一致（e2e A26 钉住） |
| 6.7 | 用量明细可回放 | `SELECT payload FROM bq_event WHERE type='llm_usage'` | 含 agent/model/iteration/prompt/completion/cached/reasoning tokens/duration_ms/finish_reason |
| 6.8 | 思维过程可还原 | 控制台时间线切"思维流/树形"视图 | reasoning 带 `iteration` 轮次；树形按 parent_step_id 嵌套渲染无孤儿丢失 |
| 6.9 | 处置验证步骤级 | A16 真执行后查 post-verify 环节报告 | 步骤级 verdict（verified/failed/missing 明细）+ 执行前后 ask-ops 快照证据条目 |

## 7. 文档与交付物

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 7.1 | README 快速上手 | 新人视角走一遍：clone→`make release-standalone`→run→发一个案例 | 10 分钟内从零到出报告，无需问人 |
| 7.2 | 计划同步 | Phase① 计划与实现比对 | 偏差已回写计划（版本号 +1 并列变更行），无"文档说 A 代码是 B" |
| 7.3 | 配置样例完整 | `etc/config-local.yaml` 注释逐项可照抄 | 每个配置项有注释与默认值说明 |
| 7.4 | CHANGELOG | `CHANGELOG.md` 有 Phase① 条目 | 按 Keep-a-Changelog 格式，含行为变更说明 |
| 7.5 | API 契约 | §4.4 七个端点逐一 curl 冒烟 | 响应均为 `{code,data,message,trace_id}`；错误码表写入 README |
| 7.6 | 旧版对照说明 | docs/ 有一节"相对 kyaiops-agents 的差异" | 至少覆盖：治理闸门等价性、A1-A8 对应关系、已知未平移项 |

## 8. 发布纪律

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 8.1 | 私有模块拉取 | CI/干净机器 `GONOSUMCHECK=git.enjoye.top/* go mod tidy && go build` | 无 checksum 错误（**禁 force-push 已发布 tag**——agentkit v0.1.0 教训） |
| 8.2 | 二进制交付 | release 目录含 `bianque-linux-{arm64,amd64}.tar.gz`（二进制+etc 样例+README） | 解压即用，`sha256sum` 清单随包 |
| 8.3 | 版本可追溯 | `bianque -version` | 输出 git tag/commit + 构建时间（ldflags 注入） |
| 8.4 | 回退预案 | 文档写明：standalone 回退=换回上一版二进制+保留 data/ 目录；数据兼容性说明 | data/ schema 变更时有迁移说明（AutoMigrate 只增不改则天然兼容） |

## 9. Phase 交接（gate 未过项的去向）

- 未达 DoD 的项**逐条登记**到 Phase① 计划 §10 对应 Phase 的清单（计划已归档 git 历史）（含原因与影响面），不允许静默丢弃。
- 范围外新需求一律进 Phase②/③ 清单（R6 防蔓延条款）。
- 交接评审：对照本清单逐项过一遍，形成签核记录（本文档勾选 + 日期即记录）。

---

## 附：一键检查

```bash
make check   # = gofmt + go vet + golangci-lint + go test -race + 覆盖率阈值门禁（cover-gate，internal ≥58%）
make e2e     # §1 用例集自动验收（A1/A5/A12/A13/A16/A18-A24，见上表）
make web-test    # 前端单测（vitest）
make release-standalone   # §4.2 双平台交叉编译 + sha256 清单
```

`make check && make e2e` 全绿 = 具备宣告 Phase ① 完成的最低条件；再逐项人工过 §3/§4/§7 的非自动化项。
