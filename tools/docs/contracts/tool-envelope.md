# 契约：工具出参信封（Tool Envelope）

权威源：`result/result.go`。消费端：bianque `internal/engine/executors`（`shell_execute` 内层硬解析）、`internal/engine/protocol`（MCP 双通道剥离，`structuredContent` 优先）。构造端：各 bianque 生态工具。

任何改动必须先改本文档与 `result_test.go` 的逐字节 golden，再动代码，并重跑消费方对拍。

## 传输层

工具经 MCP stdio 返回；正文按 MCP 2025-06-18 规范**双通道同字节双写**：

- `structuredContent`：程序化消费主通道（规范为此新增；bianque 侧 `protocol.PayloadCandidates` 优先读取）。
- `content[0].text`：向后兼容镜像——LLM 观测与既有消费方继续走此通道，形态不变。

两通道出自**同一次** `result.Marshal`（`serverkit.StructuredRawResult` 经 `RawStructuredContent` 直通，保证逐字节一致）；程序化判定以 `structuredContent` 为准，text 镜像仅为兼容。序列化规则：`ensure_ascii=False` 等价（原样 UTF-8，不转义 `<>&`，Go 侧 `SetEscapeHTML(false)`）；顶层键序 = 下述 struct 字段序。

### outputSchema 声明（platform 消费工具）

声明了 `outputSchema` 的工具，服务端 MUST 保证 `structuredContent` 符合 schema（schema 常量单源 `serverkit`，各 server 包内 conformance 测试以真实 payload 序列化产物对拍）；客户端 SHOULD 校验。现状（批次一百零八两件 + 一百一十扩张五件 + 凭证认证探活一件）：

- `shell_execute`（terminalx）→ `SchemaShellExec`（anyOf 三形态）。
- `probe_host`（askops）→ `SchemaProbeHost`（四分支同键面 local/reachable/reason/host）。
- `probe_credential`（askops）→ `SchemaProbeCredential`（staged/authenticated 恒在，host/reason 仅在有值时发）。
- `run_readonly_command` / `run_readonly_commands`（askops）→ `SchemaRunReadonly` / `SchemaRunReadonlyBatch`（裸载荷 ∪ 裸错误 dict）。
- `run_approved_command` / `run_approved_commands`（askops）→ `SchemaRunApproved` / `SchemaRunApprovedBatch`（多恒在 approval_id）。
- `terminal_session`（terminalx）→ `SchemaTerminalSession`（_ok/_err 信封，data 按 action 三形态 anyOf）。
- `decide`（decisionx）→ `SchemaDecide`（成功面 {model?, answers, usage, min_confidence?, uncertain?} ∪ 裸错误 dict；answers 题名是动态键，题内字段受约束）。
  - `uncertain` 的判读口径（勿当装饰字段）：列的是**有效置信度低于门槛**的题——choice/score 取 API 的 `confidence`，noul 取 `|2p−1|`。置信度衡量分布集中度，**不保证结论正确**；低置信=分布没收敛，消费方应视为「未决」而非「低分答案」。
  - 决策模型（System One 协议：Jev 托管 / Laya 自托管）**不生成文本**，故 `usage.output_tokens` 恒为 0，判读时勿把它当「没干活」。

### 两个探活面的分工（别互相顶替）

`probe_host` 与 `probe_credential` 都叫「探活」，语义**不同**，换用前先看清问的是哪个问题：

| 工具 | 回答的问题 | 代价 | 用途 |
|---|---|---|---|
| `probe_host` | 这台机器**端口通**吗（+ 跳板链路通） | 只做 TCP（跳板走 direct-tcpip/子进程） | 数据工具每次调用前的预检快路径 |
| `probe_credential` | 平台注入的**这把凭证能登上去**吗 | 完成一次 SSH 认证握手（publickey→password 回退），不执行任何远端命令 | 凭证平面的「测试」按钮 |

`probe_credential` 的 `staged` 键表示连接参数是否取自平台注入的 staging（`BQ_SSH_CONFIG_DIR`）——**不回落 `~/.ssh/config`**：回落会拿运维自己 `~/.ssh/config` 里的另一把密钥去认证，既可能让坏凭证照样报 ok，也可能给别的凭证误报 ok。`staged=false` = 凭证未启用/未注入本服务（**不是**凭证坏了）；`staged=true, authenticated=false` = 凭证被拒（认证失败）。

