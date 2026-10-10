# SIEM 对接说明（批次二百七十三，企业级 P0）

> 2026-10-10。审计外发配置与语义见 docs/superpowers/specs/2026-10-10-enterprise-p0-design.md
> §① 与 conf `audit.forward` 段；本档是 **SIEM 侧**的对接契约（字段名即契约，CEF 映射
> 不进代码——各家 SIEM 解析器形态各异，映射留给消费侧配置层）。

## 1. 通道形态

| 通道 | 配置键 | 形态 |
|---|---|---|
| webhook | `audit.forward.webhook_url`（env BQ_AUDIT_WEBHOOK_URL） | JSON 批 POST，`{"events":[…]}`；配 `webhook_secret` 时带 HMAC 签名头 |
| syslog | `audit.forward.syslog_addr`（env BQ_AUDIT_SYSLOG_ADDR） | RFC5424，PRI `<86>`（facility 10 security/authorization × severity 6 info），MSG=同构 JSON，每事件一条 |

投递语义 **at-least-once**：游标（`bq_setting.audit.forward.cursor`）只在全 sink 成功后推进，
失败下轮重发——SIEM 侧按 `id` 去重（载荷带链哈希，重复项可自证同一事件）。

## 2. Webhook 载荷与验签

```json
{
  "events": [
    {
      "id": 9, "ts": "2026-10-10T08:09:28.76306Z",
      "actor": "admin", "role": "", "action": "team.create",
      "resource_type": "team", "resource_id": "smoke-269", "ip": "",
      "detail": "{\"name\":\"发版冒烟探针\"}",
      "prev_hash": "0000…0000", "hash": "29b1…1664"
    }
  ]
}
```

验签（`X-Bianque-Signature: sha256=<hex>`，body 原字节 HMAC-SHA256）：

```python
import hmac, hashlib
expect = "sha256=" + hmac.new(secret.encode(), body, hashlib.sha256).hexdigest()
assert hmac.compare_digest(expect, request.headers["X-Bianque-Signature"])
```

出站侧过 netguard SSRF 守卫（私网放行/环回拒绝）——SIEM 端点不要配 127.0.0.1。

## 3. CEF 映射表（ArcSight/Splunk/QRadar 通用形态）

```
CEF:0|bianque|bianque|<version>|<action>|<action>|<severity>|
  act=<action> suser=<actor> sntdom=<role> src=<ip>
  cs1Label=resource_type cs1=<resource_type> cs2Label=resource_id cs2=<resource_id>
  cs3Label=audit_id cs3=<id> cs4Label=hash cs4=<hash> msg=<detail JSON>
```

| CEF 扩展 | 来源字段 | 说明 |
|---|---|---|
| `act` | action | 点分词表（域.资源.动作），按前缀路由规则 |
| `suser` | actor | 操作者（机器身份形如 automation:<id>） |
| `sntdom` | role | 发起时角色（可空=机器/服务层路径） |
| `src` | ip | 请求 IP（服务层埋点可空，行为面以 access_log 补齐） |
| `cs1/cs2` | resource_type/resource_id | 被操作资源 |
| `cs3` | id | 链序号（SIEM 去重键） |
| `cs4` | hash | 链哈希（对账凭证，勿截断） |
| severity | action 前缀建议 | user.role.set/user.erase/credential.*=7(high)；settings.*=5(medium)；auth.login=3(low)；auth.login_failed=6 |

## 4. 对账与防篡改

- **完整性对账**：SIEM 侧留存的 `hash/prev_hash` 与平台 `GET /api/v1/audit-log/verify`
  的链校验结果互证——本地链被挖行/改行时 verify 报断点，SIEM 侧留存行可反证差异区间。
- **头行截断**：`audit.retention_days>0` 的部署链头会被清扫截断（verify 的
  `genesis_anchored=false` 即此档）——防截断的完整证明靠 SIEM 侧游标连续性
  （id 连续无缺口），本地链自证不了头行未删。
- 平台侧字段脱敏双层（logredact 值模式+敏感键名递归），`detail` 中敏感键值恒为 `***`。

## 5. 告警规则建议（SIEM 侧）

1. `auth.login_failed` 单 actor/IP ≥5/5min → 暴力破解告警。
2. `user.erase` / `user.role.set` / `settings.*` 任意发生 → 高危管理动作即时通知。
3. 外发游标停摆（id 缺口 >30min）→ 平台外发链路故障告警（对照 §1 at-least-once 语义）。
