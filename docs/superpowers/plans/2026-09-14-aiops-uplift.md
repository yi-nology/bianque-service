# 巡检分析器层与告警驱动面 实施计划

> **For agentic workers:** 按 superpowers:executing-plans 逐 Task 实施。设计依据 `docs/superpowers/specs/2026-09-14-aiops-uplift-design.md`（拍板建议已获用户确认「全部都做」）。

**Goal:** 落地 A1-A7 七项改进（P1 分析器层+告警入口、P2 脱敏回填+输出预算、P3 集成平面/发布验证/K8s 捷径）。

**Architecture:** A1 检查器在 bianque-tools 新增 sysprobe server（upgradeassessor 同构：cmdEntry 表 + checkHost/is_local 分流 + result 信封），bianque patrolFlow 加 analyzerFirst 路径（Runner 新增 InvokeTool 直调入口复用超时/审计装饰器）；A2 走 IDL 新域 alert.thrift + AlertSvc（fingerprint 幂等 + 风暴合并窗口 + token 鉴权）→ SessionSvc.Create 零旁路；A3 agentkit logredact 增 Masker（本地 replace，v0.9.8 待用户推送）；A4 runner WithOutputBudget 装饰器；A5/A7 bianque-tools 增 datasources server + k8s-pack；A6 新 entry=healthcheck 复用 A1 采集管道。

## Global Constraints

- **全程不做 git commit**（工作树有批次十七/四模式/输入标准化未提交改动，用户统一提交）。
- e2e 必须 `BQ_E2E_PORT=8933`；e2e 编号续接 A48，本批用 **A49-A58**。
- seed（`internal/agents/seed/`）与 `experts/` 双份同步；中文写入后 grep U+FFFD 自检。
- bianque-tools 是本地 replace（`../lacus/bianque-tools`），其 dist 二进制重编译后方可在 e2e 生效（etc config 指向 dist）。
- agentkit Masker 走本地 replace（`../lacus/agentkit`），**收尾必须提醒用户**推送 v0.9.8 后撤 replace。
- A1 不变量：sysprobe 只读、命令模板化白名单；findings 全空=零 LLM；包未声明 analyzers/池无 sysprobe → 回落存量全量路径。

---

### Task 1 (A1-tools): bianque-tools sysprobe server

- Create `servers/sysprobe/sysprobe.go` + `sysprobe_test.go`：10 组检查器（cpu/memory/disk/inode/diskio/proc/net/service/cert/security），每组 2-6 条模板命令 + judge 判定（阈值/正则）→ Finding{analyzer_id,severity(L1-L4),title,evidence,suggestion}；工具 `list_analyzers()` / `run_analyzers(analyzers?, groups?, host?)`；`BQ_SYSPROBE_MOCK=1` 返回固化 fixture（memory 组 1 条 L2，其余空）。
- Modify `catalog/catalog.go` 登记 Spec（Name: sysprobe）+ manifest/selfcheck 自动消费（组合根唯一，无需他处同步）。
- [ ] `go test ./servers/sysprobe/ ./catalog/ ./manifest/` 绿 + `make build`（dist 达尔文臂）通过。

### Task 2 (A1-bianque): pack analyzers + patrolFlow analyzerFirst

- Modify `internal/agents/packs.go`：PackProvides 加 `Analyzers []string`（组名单）；加载 `pack根/analyzers.yaml`（域 slug → 组名单）进 PackMeta（校验：slug 已注册、组非空去重）。
- Create `internal/agents/seed/os-basics/analyzers.yaml`（4 域映射）+ 同步 `experts/os-basics/`；os-basics/pack.yaml provides 加 analyzers。
- Modify `internal/engine/runner/runner.go`：导出 `InvokeTool(ctx, req, server, tool, argsJSON)`——按 server 白名单从池取单个工具，复用 timeout/audit 装饰链直调（不建 agent）。
- Modify `internal/engine/scheduler/flows.go` patrolFlow：裁剪域有检查器映射且池可用 → analyzerFirst（一次 run_analyzers → 空=直出无异常报告零 LLM；非空=仅对有 findings 的域 fanout 解释子步，instruction 注入 findings JSON+禁新增 finding 约束）；否则回落存量路径（逐字节现状）。
- Modify `main.go` 装配（池已存在，无需新 Dep；确认 InvokeTool 走 Runner 即可）。
- [ ] 单测：flows 回落/空/非空三分支；[ ] `go test ./internal/agents/ ./internal/engine/...` 绿。

### Task 3 (A2): 告警 webhook 入口

- Create `idl/alert.thrift`（WebhookReq/Resp）；`make idl-gen`（注意 register.go 追加式坑，生成后核对路由注册）。
- Modify `internal/model/models.go`（BqAlert：fingerprint+starts_at 唯一锚、状态机、notified_at 预留）+ AutoMigrate。
- Create `internal/service/alert_svc.go`：token 鉴权（conf `alert.webhook_token`，未配置=端点整体 403）、fingerprint 幂等（活跃会话复用）、合并窗口（`alert.merge_window` 缺省 5m / `merge_max` 10）、severity→entry 映射（critical→incident，其余→ask-ops 分诊）、logredact 落库前脱敏、EventAlertReceived 发布。
- Modify `biz/handler/bianque/`（新 handler 薄层）、`internal/conf/config.go`（Alert 段+校验）、eventbus 常量。
- Modify 前端：`types/domain.ts` EVENT_TYPES + timeline notice 卡「来源告警」。
- [ ] 单测：幂等/窗口/鉴权三分支；[ ] 契约测试绿。

