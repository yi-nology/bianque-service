# 批次九十三 · IM 通道配置 DB 化 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal**: IM 真实通道（lark）配置从 yaml 迁入 `bq_im_channel` 表，控制台 IM 页增删改启停，写后 Resync 动态生效；凭证入凭证平面（新 `lark` 类型）。

**Architecture**: 独立表 + repo + ImSvc CRUD（emitAudit）+ IDL 五端点（requireAdmin）+ im.Manager.Resync（锁内 diff 锁外 start/stop，每通道独立 ctx）。yaml `im.channels` 降级为一次性幂等 seed 源（env 凭证有值则顺手密封成凭证实例）；loopback 不入库维持旧装配。

**Tech Stack**: Go（gorm 双方言/credentials AES-GCM/hz+thrift IDL）、React+antd、bash e2e。

**Spec**: docs/superpowers/specs/2026-10-02-im-channel-db-design.md（本计划从 spec 论证，两者同读）

## Global Constraints

- 一切 go build/test 带 `CGO_ENABLED=0`（macOS SDK27 linker 坑）。
- web/ 改后 `make console-build` 与 go build **成对**（embed 进二进制）。
- 前端依赖只用 pnpm。
- 提交 `git add <具体路径>` 禁 `git add -A`；并行会话可能改文件，Edit 撞 modified-since-read 必须重读叠加。
- 依赖方向：im 包保持叶子（只依赖 repo/model）；service 可依 credentials/eventbus（先例 credential_svc.go）。
- 提交前 `make architecture-check`。

---

### Task 1: 后端核——凭证类型 + model/repo + Manager Resync（提交①）

**Files:**
- Create: `internal/credentials/defs/lark.yaml`
- Modify: `internal/model/models.go`（ImChannel struct，照 ImBinding 附近落位）
- Modify: `internal/repo/open.go`（AutoMigrate 加 `&model.ImChannel{}`）
- Create: `internal/repo/repo_imchannel.go`
- Modify: `internal/im/im.go`（ChannelSpec/Resync/状态扩展）
- Modify: `internal/im/lark.go`（NewLarkChannel 签名改直传 + Start 快速探活）
- Test: `internal/im/resync_test.go`

**Interfaces:**
- Produces: `repo.ListImChannels/CreateImChannel/UpdateImChannel/GetImChannelBySlug/DeleteImChannel/SetImChannelEnabled(ctx, db, …)`；`im.ChannelSpec{ID, Kind, Defaults, NewChannel func() Channel}`；`im.Manager.Resync(ctx context.Context, desired []ChannelSpec) error`；`im.ChannelStatus{…, Error string}`；`im.NewLarkChannel(id, appID, appSecret string)`；`im.LarkProbe(appID, appSecret string) error`。

- [ ] **Step 1: lark 凭证类型 def**（照 jumpserver.yaml 形态：app_id string required + app_secret secret required；test 走 `when` 守卫 + http 探活留 optional——真实测试由 im.LarkProbe 承担，def 内 test 可省）

```yaml
# internal/credentials/defs/lark.yaml
# 飞书自建应用凭证（批次九十三 IM 通道 DB 化）：app_id/app_secret 供通道 WS 长连接
# 与 im/v1 回投。密钥密封存储；通道经 credential_ref 名字直引本类型实例。
api_version: credential.bianque.io/v1
kind: CredentialType
metadata:
  name: lark
  title: 飞书自建应用
  maturity: experimental
  category: service
spec:
  fields:
    - name: app_id
      title: App ID
      kind: string
      required: true
      placeholder: "cli_xxxx"
    - name: app_secret
      title: App Secret
      kind: secret
  inject:
    env:
      - name: BQ_LARK_APP_ID
        value: "${app_id}"
      - name: BQ_LARK_APP_SECRET
        value: "${app_secret}"
```

- [ ] **Step 2: model + migrate + repo**

