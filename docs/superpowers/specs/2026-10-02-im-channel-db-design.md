# IM 通道配置 DB 化（批次九十三）设计 spec

日期：2026-10-02 · 状态：已拍板（方案 B：独立表 + CRUD + 动态生命周期）

## 0. 背景与定位

IM 入站通道平面（批次八十二）现态：真实通道（飞书 WS）只在配置文件
`im.channels[]` 声明、启动一次性装配（run.go 组合根）、跑到进程退出；控制台
IM 页是纯只读状态面。改通道=改 yaml+重启，页面配置价值为零。

本批把通道配置迁入数据库：`bq_im_channel` 独立表单源、控制台 IM 页增删改启停、
写后 `Resync` 动态生效（不停进程拉起/停止通道）。凭证从 env 引用迁入凭证平面
（新 `lark` 凭证类型，名字直引），密钥密封纪律不破。

不做（否决留档）：
- **settings KV 式**（`bq_setting` 塞 JSON）：通道有独立生命周期（启停/test/运行
  态）与凭证引用，塞 KV 的 CRUD/校验全别扭——独立表照凭证平面/诊断链模板。
- **loopback 通道入库**：回环是调试/e2e 件，继续 conf/env 驱动（`BQ_IM_LOOPBACK=1`
  不变），DB 表只管真实通道；e2e 沙盘零波及。
- **长期 conf/DB 双源并存**：yaml `im.channels` 降级为一次性 seed 源（幂等，slug
  不存在才插），seed 后 conf 修改不再生效——单源心智。
- **删除通道级联删会话绑定**：绑定是历史留痕，通道删后绑定键永不命中即无害。

## 1. 数据模型

### 1.1 ImChannel（internal/model/models.go，表 `bq_im_channel`）

```go
type ImChannel struct {
    ID        uint      `gorm:"primaryKey" json:"id"`
    Slug      string    `gorm:"uniqueIndex;size:64" json:"slug"` // 通道实例 id（进绑定键）
    Kind      string    `gorm:"size:32" json:"kind"`             // v1=lark
    Enabled   bool      `json:"enabled"`
    Expert    string    `gorm:"size:128" json:"expert"`          // 空=自动路由
    Entry     string    `gorm:"size:64" json:"entry"`            // 缺省 incident
    Host      string    `gorm:"size:128" json:"host"`            // 缺省 localhost
    GroupRouting string `gorm:"size:16" json:"group_routing"`   // shared(缺省)|member
    CredentialRef string `gorm:"size:128" json:"credential_ref"` // 凭证平面实例名（type=lark）
    Source    string    `gorm:"size:16" json:"source"`           // conf|user
    CreatedAt time.Time `json:"created_at"`
    UpdatedAt time.Time `json:"updated_at"`
}
```

- **slug 建后不可改**（update 拒收/忽略 slug 字段）——它进会话绑定键
  `<channel>:<subject>:p2p`，改名=孤儿绑定（同 credentials「type 不可改」哲学）。
- AutoMigrate 注册 `internal/repo/open.go` migrateAll（照批次八十六 Artifact 三步法）。

### 1.2 repo（internal/repo/repo_imchannel.go）

List/Create/Update/GetBySlug/SetEnabled/Delete；slug 唯一冲突返回可判别错误。

## 2. 凭证接入（凭证平面）

- 新凭证类型 `lark`：字段 `app_id`（plain）+ `app_secret`（secret）。类型定义落
  internal/credentials schema 种子处（与 ssh/kubeconfig 同清单），seed 随专家包
  种子走（若无平台内置类型清单则 conf/代码内 seed，实施时对齐现状）。
- 通道行 `credential_ref` = 凭证实例名（名字直引先例：Automation.Cluster 校验
  kubeconfig 凭证，automation_svc.go:213）。
- 装配/Resync 时 svc 层经凭证 Store 解密取值 → `NewLarkChannel(id, appID,
  appSecret)` 直传明文（构造函数去掉 env 展开职责，lark.go:32 改签名）。密钥
  全程密封：不落 DB 明文、不落配置文件、不回前端（掩码视图同 credentials）。
- 引用校验：create/update 时凭证实例须存在、类型=lark、enabled（照 Automation
  .Cluster 校验语义）；enabled 翻转不阻塞（停止通道只提示）。

## 3. Manager 动态生命周期（internal/im/im.go，本批核心新代码）

- 保留 Register/Run（回环通道继续走）；新增：

