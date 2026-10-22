# 备份与灾难恢复 Runbook（批次二百六十八，企业级 P0 数据生命周期）

> 2026-10-10。适用：扁鹊 standalone（SQLite）与 cluster（PostgreSQL 多副本）两形态。
> 升级/回滚剧本见 docs/UPGRADE_ROLLBACK_RUNBOOK.md（批次二百六十九），两者互指。

## 1. 备份对象清单（按丢失代价排序）

| 对象 | 路径/形态 | 丢失后果 | 必备级 |
|---|---|---|---|
| **凭证主密钥** | `data/credentials.key`（或 `BQ_CREDENTIAL_KEY` env 注入形态） | **bq_credential 全部密文永久不可解**——所有凭证须重录，最高优先 | ★★★ |
| 主库 | sqlite：`data/bianque.db`（含 `-wal`/`-shm`）；PG：整库 | 全量业务数据 | ★★★ |
| 配置 | `etc/config-<env>.yaml` | 装配参数/密钥引用/jwt_secret（丢=全员登录态失效） | ★★★ |
| 附件 | `data/attachments/`（`attachments.dir`，缺省值见 `internal/conf/config_defaults.go`） | 会话附件文件（**行在库里、文件丢失=下载 404**）——库行与磁盘文件是**两份数据**，见 §2.1 | ★★ |
| 自定义知识 | `knowledge/`（自建文档部分） | RAG 语料（原文丢了就没了；索引可重建） | ★★ |
| **向量数据** | `rag.backend=milvus` 时在 **Milvus 集合**（`rag.milvus.collection`，缺省 `agentkit_knowledge`），**不在本机文件系统** | 向量索引丢失；**可重建但有前提**——重建依赖 `rag.embedding` 配齐，且与意图语义层、记忆检索**三主共享** embedding 配置（见 `internal/conf/config.go` 的 `rag.embedding` 注释）。embedding 配不全 → 重建不了 | ★★ |
| 市场包登记 | `experts/`（可再生：seed 内嵌首启落盘+market 包可重装） | 非必备——但 market 装的第三方包若无本地 bundle 备份需从源重拉 | ★ |
| 运行时垃圾 | `data/spills/`、`data/run/`、`experts/_trash`、`_staging` | 无——**不备** | — |

> **向量数据的特殊性**：它是**唯一不在本机文件系统里**的必备级对象——备份脚本
> `cp`/`pg_dump` 都覆盖不到它。`rag.backend=local`（缺省）时向量在本地索引
> （随 `knowledge/` 走）；`rag.backend=milvus` 时必须**单独对 Milvus 集合做
> 导出**，否则「恢复后重建」这条路还依赖 embedding 面此刻可用。


## 2. SQLite 形态（standalone）

### 备份（热备，不停机）
```bash
# 一致性快照：VACUUM INTO 单文件原子导出（WAL 已折叠，勿直接 cp 主库+漏掉 -wal）
sqlite3 data/bianque.db "VACUUM INTO '/backup/bianque-$(date +%F-%H%M).db'"
# 同窗拷密钥与配置
cp data/credentials.key /backup/ && cp etc/config-*.yaml /backup/
# 附件磁盘文件（库行在上面的快照里，文件是**另一份**——漏拷=下载 404）
tar czf /backup/attachments-$(date +%F-%H%M).tgz -C data attachments
```
> 停写窗备份也可直接停服 `cp bianque.db* `（三件套一起），但热备 VACUUM INTO 无此需要。

> **附件的「库行 vs 磁盘文件」一致性问题**：附件是**两份数据**——数据库里一行
> 元数据 + 磁盘上一个文件。热备快照只含库行，磁盘文件要**另外拷**（上面第三行）。
> 两者的时点差会产生「库里有行、磁盘没文件」的窗口（新上传尚未落盘完成）；
> 恢复后这类附件下载 404。**一致性快照的方法**：停写窗备份可完全避免；
> 热备形态下按「先拷文件、后取库快照」的序（拷文件在前 → 快照在后），
> 则**文件早于库行**——多出的文件是孤儿（无库行，下载不到但可安全清），
> 不会出现「有行无文件」。**这个序不能反**。

### 恢复
1. 停服；2. `bianque.db` 换回快照（删残留 `-wal`/`-shm`）；3. 还原 `credentials.key`
   与 `etc/`；4. 还原附件磁盘文件（`tar xzf attachments-*.tgz -C data`）；5. 启动
   ——AutoMigrate 幂等补齐 schema 差（**新库降级到旧二进制不保证**，
   恢复目标版本 ≥ 快照产生版本，见升级剧本）。


## 3. PostgreSQL 形态（cluster 多副本）

### 逻辑备份（每日基线）
```bash
pg_dump -Fc -f /backup/bianque-$(date +%F).dump "$DSN"
```

### PITR（RPO≈0 档，可选启用）
`postgresql.conf`：`wal_level=replica` + `archive_mode=on` +
`archive_command='test ! -f /wal/%f && cp %p /wal/%f'`；基线备份用
`pg_basebackup -D /backup/base -Fp -Xs -P`，恢复时 `recovery_target_time` 指到事故前。

### 多副本注意
- 备份期间服务**不必停**（PG MVCC 一致性由 pg_dump/basebackup 自证）；
- 恢复必须先停**全部**副本再换库——单副本指旧库会继续写旧数据分裂真相源；
- `bq_schema_migrations`（批269）随库走，恢复后版本账本自动一致。