```go
// models.go（ImBinding 附近）
// ImChannel IM 入站通道配置行（批次九十三 DB 化单源；yaml im.channels 降级为
// 一次性 seed 源）。Slug=通道实例 id，进会话绑定键，建后不可改。
type ImChannel struct {
    ID        uint      `gorm:"primaryKey" json:"id"`
    Slug      string    `gorm:"uniqueIndex;size:64" json:"slug"`
    Kind      string    `gorm:"size:32" json:"kind"` // v1=lark
    Enabled   bool      `json:"enabled"`
    Expert    string    `gorm:"size:128" json:"expert"` // 空=自动路由
    Entry     string    `gorm:"size:64" json:"entry"`   // 缺省 incident
    Host      string    `gorm:"size:128" json:"host"`   // 缺省 localhost
    GroupRouting string `gorm:"size:16" json:"group_routing"` // shared|member（空=shared）
    CredentialRef string `gorm:"size:128" json:"credential_ref"` // 凭证实例名（type=lark）
    Source    string    `gorm:"size:16" json:"source"` // conf|user
    CreatedAt time.Time `json:"created_at"`
    UpdatedAt time.Time `json:"updated_at"`
}
func (ImChannel) TableName() string { return "bq_im_channel" }
```

repo_imchannel.go：`List(ctx,db)` / `GetBySlug(ctx,db,slug)`（gorm ErrRecordNotFound 透传）/ `Create(ctx,db,*ImChannel)` / `Update(ctx,db,*ImChannel)`（Save 全字段）/ `Delete(ctx,db,slug)` / `SetEnabled(ctx,db,slug,bool)`（Update 列防并发覆写）。

- [ ] **Step 3: im.Manager Resync**（im.go 重构 chans 为 map 条目）

```go
// chanEntry 运行条目：fixed=组合根 Register 的常驻通道（回环，Resync 不可摘）。
type chanEntry struct {
    ch      Channel
    fixed   bool
    spec    ChannelSpec // fixed 条目为零值
    cancel  context.CancelFunc
    running bool
    err     string
}
type ChannelSpec struct {
    ID string; Kind string; Defaults ChannelDefaults
    NewChannel func() Channel // svc 层解密凭证后构造（闭包，密钥不进 Manager）
}
```

- `Register`（loopback 用）改塞 map{fixed:true}；`Run(ctx)` 语义不变（只起 fixed）。
- `Resync(ctx, desired)`：锁内 diff——期望 slug 不在表→新起；在且 spec 快照（fmt.Sprintf("%+v", spec)）变了→cancel 旧起新；表里有而期望无→cancel 摘除；fixed 条目跳过。锁外 `go run entry(ch, ctx)`（`context.WithCancel(ctx)`；Start 返回 err 且 ctx 未取消→ 锁内写 entry.err/running=false）。per-entry spec 快照存 entry.spec。
- `Statuses()` 扩展：`ChannelStatus{ID, Kind, Running, Defaults, Error string, Fixed bool}`。
- 纪律：持锁段零回调（AGENTS.md 共享锁教训）；HandleInbound 路径不动。

- [ ] **Step 4: lark.go 改造**——`NewLarkChannel(id, appID, appSecret string)`（去 env）；`Start` 先 `LarkProbe`（POST `larkTokenURL`（var，测试可换 httptest）拿 app_access_token，非 0 code 报凭证错误快速显形）再起 WS；调用点 run.go 同步改（Task 2 一并）。

- [ ] **Step 5: resync_test.go**——fakeChannel（阻塞 Start 直到 ctx 取消）；矩阵：新增即起/摘除即停（cancel 生效）/spec 变更重启（新旧实例交替）/Start 失败 err 显形不炸他通道/fixed 条目不被 Resync 摘除。`go test ./internal/im/ -run Resync`。

- [ ] **Step 6: 提交①**——`git add internal/credentials/defs/lark.yaml internal/model/models.go internal/repo/open.go internal/repo/repo_imchannel.go internal/im/im.go internal/im/lark.go internal/im/resync_test.go`（run.go 未改前 go build 可能红——本任务内同步把 run.go 调用点改到 NewLarkChannel 新签名，一并入提交）。

### Task 2: 服务层——ImSvc CRUD + seed + 审计 + 装配（提交②）

**Files:**
- Modify: `internal/service/im_svc.go`（CRUD/SyncFromConf/Channels 合并视图/TestChannel）
- Modify: `internal/engine/eventbus/eventbus.go`（EventImChannel* 常量）
- Modify: `run.go`（装配：seed→Resync；去 conf 直装配真实通道）
- Test: `internal/service/im_svc_channel_test.go`

**Interfaces:**
- Consumes: Task 1 全部；`credentials.Store.Create/Get/DecryptFields`（先例 credential_svc.go:72）。
- Produces: `ImSvc.CreateChannel(ctx, in ChannelInput, operator string) error` / `UpdateChannel(ctx, slug, in, operator)` / `DeleteChannel(ctx, slug, operator)` / `SetChannelEnabled(ctx, slug, bool, operator)` / `TestChannel(ctx, slug) (ok bool, detail string)` / `Channels(ctx) []im.ChannelStatus`（DB⊕运行态合并）/ `SyncFromConf(ctx, channels []conf.IMChannel)`。