其余工具暂只双写 `structuredContent`、不声明 schema（合法；声明面按消费需要渐进扩张——schema 必须逐工具对拍载荷后加，防声明与实现脱节。盘点结论：inventory/datasources/sysprobe/kbx/a2ax 为动态键或上游透传、securityx 为独立子信封、terminalx 文件/包/网络/系统管理器为 action 分派异构载荷，均暂不声明）。

### 声明单源与客户端校验（批次一百一十一）

声明单源=`serverkit` 注册表（`registry.go`，`(server, tool) → outputSchema`）：server 侧 `Registrar.Add` 自动挂接（手设不一致=注册即 panic），bianque 消费侧 `protocol.ValidateStructured` 据同表做客户端 SHOULD 校验——同 Go 模块编译进双方，声明与消费不可能漂移。**不透传 tools/list 线上 schema**：mcp-go `ToolArgumentsSchema` 类型化反序列化丢 `anyOf`（有损），线上通道不可用作 schema 通道。校验失败=服务端漂移信号：`bianque_tool_schema_violations_total{server,tool}` 计数 + 执行通道 `schema_violation` warn 事件，不阻断主流程（text 镜像谓词兜底仍成立）。

### 落地范围与禁用形态（批次一百零九起）

`tools/` 全部 server（askops/terminalx/scriptx/securityx/kbx/datasources/sysprobe/upgradeassessor/a2ax）与 bianque `internal/mcpserver` 的**全部**工具返回点已收口 `serverkit.Structured`（载荷直出）或 `serverkit.StructuredRawResult`（预序列化直通）。直接构造 `mcp.NewToolResultText` 属禁用形态——新代码一律走 serverkit 双写入口；评审与自查锚点即全仓 grep `NewToolResultText`（仅本契约文档与 serverkit 实现应命中）。`isError=true` 的传输层错误（`NewToolResultError`）不受此约束（协议错误无业务载荷）。

## 三形态（terminal 系定义）

```
_ok:      {"success":true,  "data":{...}}
_err:     {"success":false, "error":{"code":"...","message":"...","suggestion":"..."}}
_confirm: {"success":false, "data":{"status":"confirmation_required","token":"...","risk":"...","description":"..."}}
```

- `suggestion` 为空串时**键必须保留**（Python `json.dumps` 恒输出该键）。
- `_confirm` 的 `data.status` 恒为 `"confirmation_required"`；`risk` ∈ `low|medium|high`；令牌 32 位小写 hex、TTL 300s、一次性（验证即消费，无论成败）、绑定 tool/action/host。
- `exit_code` 等整数字段必须输出整数形态（`0`，不得 `0.0`）。

## 错误码全集（terminal 系；新码须先入册）

`BLACKLISTED` `INVALID_TOKEN` `HOST_UNREACHABLE` `SSH_ERROR` `SESSION_NOT_FOUND` `INVALID_PARAMS` `NOT_SUPPORTED` `SUDO_PASSWORD_REQUIRED` `EXECUTION_TIMEOUT` `SESSION_EXPIRED` `AUTH_FAILED` `BACKUP_FAILED`

关键语义钉点：

- `rm -rf /` 类黑名单命令 → `error.code=BLACKLISTED`（bianque smoke 硬断言）。
- `shell_execute` 成功时 `data` 必含 `stdout`/`stderr`/`exit_code` 三键（bianque `realrun.go` 逐键解析；`exit_code!=0` 不是错误，仍 `success:true`）。
- security-assistant 系工具用自有信封（`{"success","message","data"}` / `{"success","message","error"}` / `{"success","message","data":{}}`，无 code 字段）——属独立子契约，改动同受本流程约束。

## 已记录偏差（行为等价，非逐字）

- Go 对 U+2028/U+2029 恒转义（encoding/json 标准行为），Python 原样输出。
- 无效 UTF-8 字节：Python 逐非法子序列一个 U+FFFD，Go `ToValidUTF8` 逐 run 一个。
