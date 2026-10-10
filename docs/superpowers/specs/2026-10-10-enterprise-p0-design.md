# 企业级 P0 四件套设计（批次二百六十六~二百六十九）

> 2026-10-10。驱动：企业级差距评估（审计面/RBAC/数据生命周期/版本化迁移四项 P0）。
> 用户拍板「你先把这个弄了」。本档为四批共享设计单源；每批实施细节以提交信息为准。

## 勘探修正（与评估原文的出入）

1. **bq_event 保留清扫已存在**：`events.retention_days`（conf/config.go:452）→
   background.go:170 `event-prune` 10 分钟 loopTicker → `repo.PruneOldEvents`
   分批 DELETE。③ 的真实缺口 = GDPR 导出/删除 + 备份 DR runbook + 保留策略文档化。
2. **团队维度角色已细化**（批次二百四十五）：TeamMember.Role = owner|admin|member，
   IsTeamAdmin/SetMemberRole/requireTeamAdmin 等单源齐备。② 的真实缺口 =
   **全局**权限矩阵单源、只读账户档（viewer）、全局用户角色变更端点（现状
   role 只在 mint 时定，无 SetRole）。
3. **系统级留痕通道已有但分裂**：publishEvent→bq_event（approval/credential 用），
   settings 变更与 user_svc 全部操作**零留痕**；bq_event 会被保留清扫掉——
   长期审计需要独立表。
4. **无任何 SQL 迁移框架**：AutoMigrate（只增不删）+ dropLegacyColumns 手工探测
   DROP 是仅有的两个形态。

## ① 批次二百六十六 —— 审计面（bq_audit_log）

### 数据模型（internal/model，表 bq_audit_log）

```go
type AuditLog struct {
    ID           uint64          // 单调序号（链序）
    Ts           time.Time       `gorm:"index"`
    Actor        string          `gorm:"size:80;index"`   // 操作者身份
    Role         string          `gorm:"size:16"`
    Action       string          `gorm:"size:64;index"`   // 动作词表（点分域.资源.动作）
    ResourceType string          `gorm:"size:32;index"`
    ResourceID   string          `gorm:"size:128"`
    IP           string          `gorm:"size:64"`
    Detail       json.RawMessage // 已脱敏载荷（logredact）
    PrevHash     string          `gorm:"size:64"`
    Hash         string          `gorm:"size:64"`
}
```

- **防篡改哈希链**：`Hash = sha256(PrevHash + canonical(row))`，canonical =
  ID|Ts(unix nano)|Actor|Role|Action|ResourceType|ResourceID|IP|Detail 字节串
  以 `\x1f` 连接（单源函数 `auditCanonical`，钉测）。创世 PrevHash = 64 个 "0"。
- **追加只在事务内**：读链尾（`ORDER BY id DESC LIMIT 1`）→ 计算 → INSERT。
  postgres 用 `pg_advisory_xact_lock(<固定 key>)` 串行化多副本并发追加；
  sqlite 天然单写者（busy_timeout 已配）。链分叉/断链由 Verify 显形。
- **append-only**：无任何 UPDATE 路径；保留策略独立配置
  `audit.retention_days`（缺省 0 = 永保留——长期审计语义；负数非法）。

### AuditSvc（internal/service/audit_svc.go，不新建 internal 模块=零 policy 变更）

- `Record(actor, role, action, resType, resID, ip string, detail map[string]any)`：
  nil-safe（未装配=静默 no-op，同既有 setter 注入惯例）；载荷过
  `logredact.RedactValue`；同步事务落库（审计不得丢——与 publishEvent 的
  detached ctx 同语义，5s 超时）；落库失败打 WARN+metrics 计数，不阻塞调用方。
- `List(filter)` / `Verify(fromID)`（走链校验，返回首个断链位置+原因）/
  `Prune(retentionDays)`。
- 注入：`SettingsSvc/UserSvc/CredentialSvc/ApprovalSvc/PluginSvc/TeamSvc`
  各加 `SetAudit(*AuditSvc)` setter；调用点见下。

### 动作词表（首批埋点，单源常量在 audit_svc.go）