### 向量数据（`rag.backend=milvus` 时）
`pg_dump` **不覆盖向量**——它在 Milvus 集合里，不在 PG 里。必须单独导出：

```bash
# Milvus 集合导出（按部署实际的 milvus 地址与集合名，见 rag.milvus.* 配置）
# 备份形态与 PG 备份**分窗**；恢复时先灌集合再起服务（起服务时索引重建会与灌入竞态）
milvus-backup -h <milvus-host> -p 19530 -c <collection> -o /backup/
```

- **可重建但有前提**：向量索引理论上能从 `knowledge/` 原文重建，但重建依赖
  `rag.embedding` 此刻配齐——而该配置与**意图语义层、记忆语义检索三主共享**
  （`internal/conf/config.go` 的 `rag.embedding` 注释明写「配置齐即激活语义面」）。
  embedding 不可用时，**重建这条路是断的**，此时集合导出就是唯一退路。
- 恢复验收要加一条：向量面可用（不只看 `data.status=ok`）。

## 4. RPO/RTO 档位建议

| 档 | 备份节奏 | RPO | RTO | 适用 |
|---|---|---|---|---|
| 基础 | 每日 pg_dump / VACUUM INTO + 密钥配置同窗 | ≤24h | ≤1h | 内部试用 |
| 标准 | 每日全备 + 密钥配置异机双份 + 季度恢复演练 | ≤24h | ≤30m | 生产缺省 |
| 增强 | 全备 + WAL 归档 PITR（PG）/ 定时快照（sqlite） | ≈0~15m | ≤15m | 强合规 |

> **「全备」的完整含义含三样**（缺一样就不是全备）：库 + 密钥/配置 + **附件磁盘文件**
> （+ `rag.backend=milvus` 时的**向量集合**，见 §3）。中间两档的「全备」按此理解。

**恢复演练**（季度）：备份还原到隔离目录 → 起临时实例（冷门端口）→ 登录 + 打开一个
历史会话 + `/health` 全绿（判据是 `data.status=ok`；checker 条数随启用组件动态变化，
**不要按固定「三绿」核对**——那是旧版本的固定项数说法）+ `GET /api/v1/audit-log/verify`
链校验通过 → 记录演练台账。

> 演练要**逐项对 §1 的清单**核对，缺一项就漏（本表即「备份对象」的唯一单源）：
> **附件**——从还原实例下载一个带附件的历史会话，能下下来才算过（只验 `/health`
> 查不出附件丢失：附件 404 不进 health checker）；
> **向量**（`rag.backend=milvus`）——检索面能召回（同样不进 health checker）。

## 5. 数据保留策略总表（生命周期单源）

| 表 | 配置键 | 缺省 | 语义 |
|---|---|---|---|
| bq_event | `events.retention_days` | 30 天 | 运行过程面；负数=永保留；10min 批扫分批删 |
| bq_access_log | `access_log.retention_days` | 30 天 | HTTP 行为面；6h 一轮 |
| **bq_audit_log** | `audit.retention_days` | **永保留** | 管理审计哈希链；>0 清扫会截断链头（校验自动降级锚定档，防截断对账靠 SIEM 外发面） |
| bq_webhook_event | 常量 7 天 | 7 天 | webhook 事件留痕（webhook_svc 启动清扫） |
| 未绑定附件 | `attachments.unbound_retention_hours` | 24h | 上传未挂会话的文件 |

## 6. 数据主体权利面（GDPR，批268 端点）

- **导出**（subject access）：`GET /api/v1/users/:username/export`（admin 或本人）——
  JSON bundle：user 概要（不含口令哈希）/sessions/events/feedback/im_bindings/
  attachments 元数据/access_log/quota/team_memberships/user 档凭证（密文清空）/
  会话衍生记忆原子。导出动作本身入审计链（user.export）。
- **删除**（right to erasure）：`POST /api/v1/users/:username/erase`（admin-only，
  双防线守卫）——会话族级联硬删（事件按会话 ID 分块防长事务）+按人键面清除+
  附件磁盘文件 best-effort 删；**user 行匿名化保留**（`erased-<id>`、口令置不可
  登录哨兵、清 OIDC 绑定、置停用）——审计链 actor 字符串保持可追溯但不再指向真人。
- **豁免面**（法定/运营留存优先，Art.17(3)(b) 语义）：`bq_audit_log` 不删（哈希链
  挖行=断链，防篡改面自身不可被「删除权」击穿）；`bq_approval` 决策记录不删（安全
  追责依据）；team/global 档凭证不随人走（共享资产）。删除动作先留痕后动手
  （user.erase 在删除前入链）。
- 最后一个未停用 admin 不可删（平台失管保护，与 SetRole 降级守卫同律）。

## 7. 事故速查

| 症状 | 动作 |
|---|---|
| 误删会话/数据 | 立即停写 → 按档位选最近备份恢复（PITR 指到误删前一刻） |
| credentials.key 丢失 | 凭证全废：重录全部凭证（密文不可救），库其余数据完好 |
| jwt_secret 丢失（etc/ 损毁） | 全员登录态失效，重新登录即可；数据无损 |
| 审计链 verify 报断链 | 先核 `audit.retention_days` 是否 >0（清扫截断链头是预期降级，看 genesis_anchored=false）；真篡改→比对 SIEM 外发侧游标与哈希定位差异行 |
| 单副本指向旧库（恢复事故） | 停全部副本 → 统一换库 → 全量重启 → verify 链+心跳表核对 |
