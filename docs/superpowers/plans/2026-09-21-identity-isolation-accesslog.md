# 身份登录+会话隔离+行为日志+匿名限额+邀请码注册 实现计划

> **For agentic workers:** 本计划由原会话内联执行（executing-plans 模式）——树内有用户在途改动
>（session_svc/repo_session 等），跨任务派发子代理会放大交叠风险，单头顺序执行。

**Goal:** 落地 spec `docs/superpowers/specs/2026-09-21-identity-isolation-accesslog-design.md` 全部八项决策。

**Architecture:** 复用既有 JWT/operator 通道扩出 role；四张新表（user/invite/quota/access_log）；
会话隔离在 handler 守卫 + `ListSummaries` SQL 过滤两端实现；行为日志异步批量落库。

**Tech Stack:** Go/hertz/gorm（SQLite|PG 双方言）、hz 增量生成、React+zustand、bash e2e。

## Global Constraints

- 双方言同构：JSON 列 `json.RawMessage + serializer:json + type:text`；时间比较应用层（§6.0）。
- 越权 403（`ekiterrors.NewForbiddenError`）、限额 429（`NewBizErrorWithStatus(429,429,…)`）。
- 行为日志不记请求体；/health /ping /metrics /assets /console 不记。
- 匿名 identity：`anon:<client_id>`，缺 client_id 回落 `anon:ip:<ip>`。
- 旧 token 无 role claim → admin；role claim 值域 admin|user|anonymous。
- 提交纪律：**全程不 commit**（用户收账；树内有在途批次三十六续改动）。

---

### Task 1: 模型与迁移注册

**Files:** Modify `internal/model/models.go`（追加 User/InviteCode/QuotaUsage/AccessLog 四结构 +
表名常量）、`internal/repo/open.go:50`（migrateAll 追加四个 Model）。
**Produces:** `model.User`（Username uniqueIndex/PwdHash/Role/DisabledAt/LastLoginAt）、
`model.InviteCode`（Code uniqueIndex/CreatedBy/UsedBy/UsedAt/RevokedAt）、
`model.QuotaUsage`（Identity/Day uniqueIndex(identity,day)/Used）、
`model.AccessLog`（Ts/IP/RemoteIP/Identity/Role/Method/Path/SessionID/Status/LatencyMs/UserAgent）。
**Verify:** `go build ./...`。

### Task 2: repo 层（user/invite/quota/accesslog）

**Files:** Create `internal/repo/repo_user.go`、`internal/repo/repo_accesslog.go`；Test `internal/repo/repo_user_test.go`。
**Interfaces:**
- `CountUsers(ctx,db) int64`；`GetUserByUsername(ctx,db,name) (*model.User,error)`；`CreateUser`；
  `TouchUserLogin(ctx,db,id)`；`UpdateUserPassword(ctx,db,id,hash)`；`SetUserDisabled(ctx,db,id,*time.Time)`。
- `CreateInvite(ctx,db,code,createdBy)`；`ListInvites(ctx,db,limit)`；`RevokeInvite(ctx,db,code)`；
  `ConsumeInvite(ctx,db,code,username) (bool,error)`——CAS：`UPDATE … SET used_by,used_at WHERE code=? AND used_at IS NULL AND revoked_at IS NULL`，RowsAffected=1 为胜。
- `ConsumeQuota(ctx,db,identity,day string,limit int) (bool,error)`——条件 UPDATE 0 行时
  `clause.OnConflict DoNothing` 插入再重试一次 UPDATE；仍 0 行=false（触顶）。
- `RemainingQuota(ctx,db,identity,day) (int64,error)`。
- `InsertAccessLogs(ctx,db,rows []model.AccessLog) error`（批量）；
  `ListAccessLogs(ctx,db,identity,ip,pathPrefix string,limit,offset int)`；`DeleteAccessLogsBefore(ctx,db,t time.Time)`。
**Verify:** sqlite 内存库单测：CAS 并发扣减恰发 N 张、invite 二次消费 false、重复插入不炸。

