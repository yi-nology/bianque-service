# 批次九十 · 遥测查询面补齐（datasources 三源→五源）实施计划

> **执行方式**：superpowers:executing-plans 内联执行（单批次、单会话）。
> 步骤用 checkbox（`- [ ]`）跟踪。

**Goal**: datasources MCP server 从 Prometheus/Alertmanager/夜莺 三源扩成五源（+Loki/Elasticsearch），
新增 loki_query_range / loki_labels / es_search 三个只读工具，凭证渲染与 e2e 同步成对面收口。

**Architecture**: 沿既有形态——声明 YAML（BQ_DATASOURCES_CONFIG）+ GET-only 只读透传 +
凭证 def（internal/credentials/defs/datasources.yaml）↔ 渲染器（render_datasources.go）成对；
工具面单源 tools/catalog（manifest 黄金表 3→6）。ES 走 URI search（GET 无 body），不破
「全部工具只读 GET」治理铁律。

**Tech Stack**: Go 1.x + mark3labs/mcp-go + serverkit；e2e bash 套件（假上游 python3 惯例）。

**Spec**: docs/PHASE4_PLAN.md 批次九十；差距报告 docs/OPEN_SOURCE_GAP_20261002.md G1a。

## Global Constraints

- 一切 go build/test 带 `CGO_ENABLED=0`。
- e2e 改后必 `bash -n` + 全量跑；安全端口 8933/8939/8943+；shell 变量一律 `${VAR}`。
- 提交 `git add <具体路径>` 禁 `-A`；工作树有并行会话未提交改动，只 add 本批文件。
- 技能内容资产：hub 仓（~/my_project/bianque-hub）→ seed-sync --apply → pack-lint。

---

### Task 1: 渲染器+凭证 def 成对扩源

**Files**:
- Modify: `internal/credentials/render_datasources.go`（Loki/Elastic 两源；空检查改五源遍历）
- Modify: `internal/credentials/defs/datasources.yaml`（+loki_url/loki_token/es_url/es_token）
- Test: `internal/credentials/render_datasources_test.go`（loki/es 段渲染+token 省略+全空拒绝）

- [x] 渲染器加源：`Loki *source \`yaml:"loki,omitempty"\``、`Elastic *source \`yaml:"elastic,omitempty"\``；
  `loki_url`→Token 取 `loki_token`，`es_url`→Token 取 `es_token`；空检查改为对 5 源切片判 nil
- [x] def yaml 加 4 字段（string/secret 成对，可选项），头注释三类→五类
- [x] 测试：`TestRenderLokiElastic`（两段出现+token 行在）、`TestRenderPartialOmit`（只填 loki_url
  无 token → token 行省略）、既有全空拒绝不动
- [x] `CGO_ENABLED=0 go test ./internal/credentials/ -run Datasources -v` 过

### Task 2: server 三工具 + manifest 黄金表

**Files**:
- Modify: `tools/servers/datasources/datasources.go`（config 两源、Register 3 工具、3 handler、
  `ConfiguredSources()` 导出给自检）
- Modify: `tools/catalog/catalog.go`（Description 三→五源；datasources 加 SelfChecks
  `datasources_configured`，detail-only ok 恒 true，仿 kb_api_key_set）
- Modify: `tools/manifest/manifest_test.go:56` 黄金 `3` → `6`
- Test: `tools/servers/datasources/datasources_test.go`（+4 用例）

- [x] `loki_query_range`：query 必填、limit 缺省 100、since 缺省 1h（time.ParseDuration，非法回退 1h）；
  path=`/loki/api/v1/query_range?query=…&limit=N&start=<ns>&end=<ns>`
- [x] `loki_labels`：`/loki/api/v1/labels`
- [x] `es_search`：q 必填、index 缺省 `_all`（trim `/`，剔 `..`）、size 1..100 缺省 50、sort 可选；
  path=`/{index}/_search?q=…&size=N[&sort=…]`——GET URI search，无 body
- [x] Register 注释「工具数恒 3」→「恒 6」；包注释三源→五源
- [x] 测试：Loki 路径+token 头+start/end 差≈1h；labels 路径；ES path+sort 转义；`..` 消毒；
  未配置报「未配置」信封复用既有形态
- [x] `CGO_ENABLED=0 go test ./tools/... -count=1` 过（含 manifest 黄金）

### Task 3: hub 技能 + seed-sync

**Files**:
- Create: `~/my_project/bianque-hub/packs/obs-ops/skills/loki-triage/SKILL.md`（仿 prometheus-triage）
- Modify: hub `packs/obs-obs/pack.yaml`（技能清单+版本号 bump，先读现文件定格式）
- Modify: 本仓 `internal/agents/seed/obs-ops/`（seed-sync --apply 产物，定点 add）

- [x] 读 hub prometheus-triage 与 pack.yaml 现格式 → 仿写 loki-triage（LogQL 语义/query_range/
  labels/采样纪律）
- [x] hub 仓定点提交（内容仓 main 不受限）
- [x] `go run ./cmd/bq-markettool seed-sync --hub ~/my_project/bianque-hub --apply` →
  `make pack-lint` → `CGO_ENABLED=0 go build ./...`

### Task 4: e2e A86 段

**Files**:
- Modify: `scripts/e2e-acceptance.sh`（A65 后插 A86；假上游 127.0.0.1:18944 按路径分流 Loki/ES JSON）

- [x] A86：假上游起→`e2e-ds5` 凭证（prometheus_url+loki_url+loki_token+es_url）→渲染文件 grep
  `loki:`/`elastic:`→stdio MCP 顺序调 loki_query_range/loki_labels/es_search→三断言
  （streams「oom kill detected」/labels「host」/es「OOMKill」）→kill 假上游
- [x] `bash -n scripts/e2e-acceptance.sh`

### Task 5: 全套验证 + 提交

- [x] `CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go test ./internal/credentials/... ./tools/... -count=1`
- [x] `make architecture-check`
- [x] 全量 e2e（BQ_E2E_PORT=8939 起跑前 lsof 查占用；非 TTY 安静模式）
- [x] 定点提交主仓（render/defs/server/catalog/manifest/e2e/seed/docs）+ hub 仓各一笔
