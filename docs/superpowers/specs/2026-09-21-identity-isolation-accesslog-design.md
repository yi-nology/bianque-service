# spec：身份登录 + 会话数据隔离 + 行为日志 + 匿名限额 + 邀请码注册

日期：2026-09-21 ｜ 状态：已拍板（8 项决策按推荐落定） ｜ 批次：三十七

## 0. 背景与目标

控制台当下是「单演员」面：JWT 层已有但 token 只能 CLI 手工 mint，无用户概念、无角色；
会话全员可见（`SessionSvc.ListSummaries` 无过滤）；无 HTTP 访问行为日志（现有 `/api/v1/audit`
只是凭证操作审计）。目标：

1. 简易登录：用户名密码 → JWT（带 role），admin 全见，普通用户仅见自己。
2. 会话数据隔离：按归属隔离，除非分享（token 链接）否则他人不可见；匿名可用。
3. 行为日志：访问 IP / 行为 / 记录统一落库，admin 可查。
4. 匿名限额：控 token 消耗，匿名按天限量；匿名会话强制走快档。
5. 受控注册：邀请码制，注册即收编匿名会话。

## 1. 身份模型

三种身份态，统一 `viewer = (identity, role)`：

| 身份态 | identity | role | 可见范围 | 配额 |
|---|---|---|---|---|
| 匿名（默认可用） | `anon:<client_id>`（无 client_id 时 `anon:ip:<ip>`） | anonymous | 仅自己创建的会话 | 5 问/天 + IP 层 30 问/天；强制 fast 档 |
| 登录用户 | 用户名 | user | 仅自己创建的会话 | `user_quota.daily` 默认 0=不限 |
| admin | 用户名 | admin | 所有人会话 + 访问日志/邀请码管理 | 不限 |

- 匿名锚定：前端生成 UUID 存 localStorage，每请求带 `X-Client-ID` 头。
- 匿名会话收编：登录/注册成功时按 client_id 把 `creator='anon:<cid>'` 的会话一次性
  UPDATE 成用户名（试用→注册，会话带走）。
- 存量/系统会话（creator 空 / `automation:<id>` / `alerts:webhook`）：仅 admin 可见。
- 旧 token 无 role claim：降级 admin（CLI mint 本为运维本人）。
- admin 播种：启动时用户表为空则按 `auth.admin_user/admin_password`（env
  `BQ_ADMIN_USER/BQ_ADMIN_PASSWORD`）建 admin，缺省 `admin/admin`，登录响应带
  `default_password:true` 标记提示改密。

## 2. 决策记录（8 项）

1. admin 来源：环境变量播种 + 默认 admin/admin + 改密端点。
2. `auth.isolation` 默认 true；off=维持现状全可见；与 `auth.enabled`（强制登录）独立。
3. 隔离范围一期仅会话域；凭证/链/自动化/主机等平台资源全员可见。
4. 越权返回 403（诚实，不防枚举）。
5. 匿名配额 5 问/天（client_id 键）+ 30 问/天（IP 键），可配，0=关。
6. 匿名会话 `Create` 时强制 `thinking=off`（走 fast 档）。
7. 注册走邀请码（一次性、可作废），admin 控制台生成；注册端点按 IP 限 5 次/天。
8. user 配额开关预留默认不限。

## 3. 数据模型（四张新表，bq_session 零改动）

- `bq_user`：username(uniqueIndex) / pwd_hash(bcrypt) / role(admin|user) /
  disabled_at / last_login_at。
- `bq_invite_code`：code(uniqueIndex) / created_by / used_by / used_at / revoked_at。
- `bq_quota_usage`：identity / day / used，uniqueIndex(identity,day)；扣减用单条
  条件 UPDATE（`SET used=used+1 WHERE used<limit`，0 行=触顶；无行则
  ON CONFLICT DO NOTHING 插入后重试）——沿用锚点 CAS 并发套路，双方言通用，
  重启不丢、删会话不返还。
