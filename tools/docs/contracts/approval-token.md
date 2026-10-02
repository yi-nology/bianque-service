# 契约：审批执行凭据（approval exec token）

- 状态：批次九十四生效
- 签发方：扁鹊主仓 `internal/service/approval_svc.go`（人批准后、派发执行前现签）
- 校验方：bianque-tools `tools/servers/askops/approved.go`（run_approved_command/_s 工具）
- 两仓无法互相 import：**本文件即单源**，口径漂移由双侧测试嵌入的同一组 golden
  vector 钉死（主仓 `approval_exec_token_test.go` / tools `approved_test.go`）。

## 1. 密钥

- HMAC-SHA256 密钥 = 主仓 conf `approval.secret`（env `BQ_APPROVAL_SECRET`）。
- 注入路径：主仓凭证 staging（同 `BQ_SSH_CONFIG_DIR` 先例）以 env
  `BQ_APPROVAL_SECRET` 注入 ask-ops MCP 子进程；密钥不进 LLM 上下文。
- 工具侧缺密钥 → **fail-closed**（所有受审变更执行拒绝）。

## 2. token 形态

```
token = b64url(payloadJSON) + "." + b64url(HMAC-SHA256(secret, b64url(payloadJSON)))
```

- `b64url` = base64.RawURLEncoding（无填充，字符集 A-Za-z0-9-_）。
- MAC 覆盖的是 **b64url 后的载荷字符串**（不是裸 JSON 字节），两端零歧义。

`payloadJSON` 字段（Go struct 字段序即 JSON 序）：

| 字段 | 类型 | 语义 |
|---|---|---|
| `approval_id` | string | 审批单 id（bq_approval.approval_id，appr-<case>-<rand>） |
| `case_id` | string | 关联 case（审计回联） |
| `cmd_hash` | string | 命令集规范化哈希（见 §3） |
| `host` | string | 目标主机（与工具入参 host 精确相等） |
| `nonce` | string | 一次性随机串（crypto/rand hex；空 nonce 拒） |
| `expires_at` | int64 | unix 秒；`expires_at <= now` 拒 |

## 3. cmd_hash 规范化口径（approve-what-you-execute）

```
cmds'  = [ strings.TrimSpace(c) for c in commands ]
digest = sha256( strings.Join(cmds', "\n") )   // hex 小写
```

- 主仓在**渲染后的最终命令列表**上计 hash（编目模板已代入参数）。
- 工具侧对入参命令重算比对——批准后改写任何一个字节即 `cmd_hash mismatch` 拒。
- `run_approved_commands` 的 hash 覆盖**全批**（部分替换整批拒）。

## 4. 一次性语义（三层）

1. **主仓核销凭据**（既有 ConsumeToken）：批准行原子 CAS，先核销后派发——
   跨进程一次性的主保证。
2. **expires_at**：短时效（缺省 10 分钟），过期拒。
3. **nonce**：工具侧进程内一次性消费（LRU 上界 4096），同进程重放拒。

## 5. golden vector（双侧测试同源）

```
secret    = "bq-golden-secret"
commands  = ["systemctl restart nginx"]
cmd_hash  = af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae
approval_id = "appr-case7-a1b2"
payload   = {"approval_id":"appr-case7-a1b2","case_id":"case7","cmd_hash":"af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae","host":"web-1","nonce":"golden-nonce-1","expires_at":4102444800}
token     = eyJhcHByb3ZhbF9pZCI6ImFwcHItY2FzZTctYTFiMiIsImNhc2VfaWQiOiJjYXNlNyIsImNtZF9oYXNoIjoiYWY3MmU3ZDQyZGM1MmM1ZTZmMTg3MWQyYTAzODA3ZjE0Y2Y0MDY4MzMyMTQyNWJmMTM4OGM3ZDg5NTI5MjhhZSIsImhvc3QiOiJ3ZWItMSIsIm5vbmNlIjoiZ29sZGVuLW5vbmNlLTEiLCJleHBpcmVzX2F0Ijo0MTAyNDQ0ODAwfQ.vOUfaIIuFTCzI7ZUUl8XJ9ASRXsw-InOC1dqp3xj-50
```

## 6. 与只读面的关系

`run_readonly_command`（静态白名单、免审批）负责诊断采集；本凭据通道负责
**变更执行**——不设白名单（人已批准原文），但恒拒灾难正则（rm -rf /、mkfs、
裸设备 dd/wipefs/blkdiscard、fork 炸弹、chmod -R 777 /）：这类命令破坏机器
本身，不属于「人可以批准的变更」。
