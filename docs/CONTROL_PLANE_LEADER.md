# 控制面 leader 门（多副本下的全局作业单例化）

> 状态：**已落地**（2026-10-20，批次三百六十）。实现见 `internal/leader/`，
> 接线见 `background.go`。台账出处：`docs/PRODUCT_EVOLUTION_20261020.md` §4.3 #13。

## 一句话

集群部署时每个副本都会起全套后台循环；其中**对同一份库做同一件事**的那些
（审批到期清扫、事件保留清扫、审计外发、定期在线评测、知识归档兜底扫描）
多副本各跑一份 = 重复清扫、重复外发、**重复烧 LLM 钱**。本门让**只有一个副本**
跑这些全局作业。

## 为什么不用「分布式锁」

选主口径是**确定性计算**，不是互斥：

```
候选集 = 心跳新鲜的实例（now - last_beat <= TTL）
leader = 候选集里 instance_id 字典序最小者
```

全部副本独立算出同一个 leader —— **不需要互斥锁、不需要新增表、不需要网络往返
协调**。心跳复用既有的 `bq_instance_heartbeat`（批次一百三十三的实例存活租约），
本仓**不新增状态面**。

- TTL：与 `conf cluster.lease_ttl` 缺省同值（60s）；心跳 15s 一拍 → 4 倍余量。
- 切主延迟上界 = TTL + 选主缓存窗口（2s）≈ 62s。
- 门控判定带 2s 缓存：控制面循环最快 1s 一拍（`approval-sweep`），不缓存就是
  每拍一次 DB 读。

## 失败开放（fail-open）：宁可多跑，不可不跑

心跳表读不到 / 无存活候选 → **本副本自任 leader**。

理由：全局控制面作业是**幂等**的，多跑是浪费；而控制面**静默停摆**不可恢复
（审计不外发、事件不清理、评测不跑）。两者不对等，故选前者。

## 门控清单：逐项分类（**台账清单的订正**）

台账 §4.3 #13 把 6 个循环并列为「该门控的对象」。**逐项核实后，其中 1 个不该门控、
1 个该门控但只门一半**。门控必须落在**操作级**，不是循环级 —— 一个循环里可能
同时有全局作业与每副本作业。

### 套门（全局作业）

| 作业 | 位置 | 为什么是全局的 | 多跑的后果 |
|---|---|---|---|
| `approval-sweep` | `background.go` | 到期审批是全库的 | 重复到期收敛 + 重复结果卡 |
| `eval-auto` | `background.go` | 评测对象是配置案例集 | **重复烧 LLM 配额**（最贵的一个） |
| `event-prune` | `background.go` | 事件保留清扫是全库范围的 | 重复删（幂等，纯浪费） |
| `audit-forward` | `background.go` | SIEM 外发游标是全局的 | 重复外发（SIEM 按 id 去重，可容忍） |
| `audit-prune` | `background.go` | 审计保留期清扫是全库范围的 | 重复删（幂等，纯浪费） |
| 知识归档**兜底扫描**半边 | `startKnowledgeFlywheel` | 扫全库 succeeded 会话补归档 | 重复归档（写文件幂等） |

### 不套门（每副本作业）——**台账订正**

| 作业 | 为什么不套门 |
|---|---|
| **`event-tail`** | 它是**每副本的 SSE 补灌桥**：`eventbus.Hub` 是进程内内存结构（`run.go:708` `eventbus.NewHub()`），他副本产生的事件靠**本副本** tail DB 再灌进本地 Hub。若只有 leader 跑，非 leader 副本的 SSE 客户端**永远收不到他副本的事件** —— 门控会**制造空洞**，不是省资源。台账把它列进门控清单是**错的**。 |
| 知识归档**事件半边**（`onEv`） | 它消费的是**本副本** `bus` 的事件（只收本副本编排产生的会话终态）。套门后，非 leader 副本编排的会话**永不归档** → 知识库缺料。 |

### 不套门（已天然多副本安全，无需门）

| 作业 | 既有防护 |
|---|---|
| `automation-timer` / `automation-sweep` | 唯一约束 `(automation_id, fire_ts)` 裁定唯一 winner；结果推送幂等靠 `outcome_notified_at` |
| `identity-watch` | 幂等靠 `identity_violation_notified` 标记 |
| `approval-notify-sweep` | 幂等靠推送后的落库标记（at-least-once：宁可重推一次，不可标记先行漏推） |