### Task 3: conf 扩展

**Files:** Modify `internal/conf/config.go`（Auth 段 + AccessLog 段 + defaults + env 覆盖区）。
**Interfaces:** `Auth.Isolation *bool`（nil=true）、`Auth.AdminUser/AdminPassword`（env
`BQ_ADMIN_USER/BQ_ADMIN_PASSWORD`）、`Auth.AnonQuota{DailyQuestions,IPDaily}`（缺省 5/30；env
`BQ_ANON_QUOTA/BQ_ANON_IP_QUOTA`）、`Auth.UserQuota{Daily}`（缺省 0）、`Auth.RegIPDaily`（缺省 5）、
`AccessLog{Enabled *bool, RetentionDays}`（缺省 true/30）；helper `cfg.Auth.IsolationEnabled() bool`。
**Verify:** conf 单测补缺省值与 env 覆盖断言（config_test.go 既有风格）。

### Task 4: auth 包（viewer/role）

**Files:** Modify `internal/auth/auth.go`、`internal/auth/auth_test.go`。
**Changes:** `RoleContextKey`；claims 取 `role`（空=admin，旧 token 兼容）；`New` 里 `mw.JWTAuth`
无条件初始化（disabled 也允许 UserSvc 签发）；disabled 时中间件宽容解析 Bearer（成功注入
sub+role，失败按匿名放行）；anonymousPrefixes 追加 `/api/v1/auth/login`、`/api/v1/auth/register`、
`/api/v1/shares/`。
**Verify:** 单测补：disabled+Bearer 合法 token 注入身份；disabled+坏 token 放行；role 缺省 admin；
share/login 路径豁免。

### Task 5: UserSvc（登录/注册/播种/配额/邀请）

**Files:** Create `internal/service/user_svc.go`、`internal/service/user_svc_test.go`。
**Interfaces:**
- `type Viewer struct{ Identity, Role, IP string }`；`func (v Viewer) Anonymous() bool`、`Admin() bool`。
- `UserSvc`：`SeedAdmin(ctx)`（用户表空则建，admin/admin 缺省，读 conf 注入）；
  `Login(ctx,user,pass,clientID) (*LoginResult,error)`；`Register(ctx,user,pass,invite,clientID,ip)`；
  `LoginResult{Token,Username,Role,DefaultPassword bool}`；JWT claims `{sub,role}`，TTL 走 conf。
  登录/注册成功均 `ClaimAnonSessions(ctx,username,clientID)`（UPDATE creator `anon:<cid>`→用户名）。
- `CheckQuestionQuota(ctx,v Viewer) error`（anonymous：identity 键 + `ip:`+IP 键双消费；
  user：userDaily>0 时按用户名消费）；`Remaining(ctx,v) int64`。
- `CreateInvite/ListInvites/RevokeInvite` 转发 repo；`ValidateUserPass`（3-32 字符/≥6 位）。
- `DefaultPassword`：播种口令等于 conf 注入值且用户名==admin_user 时 true。
**Verify:** sqlite 单测：播种幂等/错误口令 401 语义（NewUnauthorizedError）/收编 UPDATE 行数/
配额触顶 error 码 429/邀请码一次性/注册 IP 限频。

### Task 6: accesslog 包

**Files:** Create `internal/accesslog/accesslog.go`、`accesslog_test.go`。
**Interfaces:** `type Logger struct`；`New(db *gorm.DB) *Logger` 起批量 worker（chan 1024、
批 64、500ms flush、满则丢+计数）；`(l) Middleware() app.HandlerFunc`（非 `/api/` 前缀跳过；
`c.Next` 后记 status/latency/identity/role/XFF+RemoteAddr/UA；session_id 由 path 正则
`/api/v1/sessions/([^/]+)` 提取）；`(l) Stop(ctx)` 收尾 flush；`(l) RunCleaner(ctx,days int)`。
**Verify:** httptest 过中间件 → 查库有行且 IP/UA/identity 正确；chan 满丢弃不阻塞。