| 域 | 动作 | 埋点位置 |
|---|---|---|
| settings | settings.governance.update / settings.llm.update | settings_gov.go UpdateGovernance、settings_llm.go UpdateLLM（签名补 operator） |
| auth | auth.login / auth.login_failed / auth.register / auth.password_change | user_svc.go Login/Register/ChangePassword |
| user | user.invite.create / user.invite.revoke / user.role.set / user.erase / user.export | user_svc.go + 新 SetRole（批 267）+ 导出/删除（批 268） |
| credential | credential.create/update/delete/enable/scope/use | credential_svc.go 写面五函数 + EmitUsed 同点位 |
| approval | approval.decide / approval.decide_system / approval.cancel | approval_svc.go settle 三分支 |
| plugin | plugin.install/upgrade/uninstall/enable/disable | plugin_svc.go |
| team | team.create/update/delete/member.add/member.remove/member.role | team_svc.go |

### SIEM 外发（audit forwarder，background.go `audit-forward`）

- 配置段 `audit:`（conf/config.go，惯例：三态 Enable + 取值方法 AuditOn()）：

```yaml
audit:
  enable: null            # 三态，nil=缺省开
  retention_days: 0       # 0=永保留
  forward:
    poll_seconds: 10      # 游标轮询周期
    batch_size: 200
    webhook_url: ""       # JSON lines POST；HMAC-SHA256 签名头
    webhook_secret: ""    # X-Bianque-Signature: sha256=<hex>
    syslog_addr: ""       # host:port，RFC5424（msg=同构 JSON）；空=不发
```

- 游标 = 已外发最大 audit ID，存 `bq_setting`（key `audit_forward_cursor`，
  多副本共享、重启续传）。发送失败不推进游标（at-least-once，SIEM 侧按 ID 去重）。
- webhook 出站过 `netguard.CheckURL`（SSRF 守卫，notifier.go:249 同款）；
  client 5s 超时禁 redirect。
- CEF 映射不进代码（JSON 字段名即契约），文档给 SIEM 侧转换说明。

### 端点（idl/audit.thrift 追加 + bianque.thrift 路由 + idl-gen/ts-gen 成对）

- `GET /api/v1/audit-log`（admin）：filter actor/action_prefix/from/to/limit/offset。
- `GET /api/v1/audit-log/verify`（admin）：`{ok, checked, first_broken_id, reason}`。

## ② 批次二百六十七 —— RBAC（权限矩阵单源 + viewer 只读档 + SetRole）

- **internal/auth/rbac.go**：全局角色四档 `admin | user | viewer | anonymous`
  （viewer 新增；roleOf 词表扩一档）。权限矩阵单源：

```go
type Permission string
const (
    PermSessionWrite  Permission = "session.write"   // 建会话/发消息/取消
    PermApprovalDecide Permission = "approval.decide"
    PermSettingsWrite Permission = "settings.write"
    PermCredentialWrite Permission = "credential.write"
    PermTeamManage    Permission = "team.manage"
    PermUserManage    Permission = "user.manage"
    PermPluginManage  Permission = "plugin.manage"
    PermAuditRead     Permission = "audit.read"
    // …读面权限（session.read 等）登录即有，不入矩阵（requireLogin 已覆盖）
)
func Can(role string, p Permission) bool  // 矩阵查表，未知角色按 anonymous 收敛
```

  矩阵钉测：admin ⊇ user ⊇ viewer 单调性 + anonymous 全否 + 逐档快照。
- **执行面单点**：hertz 中间件（run_http.go，authn 之后）——`role==viewer` 且
  方法非 GET/HEAD/OPTIONS 且路径不在豁免表（`/api/v1/auth/login`、
  `/api/v1/auth/change-password`、`/api/v1/auth/oidc/*`——viewer 得能登录改密）
  → 403 `ekiterrors.NewForbiddenError("只读账户不可执行写操作")`。
  单点闸而非逐 handler 改：写面端点 50+，逐个埋必然漏。
- **SetRole**：`POST /api/v1/users/:username/role`（admin only，thrift auth 域）。
  服务层守卫：目标存在、不能改自己、不能降级最后一个 admin、role 在词表内。
  成功后 audit Record（依赖 266）+ publishEvent 系统事件。
- handler 既有守卫（requireAdmin/requireTeamAdmin）改从 `auth.Can` 取语义的
  只收编**全局角色**判定处；团队维度判定不动（已单源）。

## ③ 批次二百六十八 —— 数据生命周期（GDPR 导出/删除 + 备份 runbook）

