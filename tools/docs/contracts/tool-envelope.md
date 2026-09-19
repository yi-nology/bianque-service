# 契约：工具出参信封（Tool Envelope）

权威源：`result/result.go`。消费端：bianque `internal/engine/executors`（`shell_execute` 内层硬解析）、`internal/engine/protocol`（MCP `content[0].text` 剥离）。构造端：各 bianque 生态工具。

任何改动必须先改本文档与 `result_test.go` 的逐字节 golden，再动代码，并重跑消费方对拍。

## 传输层

工具经 MCP stdio 返回；正文在标准 MCP 信封 `{"content":[{"type":"text","text":"<本契约的 JSON 文本>"}]}` 的 `text` 字段内。序列化规则：`ensure_ascii=False` 等价（原样 UTF-8，不转义 `<>&`，Go 侧 `SetEscapeHTML(false)`）；顶层键序 = 下述 struct 字段序。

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