### Task 7: SessionSvc 隔离

**Files:** Modify `internal/service/session_svc.go`、Test `internal/service/session_isolation_test.go`。
**Interfaces:**
- `SetIsolation(v bool)`、`SetQuotaGate(fn func(Viewer) error)`、`SetViewerIP`不需要（IP 仅配额用）。
- `CanView(ctx,sessionID string, v Viewer) (bool,error)`：isolation off / admin → true；
  creator==v.Identity → true；其余查活跃 share（`GetSessionShareByToken` 不能用——按 sessionID
  查活跃 share 的 repo 小函数 `HasActiveSessionShare(ctx,db,sessionID)`）→ true；否则 false。
- `ListSummaries(ctx,limit,v)`：`!isolation||v.Admin()` 不过滤，否则 owner=identity。
- `Create(...,creator string, v Viewer)`：v.Anonymous() 时强制 `Thinking="off"` 且 quotaGate 先行。
  机器路径（automation/alerts/chain）传零值 Viewer。
- `InjectInput(ctx,sessionID,text,takeover,v Viewer)`：quotaGate 先行（终态续跑与排队都计一次）。
**Verify:** 单测：非属主 Get/Inject 403、admin 全见、share 持有可读、匿名 Create thinking=off、
quota 拒绝、isolation off 行为回旧。

### Task 8: IDL + hz + handler

**Files:** Create `idl/auth.thrift`、`idl/accesslog.thrift`；Modify `idl/bianque.thrift`（include+service
方法）；`make idl-gen`；Modify `biz/handler/bianque/bianque_api.go`（补体）、`common.go`
（Deps 加 `Users *service.UserSvc`、`viewerOf(c)`、`sessGuard(c,sid,countQuota) bool`）、
`biz/model/auth/auth.go`、`biz/model/accesslog/accesslog.go`（生成）。
**Endpoints:** login/register/me/password/access-logs/invites(POST,GET)。
**Guard 面（各加一行）:** GetSession、CancelSession、GetSessionEvents、InjectInput、DistillSession、
QueueList/Delete/Promote、SetSessionGoal、CancelSessionGoal、SetSessionThinking、DeleteSession、
RenameSession、CompactSession、CreateSessionShare、RevokeSessionShare；CreateSession 用
viewerOf 传 creator+Viewer。
**Verify:** `go build ./...`；curl 冒烟（mock 实例隔离端口）。

### Task 9: 装配

**Files:** Modify `run.go`（authn 之后 `h.Use(accessLogger.Middleware())`；UserSvc 构造+SeedAdmin+
注入 sessions.Isolation/QuotaGate；deps 注入；AddResource 收尾 Stop+cleaner）、`main.go`（无 mint 改动）。
**Verify:** 本地 `-env mockcheck` 式隔离端口实例冒烟：登录/列表过滤/access-logs。

### Task 10: 前端

**Files:** Modify `web/src/api/client.ts`（X-Client-ID 自动头+auth API）、Create `web/src/api/auth.ts`、
`web/src/store/authStore.ts`、`web/src/components/auth/LoginDialog.tsx`、admin 访问日志页+邀请码卡；
Modify `TopBar.tsx`（身份徽标+登录入口）、路由注册表、`web/src/types/api.ts`。
**Verify:** `pnpm vitest run`；`make console-build`。

### Task 11: e2e

**Files:** Modify `scripts/e2e-acceptance.sh`。
**Changes:** start_bianque 导出 `BQ_AUTH_ISOLATION=false`（BASE 零漂移）；AUTH 段（A24）补
login/me/register/邀请码用例；新 ISO 段（`start_bianque_at` 第三实例，isolation on + 匿名配额
`BQ_ANON_QUOTA=2` + 播种 admin）：A7x 隔离正反/403/429/收编/access-logs admin-only。
**Verify:** `make e2e` 全绿（390+N）。
