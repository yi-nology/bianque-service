# 升级与回滚 Runbook（批次二百六十九，企业级 P0 版本化迁移）

> 2026-10-10。schema 演进双轨：AutoMigrate 恒为基线 v0（模型即 schema 单源，只增
> 不删）+ 编号迁移注册表（internal/repo/migrate.go，账本 bq_schema_migrations）。
> 备份/恢复见 docs/BACKUP_DR_RUNBOOK.md（升级前必备动作在彼）。

## 1. 迁移框架语义（先读再动手）

- **注册表纪律**：`migrations` 只追加不修改——已发布版本的 Version/Name 永不改
  （checksum=sha256(version|name) 钉死，改名/换序=启动 ERROR「checksum 漂移」）；
  Up 必须幂等可重入；Down 可 nil（不可逆条目回滚只能走备份还原）。
- **执行点**：每次启动 `repo.Migrate` 自动跑（AutoMigrate→RunMigrations），无需
  手工步骤；CLI 是检修/预演工具，不是必经面。
- **多副本**：PG 会话级咨询锁串行化并发首启；每笔迁移单事务（Up+账本同落），
  半途失败整体回滚，不存在「跑了没记账」。

## 2. 标准升级序（滚动；**当前交付物料是单副本 → 实际是停机窗口**）

> ⚠️ **可用性口径（2026-10-20 订正）**：本节原标题写「滚动，零停机」，但**交付
> 物料不支持零停机**——helm chart 是 `replicas: 1` + `strategy: Recreate`
> （deploy/kubernetes/helm/bianque/templates/deployment.yaml:8-12），compose 也是
> 单副本（deploy/compose/docker-compose.yml:1-8）。单副本 + Recreate 意味着
> **每次升级都是停机窗口**。客户按本节排期时，务必按停机窗口预留，不要按
> 「零停机」承诺排期。
>
> 零停机不是「改个 strategy 就有了」——它依赖三件**当前尚未具备**的前提：
> ① 多副本编排（≥2 副本 + RollingUpdate + 反亲和）；
> ② 后台循环的 leader 门（当前 20+ 后台循环无一检查 leader，多副本 = N 倍常驻
>    SQL 压力，见 docs/SCALE_DESIGN.md）；
> ③ 选主切换时**移交在飞会话**（当前靠心跳租约过期回收，deny-by-default 收敛为
>    failed、不重跑）。
> 三件齐备前，本节的「一次一个副本」只是**多副本形态下的步骤描述**，不是当前
> 交付物料的能力。

### 2.1 单副本形态的实际升级序（当前交付物料）

```bash
# 0) 前置：备份（BACKUP_DR_RUNBOOK §2/§3；credentials.key 永远同窗）
# 1) 预检（旧二进制仍在跑，只读账本）
./bianque migrate status -env prod
# 2) 停旧起新（**停机窗口从这里开始**）：单副本下没有「一次一个副本」可滚
#    2.1 停旧实例（helm upgrade 走 Recreate；compose 直接 down + up）
#    2.2 新版首启自动 AutoMigrate+RunMigrations（迁移期旧版不可服务）
# 3) 换完观察：/healthz 存活 + /readyz 就绪 + 日志无「迁移 .* 失败」+ 一个真实会话冒烟
# 4) 终验
./bianque migrate status -env prod   # 目标版本全部 applied
curl -s $BASE/healthz && curl -s $BASE/readyz && curl -s -H "Authorization: Bearer $TOK" $BASE/api/v1/audit-log/verify
```

> 注：验收探针用 `/healthz`（存活，200 零依赖）+ `/readyz`（就绪，db ping）——
> **不要用 `/health` 当验收判据**：那是深检（tools 面自检 + url server 探活），
> 返回 ekit 信封而非裸 `{"status":"ok"}`（BACKUP_DR_RUNBOOK §5 的「/health 三绿」
> 同此问题）。

### 2.2 多副本形态的滚动序（自备多副本编排时）

```bash
# 0) 前置：备份（credentials.key 永远同窗）
# 1) 预检（旧二进制仍在跑，只读账本）
./bianque migrate status -env prod
# 2) 滚动换二进制：一次一个副本（k8s RollingUpdate / 自备编排逐实例）
#    新版首启自动 AutoMigrate+RunMigrations；其余副本跑旧版继续服务
#    ⚠️ 前提：上面三条（多副本编排 + leader 门 + 在飞会话移交）已具备
# 3) 每副本换完观察：/healthz + /readyz + 日志无「迁移 .* 失败」+ 一个真实会话冒烟
# 4) 全部换完终验
./bianque migrate status -env prod   # 目标版本全部 applied
curl -s $BASE/healthz && curl -s $BASE/readyz && curl -s -H "Authorization: Bearer $TOK" $BASE/api/v1/audit-log/verify
```

**向后兼容铁律（滚动窗成立的前提）**：迁移 N 必须兼容 N-1 版本二进制在跑——
只加表/加列/加索引（旧版无视）；**禁**在迁移里删列/改列型/收紧约束（旧副本会
写炸）。破坏性 DDL 走两阶段：版本 N 停写+双写新列 → 全量升级确认 → 版本 N+1
删旧列。AutoMigrate 基线本身只增不删，天然满足。

## 3. 回滚决策树

```
升级后出问题
├─ 仅新代码 bug、schema 未变或只增（绝大多数）
│   → 直接回退二进制到旧版即可（增列/增表旧版无视；账本行留着无害——
│     旧版不认识 bq_schema_migrations 也不碰它）
├─ 新迁移的数据修订需要撤销
│   ├─ 该迁移 Down 非 nil → ./bianque migrate down -env prod [-to N]
│   │   （逐笔回退，每笔独立事务；down 后二进制必须同步回退到对应旧版）
│   └─ Down=nil（不可逆，如 0001 删列）→ 只能备份还原：
│       停全部副本 → 按 BACKUP_DR_RUNBOOK 还原升级前快照 → 起旧版二进制
└─ 多副本已半新半旧且数据写花 → 停全部副本，统一还原到同一快照+同一版本，
    禁止新旧混跑续写（真相源分裂比停机更贵）
```

## 4. 常见故障速查

| 症状 | 处置 |
|---|---|
| 启动 ERROR「checksum 漂移」 | 注册表已应用条目被改名/换序——恢复注册表原文；确属账本被篡改则核审计链后人工修账本行 |
| 启动 ERROR「迁移 N 失败」 | 看日志真实错误（SQL/权限/锁）；修因后重启即续跑（幂等+账本只记成功笔） |
| 账本有而注册表无（status 标 orphan） | 注册表被裁剪或分支合并丢失——找回该迁移代码补回注册表；确认弃用则人工删账本行并留审计记录 |
| down 报「不可逆」 | 预期语义（Down=nil）——走备份还原，勿手改账本伪造状态 |
| 双副本同时首启（全新部署） | 咨询锁串行化+retryMigrate 退避一次（2026-09-19 杀主实测收敛面），无需干预 |

## 5. 新增一笔迁移的清单

1. `internal/repo/migrate.go` 注册表**追加**（Version=现最大+1；Name 蛇形命名；
   Up 幂等；可逆则写 Down，不可逆显式 nil+注释还原路径）。
2. 模型面变化同步 `internal/model/models.go`（AutoMigrate 基线承接加表/加列；
   迁移只写基线表达不了的部分——两者不重复施工）。
3. 单测：账本落账/幂等重跑/Down 行为（migrate_test.go withFakeMigration 模式）。
4. 破坏性 DDL 自查 §2 两阶段铁律；e2e 沙盘首启即自动跑（无需夹具改动）。
