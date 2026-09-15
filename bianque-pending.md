# bianque 待办清单

> 本文只保留**未完成**事项。已完成批次见 [`CHANGELOG.md`](CHANGELOG.md)。
> 架构全库走读（分层/调用链/不变式/张力点）：[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)。
> 红线（不回退即通过）：执行单点边、token 一次性、超时 deny by default、巡检/注入零执行、L4 双确认。

## 门禁速查

```bash
make check          # gofmt + vet + race + cover-gate
make e2e            # A 用例一键验收（mock）；必设 BQ_E2E_PORT=89xx 隔离端口
BQ_E2E_PORT=8950 make e2e
make build-console
make release-standalone
BQ_PG_DSN=postgres://... go test ./internal/repo ./internal/cluster -count=1  # PG 方言 + lease
```

## 开放项（按优先级，2026-09-15 批次十八后刷新）

### P0 · 生产闭环（对外前必收）

| 项 | 现状 | 验收 |
|---|---|---|
| 真机交付验收记录 | systemd + DEPLOY.md 已备；缺目标 Linux 上 A1/A12/A16 + RSS<150MB 记录 | 目标机跑一遍 e2e 并贴记录 |
| 四工具实弹绑定 | file/config/package/system_manager 治理就绪；RealRun 主路径仍是 shell_execute | bianque-tools `_safety_gate` 分级 + 目标机复验 |
| 双副本审批**进程级**实弹 | 语义已由单测锁住（approval_dual_replica_test：A 决策 B 核销 / secret 漂移拒绝 / 并发恰一成功） | 两副本 + 共享 PG + 相同 BQ_APPROVAL_SECRET |
| 真实 IM 联调 | 结构已落地；`approval.require_separate_approver`（审批人≠提审人）已备，联调时一并验证 | 企微/钉钉/飞书各一次 |

### P1 · 架构与工程

| 项 | 现状 | 备注 |
|---|---|---|
| 身份守卫/OTel 真实模式实弹 | mock 全验；真实 LLM 下轮次/call_id/并行工具换位未实弹 | ubuntu-lab 一次实弹关账 |
| aiops-uplift A5/A7 拍板 | A1-A4、A6 已落地；A5 datasources（工具面 server 已在 catalog）/A7 k8s-pack 待立项 | 收窄一期：Prometheus/Alertmanager/夜莺只读 |
| scriptvalidate 绕过面 | 正则黑名单可被旗标换序/引号/变量间接绕过 | 定位第二层；主防线在 server safety 门（待实弹） |
| e2e 稳定性 | A28 计时竞态间歇假失败；A55 夹具靠 critical 凑合并桶 | flaky 侵蚀 300-PASS 信号信任度 |
| SSE 跨副本 1s 延迟窗 | 进程内总线只覆盖本副本，跨副本靠 PG 轮询补 | 审批等待无感；实时观感有损，暂接受 |
| identity-watch 有损面 | 工具身份违规 IM 推送同走有损总线（违规已落库+指标，仅推送可丢） | 需要时复制 outcome 兜底模式 |
| 知识检索 API + 控制台知识页 | 仅 agent 工具可用 | 随 K2 |
| Milvus 可插拔 | 零代码 | 案例量 >500 再启 |

### P2 · 平台扩展

| 项 | 备注 |
|---|---|
| P6 专家按需落地（14 域） | 路由表已就位；三步注册见 docs/ROUTING_DESIGN.md |
| 真双进程跨副本 running 恢复实弹 | 两档阈值已有（本副本 10m/他副本死主 30m）；缺双进程杀主实测记录 |
| HandleTask 阻塞模型演进 | 每会话 goroutine + AwaitDecision 阻塞；规模上量后改「状态机暂停+事件驱动续跑」 |

### 已明确不做/暂缓（避免重复评估）

- 收尾竞态守卫下沉 agentkit：单一实现不满足复制判据（批次十七复评，继续暂缓）。
- MCP HTTP 化：`mcpclient.BuildServerConfig` 已支持 url + headers（$ENV 展开），项已闭。
- FR-12 推送带根因 / 总线丢弃计数接 metrics：批次十八已修。

## 归档说明

2026-09-08～09-15 各批次明细见 `CHANGELOG.md` 对应条目；本文不再重复已勾选项。
