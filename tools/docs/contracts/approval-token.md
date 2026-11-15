# 契约：审批执行凭据（approval exec token）

- 状态：批次九十四生效；批次五百七十一升 **tokenx v2 载荷形态**
- 签发方：扁鹊主仓 `internal/service/approval/approval_exec_token.go`（人批准后、派发执行前现签）
- 校验方：`tools/servers/askops/approved.go`（run_approved_command/_s 工具）
- 实现单源：`internal/approvaltoken`（2026-10-03 起两端共用同一个包；密码学内核
  为 `github.com/yi-nology/gopkg/tokenx`，批次五百七十一收编）。本文件记录**线上
  形态**，口径漂移由双侧测试嵌入的同一组 golden vector 钉死（`approvaltoken/
  approvaltoken_test.go` 与 `internal/service/approval/approval_exec_token_test.go`）。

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

`payloadJSON` = claims map（**键字典序**，tokenx v2；批次五百七十一前的
struct 字段序形态 `expires_at` 已随收编下线——凭据短时效现签现用，无跨版本
存量面）：

| 键 | 类型 | 语义 |
|---|---|---|
| `approval_id` | string | 审批单 id（bq_approval.approval_id，appr-<case>-<rand>） |
| `case_id` | string | 关联 case（审计回联） |
| `cmd_hash` | string | 命令集规范化哈希（见 §3） |
| `exp` | string | unix 秒（**字符串**；tokenx 保留键，由 Sign 按 TTL 写入）；`now > exp` 拒 |
| `host` | string | 目标主机（与工具入参 host 精确相等） |
| `nonce` | string | 一次性随机串（crypto/rand hex；空 nonce 拒） |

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
2. **exp**：短时效（缺省 10 分钟），过期拒。
3. **nonce**：工具侧进程内一次性消费（LRU 上界 4096），同进程重放拒。

## 5. golden vector（双侧测试同源）

```
secret    = "bq-golden-secret"
commands  = ["systemctl restart nginx"]
cmd_hash  = af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae
approval_id = "appr-case7-a1b2"
payload   = {"approval_id":"appr-case7-a1b2","case_id":"case7","cmd_hash":"af72e7d42dc52c5e6f1871d2a03807f14cf40683321425bf1388c7d8952928ae","exp":"4102444800","host":"web-1","nonce":"golden-nonce-1"}
token     = eyJhcHByb3ZhbF9pZCI6ImFwcHItY2FzZTctYTFiMiIsImNhc2VfaWQiOiJjYXNlNyIsImNtZF9oYXNoIjoiYWY3MmU3ZDQyZGM1MmM1ZTZmMTg3MWQyYTAzODA3ZjE0Y2Y0MDY4MzMyMTQyNWJmMTM4OGM3ZDg5NTI5MjhhZSIsImV4cCI6IjQxMDI0NDQ4MDAiLCJob3N0Ijoid2ViLTEiLCJub25jZSI6ImdvbGRlbi1ub25jZS0xIn0.VQ2wVOwLdnxLbrZhC_AxlCBCWh51YUsSJ31-ynFGoHM
```

## 6. 与只读面的关系

`run_readonly_command`（静态白名单、免审批）负责诊断采集；本凭据通道负责
**变更执行**——不设白名单（人已批准原文），但恒拒灾难正则（rm -rf /、mkfs、
裸设备 dd/wipefs/blkdiscard、fork 炸弹、chmod -R 777 /）：这类命令破坏机器
本身，不属于「人可以批准的变更」。