```go
type ChannelSpec struct { // 期望态（svc 层由 DB 行 + 凭证解密值装配）
    ID string; Kind string
    Defaults ChannelDefaults
    NewChannel func() Channel // 闭包：svc 层凭证解密后构造
}
func (m *Manager) Resync(desired []ChannelSpec) error
```

- Resync 语义：锁内 diff（期望集 vs `m.chans` 在跑集）→ 锁外执行——新增/变更
  （spec 变了）= 起 goroutine 跑 `ch.Start(perChannelCtx, HandleInbound)`；
  删除/禁用 = cancel 该通道 ctx（`larkws.Client.Start(ctx)` 随 ctx 退出，
  lark.go:57 已验证）。
- **每通道独立 ctx**（`context.WithCancel(组合根 parent)`）；进程退出父 ctx 取消
  全收。`m.running` 状态照旧维护；新增 `m.specVer`（每通道快照 hash）判变更。
- 并发纪律（AGENTS.md 共享锁自锁教训）：Resync 持锁段零回调零服务调用；API→
  svc→mgr 单向无环。
- 失败显形：Start 失败/凭证缺失的通道落 `m.errs[channelID]`，`Statuses()` 带出
  `error` 字段在 UI 显形，不炸其他通道。

## 4. 服务层与 API

### 4.1 ImSvc 扩展（internal/service/im_svc.go）

- `CreateChannel/UpdateChannel/DeleteChannel/SetChannelEnabled/TestChannel`；
  写路径全量 `emitAudit`（`im_channel_created/updated/deleted/toggled/tested`，
  带 operator，照 credential_svc.go:146 模板——settings 写路径无审计是已知缺口，
  新表不留）。
- 每次写成功后调 `mgr.Resync(desiredFromDB())`（校验→落库→Resync，settings
  「先重建非法不落库」同款纪律）。
- `Channels()` 现态查询扩展：DB 行 ⊕ Manager 运行态（running/error）合并视图。

### 4.2 IDL 端点（idl/bianque.thrift + hz 生成，照 credentials）

- `POST /api/v1/im/channels/create|update|delete|enabled|test`，handler 全部
  `requireAdmin`（照 CreateCredential，bianque_api.go:813）；现有 GET
  /im/channels、/im/bindings 只读面保持不动。
- `test` = 用当前凭证实连一次飞书（token/鉴权探测）即断，返回时延或错误文案。

## 5. 兼容迁移

- **yaml 一次性 seed**：run.go 装配处先 `SyncFromConf(cfg.IM.Channels)`（幂等：
  slug 不存在才插，source=conf）；seed 时 env 凭证（app_id_env/app_secret_env）
  能展开出值 → 顺手自动建同名 lark 凭证实例（值密封入 bq_credential），通道行
  credential_ref 指向之（215 升级零操作无感迁移）；env 空 → 通道落库 disabled
  等补凭证。conf kind=loopback 维持旧装配路径不入库。
- yaml `im.channels` 注释标 legacy seed 源；conf `IMChannel` struct 保留。

## 6. 前端（web/src）

- `api/im.ts`：增 create/update/delete/setEnabled/testChannel 五个封装 +
  ImChannelStatus 扩展（enabled/credential_ref/source/error）。
- `ImView.tsx` 通道卡改造（照 CredentialsView 形态）：
  - admin：「新建通道」按钮 + 每卡 编辑/启停/删除（Modal+Form；删除 modal.confirm
    危险确认；禁用 confirmOnDisable 提示会断长连接）；凭证=下拉列 type=lark 启用
    实例（credentials API 已有 list），无凭证引导去凭证页。
  - 卡面增：enabled 态、来源 tag（conf/user）、error 显形。
  - 非 admin 维持只读；回环调试面板不动。
- 权限可见性：沿用现有页面 admin 语义（platform/adminOnly），不做新角色面。

## 7. 测试

- 单测：Resync diff 矩阵（增/停/改重启/凭证缺失显形/锁外执行）；repo CRUD 与
  slug 唯一冲突；SyncFromConf 幂等 + env 凭证搬家；UpdateChannel 拒改 slug。
- e2e 新段（A88）：admin 建 lark 通道（假凭证）→ 列表显形 → disable → enable →
  update → delete 全链 + 非 admin 写 401/403 + loopback 回归。lark 不真连
  （Start 失败显形即断言点）。

## 8. 纪律

- CGO_ENABLED=0 一切 go build/test；web 改后 console-build 与 go build 成对；
  提交 `git add <具体路径>` 禁 -A；`make architecture-check` 过闸。
