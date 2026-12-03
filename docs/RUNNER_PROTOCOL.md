# 执行机器（Runner）登记与心跳协议（M3-A）

> 依据：`docs/superpowers/specs/2026-12-02-loopforge-full-lifecycle-design.md` §5.1 / §5A.6。
> 批次口径：M3-A 只交付「登记 + 心跳 + 负载 + 自动分配选择」；run 派发/回传通道随 M3-B 接线
> （上游 runtime 执行机接缝 issue #67 已闭环）。

## 1. 机器三态

| kind | 语义 | 必填 | 自动分配优先级 |
|---|---|---|---|
| `project` | 项目共享机器 | `team_id` | 1（优先） |
| `platform` | 平台托管机器（43 等） | — | 2（回退） |
| `personal` | 个人绑定机器 | `owner`（缺省=创建者） | 3 |

## 2. 管理面（admin-only）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/runners` | 名册（在线态服务端派生） |
| POST | `/api/v1/runners` | 登记；响应含**一次性明文令牌**（库内只存 sha256） |
| POST | `/api/v1/runners/:id/update` | 改名 / 并发上限 / 自动分配 / 启停 |
| POST | `/api/v1/runners/:id/delete` | 删除（机器随即无法心跳） |

## 3. 机器面心跳（dial-out）

```
POST /api/v1/runner/heartbeat
Authorization: Bearer <一次性明文令牌>
{"load_running": 2}
```

- 建议 30s 一次；`last_seen_at` 落库为在线判定事实源。
- **离线判定 = 90s 无心跳**（`model.RunnerOfflineAfter`，DB 时间戳派生，无 pod 内存态）。
- 令牌 sha256 比对；机器被停用 → 403；令牌不存在/机器已删 → 401（同文案，不泄露差异）。

## 4. 自动分配（service.PickForRun）

候选 = `enabled && auto_assign && online && (limit=0 || load<limit)`；排序 =
`kind 优先级（project→platform→personal）` → 负载比 `load/limit` 升序（limit=0 视为 0.5 中性）
→ `runner_id` 升序。无候选返回 nil，调用方回落本机执行——**M3-A 不改变单机产线行为**。

## 5. 安全边界

- 登记面仅管理员；RLS 形状 `admin-only`（`bq_runner` 已登记 `docs/tenant_tables.txt`）。
- 令牌只在创建响应出现一次；丢失需删除机器后重新登记（无「重置令牌」面，避免旧令牌残留）。
- Runner 侧信任模型（M3-B 接线时落地）：只读拉任务、不反向开放控制面能力；凭据按 run 级
  子集下发（接批736 语义）；动作审计回传落 `bq_audit`。

## 6. M3-A 验收

- `go test ./internal/service/runner`：登记/令牌一次性/心跳在线态/优先级与容量回退/离线剔除/权限守卫。
- `biz/handler/bianque` 契约：路由注册 + 手写 activity 路由保护（idl-gen 后自动闸）。
- 前端 `RunnersView`：名册/一次性令牌弹窗/开关落 update/失败 ErrorState。
- 架构门禁：`archcheck`（tenant_gate 含 `bq_runner`）、`tenantpolicy` 清单一致性、`guardcheck`。