- `bq_access_log`：ts(index) / ip(XFF 首跳) / remote_ip(直连，两列并记防
  XFF 伪造误导) / identity(index) / role / method / path(index) /
  session_id(从 path 提取,index) / status / latency_ms / user_agent。
  **不记请求体**（凭证面脱敏红线）。/health /ping /metrics /assets /console 不记。

## 4. 协议

| 端点 | 鉴权 | 说明 |
|---|---|---|
| POST /api/v1/auth/login | 匿名豁免 | {username,password,client_id} → {token,username,role,default_password}，收编 |
| POST /api/v1/auth/register | 匿名豁免 | {username,password,invite_code,client_id} → 同上，role=user |
| GET /api/v1/auth/me | 任意 | 当前 viewer + 匿名时附 remaining |
| POST /api/v1/auth/password | 登录态 | {old,new} |
| GET /api/v1/access-logs | admin | identity/ip/path 前缀筛选 + limit/offset |
| POST /api/v1/invites | admin | 生成邀请码 |
| GET /api/v1/invites | admin | 列表 |

计量口径：一次提问 = 一次 `CreateSession` 或一次 `InjectInput`（排队入队时计数，
`QueuePromote` 是同题续派不重复计）；取消/失败照扣；自动化/告警系统身份不受限。
429 + 明确文案（引导登录）。

## 5. 后端改造点

- `internal/auth`：`Viewer(c)` → (identity, role) 统一解析；enabled=false 时
  有 Bearer 也解析（失败宽容降级匿名）；匿名豁免表追加 `/api/v1/auth/login`
  `/api/v1/auth/register` `/api/v1/shares/`。
- 新 `internal/repo/repo_user.go`（user/invite/quota 存取）、
  `internal/service/user_svc.go`（login/register/me/改密/播种/收编/CAS 扣额）。
- 新 `internal/accesslog`：hertz 中间件（auth 之后挂，读 viewer）+ 带缓冲
  channel 的异步批量落库 worker（写满丢弃并计数）+ 按天清扫
  （`access_log.retention_days` 默认 30）。
- `internal/service/session_svc.go`：各方法加 viewer 参数；`canView`
  （admin 恒真 / identity==creator / 其余 403）；`ListSummaries` 过滤；
  匿名 Create 强制 thinking=off；配额检查在 Create/InjectInput 入口。
- IDL 新域 `idl/auth.thrift`、`idl/accesslog.thrift`，make idl-gen 追加生成。
- conf：`auth.isolation/admin_user/admin_password/anon_quota/user_quota` +
  `access_log.enabled/retention_days`。
- main 装配：播种 admin、起 accesslog worker+清扫、关闭时 flush。

## 6. 前端改造点

- `client.ts`：自动附 `X-Client-ID`；login/register/me/logout API；401 全局框保留。
- store 加 auth slice（identity/role/remaining）；TopBar 身份徽标（匿名剩余额度/
  用户名/ADMIN）+ 登录/退出。
- 登录对话框：登录/注册双 tab（注册含邀请码栏）。
- admin 新页：访问日志（时间/IP/身份/行为/状态/耗时+筛选）；邀请码卡
  （生成+列表）。走 routes.ts 注册表与 useListResource 惯例。

## 7. e2e

- 既有 390 条：helper 统一带 admin Bearer（`-mint` 一枚），可见性语义与现状
  等价（admin 全见），断言零漂移。
- 新增：隔离正反（anon A 建 → anon B 403/列表不可见 → admin 可见）、配额
  触顶 429 与登录豁免、收编、邀请码生命周期、注册 IP 限频、access-logs
  admin-only、默认口令改密。

## 8. 风险与既知取舍

- XFF 可伪造：ip 键配额与行为日志 ip 列均可被伪造绕/污——匿名档够用，
  对抗升级即该登录；remote_ip 并记保底。
- SSE 长连接的行为日志在连接结束时才落（status/latency 巨大）：一期接受，
  path 可辨识 `/events`。
- 215 升级后普通匿名用户看不到存量会话（归 admin）：发版说明。
- 存量 CLI mint token 无 role claim → admin，写进发版说明。