### Task 4 (A3): logredact Masker（agentkit）

- Modify `~/my_project/lacus/agentkit/logredact/`：新增 `Masker`（Mask/Restore，令牌 `«T1»`，低敏感词表外置、高敏感走原 Redact 永不回填）+ 单测。
- Modify bianque `go.mod`：临时 replace agentkit → 本地（收尾提醒推送 v0.9.8）。
- Modify `internal/engine/runner/`：redact 装饰器（工具输出 Mask 后进 LLM，TokenMap 随步收集，step 报告文本 Restore 后落库/发布——高敏感不回填）。
- [ ] agentkit `go test ./logredact/` 绿；[ ] bianque 单测绿。

### Task 5 (A4): 输出预算

- Create `internal/engine/runner/output.go`：WithOutputBudget（超限头尾 40% 截断+落盘 `data/spills/<session>/`+提示语）；toolsFor 装配（timeout→audit→budget 顺序）；conf `tools.output_budget_bytes`（缺省 64KB，0=关）；会话清理钩子删 spill。
- [ ] 单测：不超限逐字节一致/超限截断+落盘/0=关。

### Task 6 (A5): datasources server

- Create `servers/datasources/`：YAML 声明（prometheus/alertmanager/nightingale 只读源：url+凭据引用）→ 工具 `prom_query`/`prom_alerts`/`am_alerts`/`nms_alerts`；配置路径 env `BQ_DATASOURCES_CONFIG`，缺文件=零工具注册。catalog 登记。
- [ ] 单测（httptest 假源）绿。

### Task 7 (A6): entry=healthcheck

- Modify scheduler：`healthcheck` 入口 = 全组 run_analyzers → 空=静默 succeeded（summary 标注无异常）；非空=复用 analyzerFirst 解释路径。automation 照常绑 entry=cron 触发（无新 schema——entry 已是 automation 字段，模板进 docs/examples）。
- Create `docs/examples/automation-post-release-healthcheck.md` 模板。
- [ ] e2e 覆盖。

### Task 8 (A7): k8s-pack + 挂载样例

- Create `docs/examples/k8s-pack/`（pack.yaml provides.analyzers=[k8s]、agents.yaml K8s 域、analyzers.yaml slug→k8sgpt 工具映射、README：`k8sgpt serve --mcp` 挂 mcp.servers 步骤）；`etc/config-cluster-a.yaml` 补 sysprobe server 条目 + k8sgpt 注释样例（enabled 缺省 false）。

### Task 9: e2e A49-A58 + 收尾

- A49 patrol analyzerFirst 空路径（IO 域输入→mock 空 findings→零 LLM 子步）；A50 非空路径（负载输入→memory finding→解释子步+报告引用 analyzer_id）；A51 回落（禁用 sysprobe server→存量路径）；A52 审计事件（run_analyzers readonly auto_proceed）。
- A53 webhook critical→incident 会话+confirm；A54 fingerprint 去重（deduped）；A55 风暴合并窗口；A56 未配 token=403；A57 healthcheck entry 空 findings 静默；A58 输出预算截断（或并入单元，机动）。
- [ ] `go build ./... && go vet ./... && go test ./internal/... ./biz/...` 全绿；[ ] `BQ_E2E_PORT=8933` 全量 e2e 绿（先 `lsof -i :8900` 确认用户实例无恙）；[ ] U+FFFD 自检；[ ] 汇总改动清单（三仓）交用户统一提交。

---

## 实施记录（2026-09-14，与 spec 的偏差与裁量）

1. **A1 灰度门**：`patrol.analyzer_first`（conf，默认关）。spec 原案「包声明即启用」会改变存量巡检场景语义（零 findings→无方案→无审批，A29/A32/A40-A44 依赖方案审批链）；e2e 用 `etc/config-analyzer.yaml` 专门开启，config-local 保持默认关=存量逐字节不变。
2. **analyzers.yaml 单源**：`PackProvides.Analyzers` 未加（避免与映射文件双簿记）；PackMeta 透出 `analyzers`（名册展示）。
3. **Finding 增加 `group` 字段**：bianque 侧 finding→域归属映射需要组键（spec 未定义，实现期补）。
4. **解释子步按涉事域 fanout**（spec 写单个解释步）：复用 runFanoutChild 管道与 per-domain 报告归因；单域涉事时即单步，形态等价。
5. **A51/A52 重定义**：回落由「默认关+存量全量场景」保证（无需专设 e2e），改断言审计留痕（operation_audited run_analyzers auto_proceed）与报告 analyzer_first 注记。
6. **spill 清理钩子延后**：落盘文件 0600、体积受预算上限约束，自动清理随会话生命周期治理二期做。
7. **A3 agentkit 本地 replace**：Masker 在 `~/my_project/lacus/agentkit/logredact/mask.go`（含并发安全+单测）；bianque go.mod 临时 `replace => ../lacus/agentkit`，**推送 v0.10.1+ 后必须撤除**。MaskOutput 默认关（conf `mcp.mask_output`），开启前评估真实模式命令建议质量。
8. **mock fixture 两档**：`BQ_SYSPROBE_MOCK=1`（memory 组 1 条 L2）/`=clean`（全空），healthcheck 静默分支的确定性根基；平台门控（非 Linux 全跳过）是 macOS 开发机真实采集恒零 findings 的兜底。
9. **e2e 重启隔离**：新块开头 `unset BQ_MOCK_PLAN`——A16 起导出的方案夹具会让告警/healthcheck 会话假挂审批。
