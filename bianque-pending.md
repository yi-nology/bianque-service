# bianque 待办清单

> 本文只保留**未完成**事项。已完成批次见 [`CHANGELOG.md`](CHANGELOG.md)。
> 计划基准：`docs/PHASE3_PLAN.md`｜完成度门禁：`docs/DONE_CHECKLIST.md`。
> 红线（不回退即通过）：执行单点边、token 一次性、超时 deny by default、巡检/注入零执行、L4 双确认。

## 门禁速查

```bash
make check          # gofmt + vet + race + cover-gate
make e2e            # A 用例一键验收（mock）
BQ_E2E_PORT=8950 make e2e   # 端口可配，避并行实例
make build-console
make release-standalone
BQ_PG_DSN=postgres://... go test ./internal/repo ./internal/cluster -count=1  # PG 方言 + lease
```

## 开放项（按优先级）

### P0 · 生产闭环（对外前必收）

| 项 | 现状 | 验收 |
|---|---|---|
| 真机交付验收记录 | systemd + DEPLOY.md 已备；缺目标 Linux 上 A1/A12/A16 + RSS&lt;150MB 记录 | 目标机跑一遍 e2e 并贴记录 |
| 四工具实弹绑定 | file/config/package/system_manager 治理就绪；RealRun 主路径仍是 shell_execute | kyaiops-tools `_safety_gate` 分级 + 目标机复验 |
| 双副本审批**进程级**实弹 | 语义已由单测锁住（`approval_dual_replica_test.go`：A 决策 B 核销 / secret 漂移拒绝 / 并发恰一成功）；缺真双进程+PG 实弹记录 | 两副本 + 共享 PG + 相同 `BQ_APPROVAL_SECRET` |
| 真实 IM 联调 | 结构已落地，缺真实 webhook 收卡/深链/状态卡记录 | 企微/钉钉/飞书各一次 |

### P1 · 架构与工程

| 项 | 现状 | 备注 |
|---|---|---|
| MCP HTTP 化 | conf 无 `url` 字段；stdio 多 agent 共享阻塞 | agentkit `ServerConfig.URL` 已支持；注意 terminal-assistant confirm_token 进程内存 → 单实例 |
| scriptvalidate 绕过面 | 正则黑名单可被旗标换序/引号/变量间接绕过 | 定位为第二层；主防线在 server safety 门（待实弹） |
| e2e shellcheck | 脚本工程性仍一般（sqlite3/python3 依赖、pkill 按进程名） | 可选 |
| 前端 eslint | vitest 已接；lint 未接 | 可选 |
| 知识检索 API + 控制台知识页 | 仅 agent 工具可用 | 随 K2 |
| Milvus 可插拔 | 零代码 | 案例量 &gt;500 再启 |
| octopus 模板渲染 | raw 透传已通 | Phase④ |

### P2 · 平台扩展

| 项 | 备注 |
|---|---|
| P6 专家按需落地（14 域） | 路由表已就位；三步注册见 `docs/ROUTING_DESIGN.md` |
| 真双进程跨副本 running 恢复实弹 | 代码已有两档阈值（本副本 10m / 他副本死主 30m）；缺双进程杀主实测记录 |

## 本轮已收口（2026-09-10 · 五项工程整改）

| 项 | 结果 |
|---|---|
| agentkit 本地 replace | 升级 **v0.8.4** 并删除 `replace => ../lacus/agentkit`，clone 即可构建 |
| 核心上帝对象拆分 | `scheduler.go` 1323→378（dialogue/usage/steps/flows/plan/recovery）；`report.go` 948→42 hub（types/repair/validate/render） |
| 跨副本死主恢复 | `RecoverInterrupted` 扫全部 running；他副本 owner 静默 &gt;30m 收敛（此前永久搁浅） |
| 测试补齐 | repo 恢复/认领/LastEventAt 回归；双副本审批三语义；PGLeaseStore（`BQ_PG_DSN` 门控） |
| e2e 工程性 | `BQ_E2E_PORT`/`BQ_E2E_AUTH_PORT` + `wait_health`/`wait_approval` 轮询；conf 新增 `BQ_SERVER_PORT` |

## 归档说明

2026-09-08～09 的三轮整改明细（双跑竞态、审批身份、事件管道、取消时序、审计脱敏等）见 `CHANGELOG.md` 对应批次；本文不再重复已勾选项。