- [ ] **Step 1: eventbus 常量**——`EventImChannelCreated/Updated/Deleted/Toggled/Tested = "im_channel_created/…"`（eventbus.go:116 凭证组旁）。

- [ ] **Step 2: ImSvc 扩展**——构造改 `NewImSvc(db, manager, loop, creds *credentials.Store, resync func(context.Context) error)`；`resync` 由组合根闭包（读 DB 期望集→specs→mgr.Resync）；写路径统一 `apply(ctx, afterWrite)`：校验→落库→resync→emitAudit（`publishEvent(s.db, s.bus, "", "", nil, "im_channel_*", "info", payload)`，operator 入 payload，照 credential_svc.go:112）。
  - Create：slug 合法性（复用 credentials.NameRe 语义/长度 ≤64）、kind ∈ {lark}、credential_ref 必须存在+type=lark+enabled（照 automation_svc.go:213）；slug 冲突→BadRequest。
  - Update：slug 只读（req 带了且不同→BadRequest）；可改 expert/entry/host/group_routing/credential_ref/enabled。
  - Delete：通道摘除后绑定保留（spec §0 否决留档）。
  - TestChannel：GetBySlug→DecryptFields→`im.LarkProbe`，返回时延/错误文案。
  - SyncFromConf：kind=lark 且 slug 不存在才插（source=conf）；AppIDEnv/AppSecretEnv `os.Getenv` 双非空→`creds.Create(ctx,"lark","conf-"+slug,fields)`（已存在同名实例跳过）+ credential_ref 指之；env 空→Enabled=false 待补凭证。conf loopback 不入此路径。
- [ ] **Step 3: run.go 装配改造**——原 `for _, imch := range cfg.IM.Channels { case "lark": Register(...) }` 分支移除，改 `imSvc.SyncFromConf(rootCtx, cfg.IM.Channels)`；`app.GoBackground("im-channels", …Run)` 后首调 `resync(rootCtx)`；NewImSvc 传 creds store 与 resync 闭包。
- [ ] **Step 4: 单测**——sqlite tmp db（照 repo 测试惯例）：CRUD 全链/slug 冲突/Update 拒改 slug/凭证缺失拒建；SyncFromConf 幂等（二次调用不重复）+ env 空→disabled；store 用测试主密钥（照 credentials 包测试构造）。
- [ ] **Step 5: 提交②**。

### Task 3: API 面——IDL + hz + handlers（提交③）

**Files:**
- Modify: `idl/im.thrift`（类型扩展+新增 req/resp）
- Modify: `idl/bianque.thrift`（五端点声明，IM 组注记旁）
- Regen: `make idl-gen`；Modify: `biz/handler/bianque/bianque_api.go`（五 handler）
- Modify: `internal/service/im_svc.go` handler 视图若需（ImChannelStatus 加字段映射）

**Interfaces:**
- Produces: POST `/api/v1/im/channels/create|update|delete|enabled|test`（全 requireAdmin，照 bianque_api.go:813 CreateCredential）；`ImChannelStatusView` 增 `enabled/group_routing/credential_ref/source/error` 字段。

- [ ] **Step 1: im.thrift**——ImChannelStatusView 加 `7: bool enabled / 8: string group_routing / 9: string credential_ref / 10: string source / 11: string error`；新增：

```thrift
struct ImChannelSaveReq {
    1: required string slug (api.json="slug")
    2: required string kind (api.json="kind")
    3: required bool enabled (api.json="enabled")
    4: string expert (api.json="expert")
    5: string entry (api.json="entry")
    6: string host (api.json="host")
    7: string group_routing (api.json="group_routing")
    8: string credential_ref (api.json="credential_ref")
}
struct ImChannelSlugReq { 1: required string slug (api.json="slug") }
struct ImChannelEnabledReq { 1: required string slug (api.json="slug"); 2: required bool enabled (api.json="enabled") }
struct ImChannelTestView { 1: bool ok (api.json="ok"); 2: string detail (api.json="detail") }
```

