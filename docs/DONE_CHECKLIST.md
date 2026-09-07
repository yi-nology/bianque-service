# bianque 完成度检查清单（Done Checklist）

> 版本 v1.0（2026-09-07）｜对应计划：`PHASE1_PLAN.md` v1.3（standalone SQLite / cluster PostgreSQL 双模式）
> **用法**：每个 Phase 宣告完成前逐项勾选；**任何一项不通过即不完成**（gate，非 best effort）。
> 每项都给出**可执行的检查方法与通过标准**——不许"看起来没问题"，只认命令输出。
> 勾选记录直接写在本文档（`[ ]`→`[x]` + 日期 + 备注），随代码一起提交。

---

## 1. 功能验收（Phase ①）

对应 `PHASE1_PLAN.md` §8 的 A1-A8 端到端用例，全部通过 `scripts/e2e-acceptance.sh` 自动执行：

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 1.1 | A1 只读分诊 | `make e2e`（用例 A1） | session `succeeded`；聚合报告 evidence 含真实 snippet（≤200 字符且含数据点）；`GET /cases/:id/report` 为 Markdown、无原始 JSON dump |
| 1.2 | A2 审批完整链路 | `make e2e`（A2） | `decision=pending_approval` → 审批单落库 → decide approved → dry-run 逐步骤事件 → verify → `succeeded` |
| 1.3 | A3 驳回修订 | `make e2e`（A3） | 相同 `plan_hash` 重提被拒（409/明确错误码） |
| 1.4 | A4 审批超时 | `make e2e`（A4，短超时配置） | status=`expired`；session `timed_out`；事件含"未批"；**无任何执行事件** |
| 1.5 | A5 越权负例 | `make e2e`（A5） | `dispatch_denied` 事件落库；不转述不降级；回复如实 |
| 1.6 | A6 安全检测路由 | `make e2e`（A6） | 走 security skill 流程；事件中**无 manage_\* 工具调用** |
| 1.7 | A7 协议违规拦截 | `make test-e2e-mock`（A7） | `report_violation` 事件 + 拦截消息（对齐 kyaiops-filter.js 语义） |
| 1.8 | A8 兜底链 | `make e2e`（A8，停 ask-ops 进程） | 重试 1 次 → `confidence=low` + 失败标注 → 聚合不阻塞、不编造 |
| 1.9 | 治理硬断言（编译期拓扑） | `go test ./engine/dispatch/ -run TestGovernance -v` | 「scheduler→heal-execute 必拒」「change-control→heal-execute 必许」两条断言绿 |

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
| 4.2 | 免 CGO 交叉编译 | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 make release-standalone`（再 amd64） | 两平台二进制产出且 `file` 显示 statically linked；在麒麟目标机（或容器模拟）可运行 |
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

## 6. 可观测与审计

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 6.1 | 状态转移全留痕 | 任选 1 案例跑完，`SELECT type,COUNT(*) FROM bq_event GROUP BY type` | 每个状态转移都有对应事件；无"静默转移" |
| 6.2 | 意图可观测 | `SELECT payload FROM bq_event WHERE type='intent_routed'` | 含 route/confidence/reason 三字段（router Decision 落地） |
| 6.3 | trace 贯穿 | 抽取一条 session 的全部日志/事件 | `trace_id` 从 API 入口贯穿到 LLM 调用（obsx） |
| 6.4 | 事件 append-only | `grep -rn "Updates\|Save" internal/repo/event_repo.go` | 0 条 UPDATE 路径（只 INSERT） |
| 6.5 | 审批全生命周期可回放 | 任选 1 审批单，仅凭 bq_event 还原时间线 | pending→decided/expired 每步有时间戳与操作者 |

## 7. 文档与交付物

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 7.1 | README 快速上手 | 新人视角走一遍：clone→`make release-standalone`→run→发一个案例 | 10 分钟内从零到出报告，无需问人 |
| 7.2 | 计划同步 | `PHASE1_PLAN.md` 与实现比对 | 偏差已回写计划（版本号 +1 并列变更行），无"文档说 A 代码是 B" |
| 7.3 | 配置样例完整 | `etc/config-local.yaml` 注释逐项可照抄 | 每个配置项有注释与默认值说明 |
| 7.4 | CHANGELOG | `CHANGELOG.md` 有 Phase① 条目 | 按 Keep-a-Changelog 格式，含行为变更说明 |
| 7.5 | API 契约 | §4.4 七个端点逐一 curl 冒烟 | 响应均为 `{code,data,message,trace_id}`；错误码表写入 README 或 docs/api.md |
| 7.6 | 旧版对照说明 | docs/ 有一节"相对 kyaiops-agents 的差异" | 至少覆盖：治理闸门等价性、A1-A8 对应关系、已知未平移项 |

## 8. 发布纪律

| # | 检查项 | 检查方法 | 通过标准 |
|---|---|---|---|
| 8.1 | 私有模块拉取 | CI/干净机器 `GONOSUMCHECK=git.enjoye.top/* go mod tidy && go build` | 无 checksum 错误（**禁 force-push 已发布 tag**——agentkit v0.1.0 教训） |
| 8.2 | 二进制交付 | release 目录含 `bianque-linux-{arm64,amd64}.tar.gz`（二进制+etc 样例+README） | 解压即用，`sha256sum` 清单随包 |
| 8.3 | 版本可追溯 | `bianque -version` | 输出 git tag/commit + 构建时间（ldflags 注入） |
| 8.4 | 回退预案 | 文档写明：standalone 回退=换回上一版二进制+保留 data/ 目录；数据兼容性说明 | data/ schema 变更时有迁移说明（AutoMigrate 只增不改则天然兼容） |

## 9. Phase 交接（gate 未过项的去向）

- 未达 DoD 的项**逐条登记**到 `docs/PHASE1_PLAN.md` §10 对应 Phase 的清单（含原因与影响面），不允许静默丢弃。
- 范围外新需求一律进 Phase②/③ 清单（R6 防蔓延条款）。
- 交接评审：对照本清单逐项过一遍，形成签核记录（本文档勾选 + 日期即记录）。

---

## 附：一键检查

```bash
make check   # = gofmt -l . && go vet ./... && go test ./... -race && go test ./... -cover
make e2e     # §1 A1-A8 自动验收（含 A4 短超时、A8 故障注入）
make release-standalone   # §4.2 双平台交叉编译 + sha256 清单
```

`make check && make e2e` 全绿 = 具备宣告 Phase ① 完成的最低条件；再逐项人工过 §3/§4/§7 的非自动化项。
