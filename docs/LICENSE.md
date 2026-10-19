# 私有化授权（License）机制

> 2026-10-20 新增。此前平台**没有任何**授权/许可机制——无 license 文件、无签名
> 校验、无到期行为、无 edition 能力门禁；仓内唯一的 `"edition":"community"`
> 字面量只是 markettool manifest 的元数据（internal/markettool/derive.go:246），
> 与运行期无关。本机制是商业化前置（docs/PRODUCT_EVOLUTION_20261020.md §2.7
> 「授权/许可机制完全不存在」）的**机制层**实现。

## 1. 模型

| 概念 | 语义 |
|---|---|
| **community edition** | 未安装 license，或 license 无效/过期时的档位。**现状延续，不阻塞启动**。 |
| **enterprise edition** | **仅**安装且 Ed25519 验签通过且未过期的 license 才生效。 |
| **公钥** | 编译进二进制（`internal/license/license.go` 的 `PublicKeyB64`）——防篡改的前提：改环境变量、换文件、改配置都拿不到企业能力。 |
| **私钥** | 在**运营方**手里，**永不入仓**。它能签发任意授权。 |

签名覆盖 license 文件里**除 `signature` 外的全部字段**（customer / edition /
issued_at / expires_at / max_instances / features）——改任何一项都验签失败。

## 2. 签发流程（运营方动作）

```bash
# 1) 首次：生成签名密钥对。**私钥写仓外路径**（默认 ~/.bianque/，权限 0600），
#    立即离线保管（它能签发任意授权）。公钥打印出来，填进
#    internal/license/license.go 的 PublicKeyB64 后重新编译。
bianque license keygen

# 2) 给客户签一份 license（私钥不出本机）
bianque license sign \
  -key ~/.bianque/license-signing-key.pem \
  -out  /etc/bianque/license.json \
  -customer "acme" \
  -days 365 \
  -features sso,siem \
  -max-instances 5
# 永久授权：不给 -days；指定到期：-expires-at 2027-01-01T00:00:00Z；
# 演练「已过期」形态：-issued-at/-expires-at 给过去的时间。

# 3) 分发给客户：把 license.json 放到被授权方，配进 conf：
#    storage 之外的顶层 license.file: /etc/bianque/license.json
#    或环境变量 BQ_LICENSE_FILE=/etc/bianque/license.json
```

## 3. 运维动作

```bash
bianque license show   -file /etc/bianque/license.json   # 状态（人类可读 + JSON）
bianque license verify -file /etc/bianque/license.json   # 只验签；退出码 0=有效 1=无效
```

`verify` 的退出码语义使其可直接用作**部署门禁**（CI / 部署脚本判 `exit 0` 才放行）。

平台**启动日志**也会留痕（`授权档位：enterprise（客户 acme，能力 2 项，到期 2027-01-01）`
或 `授权档位：community edition（<原因>）`），运维不用登进控制台就能自证。

## 4. 失效语义（明确、不静默）

| 情形 | 结果 | 原因 |
|---|---|---|
| 未配置 license 文件 | community edition | 现状延续 |
| license 文件不存在 | community edition | 同上 |
| 文件解析失败 | community edition | 明确报出解析错误 |
| **签名校验失败**（被篡改 / 公钥不匹配） | community edition | **拿不到企业能力**（防篡改的核心） |
| **已过期** | community edition | 报出到期时间 |
| 档位非 enterprise | 该档位 | 签发时就写 community 的场景 |

**为什么无效 license 不拒绝启动**：平台要能启动，运维才能**看见**「你的 license
无效」并去查；拒绝启动只会让人知道「起不来」。防篡改靠的是「无效 license 拿不到
企业能力」，不是靠拒绝启动。

## 5. 能力门禁（**接哪些是产品决策**）

机制层提供了 `Status.HasFeature(name)` 判定与 `Status.AllowsInstances(n)`。
**具体哪些能力挂门禁，本机制不做主**——候选（按企业版典型）：

- OIDC/SSO 单点登录（internal/auth/oidc.go 已实现）
- 审计外发 SIEM（internal/service/audit_svc.go 已实现）
- 租户级配额**执行**（bq_quota_usage 表已在，但**尚无 service 消费点**——先实现
  再门禁，否则门禁的是不存在的能力）

## 6. 密钥轮换

1. `bianque license keygen -out ~/.bianque/license-signing-key-v2.pem` 生成新密钥对；
2. 把新公钥填进 `internal/license/license.go` 的 `PublicKeyB64`，**重新编译发布**；
3. 用新私钥重新签发所有在效 license；
4. 旧公钥移除后，**旧 license 全部失效**（签名对不上）——轮换窗口须与客户约定。

> ⚠️ 私钥只在本机/运营方手里。若私钥丢失，只能生成新密钥对 + 改公钥 + 重编译
> + 重签全部 license——这正是「公钥编译进二进制」的代价，也是防篡改的保证。

## 7. 相关文件

- 机制与 CLI：`internal/license/{license.go,cli.go}`（+ `license_test.go`）
- 启动集成：`run.go`（`runApp` 里的授权档位留痕）
- 配置面：`internal/conf/config.go` 的 `license.file`