### 2026-10-21 补套的三项（原实现漏套门）

复核时逐个后台循环读实现，发现三个循环**扫的是全库却没套门**（当时无门禁，靠人工记得）：

| 循环 | 位置 | 为什么是全局的 | 漏套的后果 |
|---|---|---|---|
| `alert-callback-sweep` | `background.go` | 待回推告警是全库扫（`callback_url<>'' AND notified_at IS NULL`，无实例谓词） | 多副本各推一份 = **重复外部回调**（读-改-写竞态，两副本都取到同一行） |
| `credential-oauth-sweep` | `background.go` | 凭证表是全库的；进程内 `oauthMu` 互斥**跨副本无效** | `refresh_token` 一次性 ⇒ 多副本各刷一份 = **一成一败**（后到者拿到已用的 token 失败） |
| `memory-page-sweep` | `background.go` | dirty 画像是全库扫，且每轮**真跑 LLM 生成** | 多副本各跑 = **重复烧 LLM 钱**（与 `eval-auto` 同族） |

### 逐项作用域声明的真相源 = 代码里的 `scope:` 注释

**每个 `app.GoBackground("<name>", …)` 注册处都有一行作用域声明**：

```go
// scope:leader — 到期审批是全库的；多副本各跑一份 = 重复到期收敛 + 重复结果卡
app.GoBackground("approval-sweep", func(ctx context.Context) { … })
```

- `scope:leader` = 全局作业，**必须**套 `cpGate.IsLeader(ctx)`；
- `scope:replica` = 每副本作业，**不得**套门（套了会制造空洞）；
- `scope:mixed` = 同一循环内两者皆有，门控落在**操作级**（全局那半套、每副本那半不套）。

**门禁**：`internal/tooling/leadercheck`（AST 判定，进 `make check` 的 cover-gate）。
判据：① 每个注册必须声明作用域（**漏声明即红**）；② `leader`/`mixed` 必须有守卫；
③ `replica` 不得有守卫；④ `leader`/`mixed` 的函数体必须内联在注册处（否则守卫无法校验）。
守卫在**被调用的局部闭包**里也认（门控在操作级时的真实形态）。

> **为什么判据源在代码里而不是另立一张表**：声明写在注册处的注释里 ⇒ 不可能与代码漂移。
> 另立对照表就是**两个真相源**，且「表漏登记一个新循环」时门禁会以为一切正常。
> 本文档只管**理由**，不管**声明**。

## 配置

```yaml
scheduler:
  control_plane_leader: true   # 缺省开；三态指针：nil=缺省开，false=全副本都跑（存量语义）
```

`false` = 恒 leader（全副本都跑控制面作业）。**注意**：此时在线评测会多副本重复
烧 LLM 配额——只在确认只有一个副本承担评测时才关。

## 运维

**谁当前是 leader**：

```sql
SELECT instance_id, last_beat FROM bq_instance_heartbeat ORDER BY instance_id;
```

leader = 心跳在 60s 内、且 `instance_id` 字典序最小的那一行。

**日志**：门控本身不打日志（每拍打会淹掉日志面）。要观察切主，看
`bq_instance_heartbeat` 的 `last_beat` 变化。

## 已知边界

1. **心跳空窗期可能双跑**：某副本心跳停更 > TTL 而它自己仍认为活着时，两边视图
   分歧 → 两侧都跑。窗口 = TTL（60s），且相关作业均幂等，代价是浪费不是错误。
2. **时钟偏斜**：候选集判定用各副本自己的 `time.Now()` 与表里 `last_beat` 比。
   TTL 60s / 心跳 15s 的 4 倍余量覆盖了常见偏斜；极端偏斜（>60s）会让副本被误判
   出局——后果是**多跑**（fail-open 方向），不是漏跑。
3. **无共识**：这是确定性选主，不是 Raft/Paxos。脑裂时两侧都跑（幂等兜底），
   不保证「恰好一个」。这是刻意的取舍：**为省一次 DB 读引入共识不划算**。