- [ ] **Step 2: bianque.thrift** IM 组五方法（create/update 带 SaveReq，delete 带 SlugReq，enabled 带 EnabledReq，test 带 SlugReq 返回 ImChannelTestView）→ `make idl-gen`（hz update 增量，handler 体不覆盖）。
- [ ] **Step 3: handlers**——五函数：`requireAdmin` 首行→bindReq→deps.IM.*→mw.SuccessResp/Fail；ListImChannels 扩展新字段映射。`operatorOf(c)` 取操作者（先例 bianque_api.go:321）。
- [ ] **Step 4: go build + 提交③**。

### Task 4: 前端——api + ImView 通道管理（提交④）

**Files:**
- Modify: `web/src/api/im.ts`（五封装 + 类型扩展）
- Modify: `web/src/components/im/ImView.tsx`（卡改管理面）
- Create: `web/src/components/im/ImChannelFormModal.tsx`
- Test: `web/src/components/im/ImView.test.tsx`（存量，同步更新）

**Interfaces:**
- Consumes: Task 3 端点；`listCredentials`（web/src/api/credentials.ts，按 type=lark 过滤启用实例）。
- Produces: UI——新建/编辑 Modal（slug 编辑态禁用、kind 固定 lark、凭证下拉、group_routing Select shared|member）、启停 Popconfirm/confirmOnDisable、删除 modal.confirm、测试按钮显形 detail、error/run 态、来源 tag（conf/user）。

- [ ] **Step 1: api/im.ts**——`ImChannelStatus` 加 `enabled/group_routing/credential_ref/source/error`；`createImChannel/updateImChannel/deleteImChannel/setImChannelEnabled/testImChannel` 薄封装（get/post，照 credentials.ts）。
- [ ] **Step 2: ImChannelFormModal**——antd `Modal+Form`（照 CredentialFormModal.tsx 形态）：编辑态 slug Input disabled；credential_ref Select options 来自 type=lark 启用凭证（无实例时空态文案引导去凭证页）；kind 固定 lark 不暴露；entry 缺省 incident、host 缺省 localhost、group_routing 缺省 shared。
- [ ] **Step 3: ImView.tsx**——通道卡升级（数据仍 GET /im/channels 合并视图）：状态 tag（运行中绿/已停灰/失败红+err Tooltip）、enabled Switch（confirmOnDisable 文案「停用将断开长连接」）、编辑/测试/删除（modal.confirm 危险态）操作区；卡区右上「新建通道」；回环调试面不动；非 admin 页面本身 platform/adminOnly 不另做角色分支（与现状一致）。
- [ ] **Step 4: web 测试更新 + `pnpm test`（web/src/components/im/ImView.test.tsx 存量断言同步）→ `make console-build` → go build（成对）→ 提交④。**

### Task 5: e2e A88 段 + 全量回归（提交⑤）

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（A88 段，端口 8967，A84 段后插）

- [ ] **Step 1: A88 段**（`start_bianque_at 8967 local "BQ_IM_LOOPBACK=1"`，auth 关语义同 A84 直 curl）：
  1. 初态：`/api/v1/im/channels` 仅 loopback（无 DB 通道）。
  2. 建凭证：POST `/api/v1/credentials/create` `{type:lark,name:e2e-lark,fields:{app_id:cli-e2e,app_secret:sec-e2e}}`（照脚本内既有 credentials 调用形态）。
  3. 建通道：POST `/im/channels/create` `{slug:lark-e2e,kind:lark,enabled:true,credential_ref:e2e-lark}` → ok；列表显形 `id=lark-e2e, enabled:true, source:user`。
  4. 失败显形：假凭证 → 轮询该通道 `error` 非空（LarkProbe 快速失败，≤30s），且 loopback 不受影响仍 running。
  5. disable → `enabled:false` 且 error 清空/running false；enable → enabled:true。
  6. update（host 改 h-e2e）→ 列表 host=h-e2e。
  7. test 端点 → ok:false 且 detail 非空（假凭证探活失败即预期）。
  8. delete → 列表无 lark-e2e；重名重建可行（slug 释放）。
  9. loopback 回归：inject 一发 outbox 有回执。
  10. 审计留痕：sqlite `bq_event` 有 `im_channel_created`（type 前缀可查）。
- [ ] **Step 2: `bash -n` → 全量跑**（BQ_E2E_PORT 选 8967 段无冲突；非 TTY 安静模式，断言细节查 /tmp/bianque-e2e-<port>-assert.log）。
- [ ] **Step 3: 提交⑤**。