- **导出** `GET /api/v1/users/:username/export`（admin 或本人）：JSON bundle 串
  （thrift `string bundle` 字段直传，AuditItemView payload 同款先例）——
  user 行（去 PwdHash）、sessions(creator=)、session_input/target/todo、
  这些会话的 events、feedback、memory_atoms、im_bindings、attachments 元数据、
  access_log(identity=)。`Content-Disposition: attachment` 由 envelope 内
  filename 字段提示，前端/CLI 自取。audit Record user.export。
- **删除** `POST /api/v1/users/:username/erase`（admin only）：
  按 creator/username 硬删上列用户数据行（events 按 session_id 分批，
  PruneOldEvents 同款分批模式防长事务）；附件磁盘文件 best-effort 删；
  user 行**匿名化保留**（username→`erased-<id>`、清 OidcSub、置 DisabledAt、
  PwdHash 置不可登录值）——审计/台账里的 actor 字符串保持可追溯但不指向真人。
  **audit_log 与 approval 决策记录不删**（法定审计留存优先，GDPR Art.17(3)(b)
  语义，runbook 成文）。erase 前 Record user.erase（先留痕后动手）。
- **docs/BACKUP_DR_RUNBOOK.md**：备份对象清单（data/bianque.db+WAL、
  **data/credentials.key（丢了凭证全废，最高优先）**、etc/、attachments、
  knowledge 自定义件；experts/ 可从 seed 再生不入必备）、sqlite
  （VACUUM INTO / .backup，热备一致性）、PG（pg_dump -Fc + WAL 归档 PITR）、
  RPO/RTO 档位表、恢复演练步骤、多副本注意事项（停写或一致性快照）、
  与升级剧本（④）互指。
- 保留策略总表进 runbook：bq_event（events.retention_days 缺省 30）/
  bq_access_log（30d）/ bq_audit_log（永）/ bq_webhook_event（7d 既有）。

## ④ 批次二百六十九 —— 版本化迁移

- **internal/repo/migrate.go**（repo 模块内，requires 已含 model/conf，零 policy 变更）：

```go
type Migration struct {
    Version int
    Name    string
    Up      func(ctx context.Context, db *gorm.DB) error
    Down    func(ctx context.Context, db *gorm.DB) error // nil=不可逆，down 时报错明示
}
var migrations = []Migration{ ... }  // 注册表单源，Version 严格递增
```

  账本表 `bq_schema_migrations`（version 主键/name/applied_at/checksum）。
  checksum = sha256(version|name)，防注册表被改后静默漂移——不匹配启动 ERROR。
- **执行点**：`Migrate()` 内 AutoMigrate 之后（AutoMigrate 恒为基线 v0，
  保持"双方言同一来源"纪律；迁移只承载 AutoMigrate 表达不了的 DDL/数据修订）。
  postgres 包 `pg_advisory_lock/unlock`（会话级）串行化多副本首启；sqlite 靠
  busy_timeout + 事务。每笔迁移单事务：Up + 账本行同落。
- **首笔迁移 0001**：收编 dropLegacyColumns（pending_input 退役列 DROP，
  幂等探测双方言分支照抄现实现）——框架上线即有真实住户，且存量库重跑无害。
- **CLI**：`bianque migrate status|up|down [--to N]`（main.go argv[1] 子命令位，
  markettool 同款先例）。down 只回退最后一笔且 Down 非 nil；`--to` 支持多笔回退。
- **docs/UPGRADE_ROLLBACK_RUNBOOK.md**：升级序（备份→migrate status→滚动换二进制
  →观察）、向后兼容规则（迁移 N 必须兼容 N-1 二进制在跑——多副本滚动窗）、
  回滚决策树（代码回滚即可 vs 需 migrate down vs 需还原备份）、零停机验证清单。

## 横切纪律

- 新端点一律 thrift + `make idl-gen && make ts-gen` 成对（contract_test 双向门禁）。
- web/ 仅生成件（types/api）变化、无 UI 代码改动 → 跑 vitest+tsc，console-build
  仅在 dist 受影响时配对。
- 每批提交 `git add <具体路径>`（并行会话在途件：brain_svc/timeline 系列，勿卷）。
- 验证链：go build（CGO_ENABLED=0）+ 相关包 go test + make architecture-check +
  e2e 全量（外层端口避开 data-e2e-* 在用段，跑前 ls /tmp/bianque-e2e-*-assert.log）。
- e2e 新段：审计落库/校验、viewer 写闸、SetRole 守卫、export/erase、migrate CLI
  （段内 sqlite3 直查 + jget 断言惯例）。
