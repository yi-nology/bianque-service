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

## 开放项（按优先级，2026-09-16 批次十九后刷新）

### P0 · 生产闭环（对外前必收）

| 项 | 现状 | 验收 |
|---|---|---|
| 真机交付验收记录 | systemd + DEPLOY.md 已备；缺目标 Linux 上 A1/A12/A16 + RSS<150MB 记录 | 目标机跑一遍 e2e 并贴记录 |
| 四工具实弹绑定 | file/config/package/system_manager 治理就绪；RealRun 主路径仍是 shell_execute | bianque-tools `_safety_gate` 分级 + 目标机复验 |
| 双副本审批**进程级**实弹 | ✅ 2026-09-16 完成（docker PG+Redis 双副本：x7 编排建单→y7 跨副本决策→x7 核销→真执行全 succeeded） | 闭环；真实部署复跑一次即可 |
| 真实 IM 联调 | 卡片形状已验（本地接收器实收企微 markdown 卡+console 深链）；缺真实企微/钉钉/飞书收卡。2026-09-19 增手工会话终态报告卡（`notify.session_reports` 缺省开，failed/succeeded/needs_review 推、cancelled 静默，单测钉住） | 各渠道一次真实收卡（含终态报告卡） |
| 诊断质量金标准评测 | ✅ 2026-09-19 首轮跑完并打分（20/20 succeeded，mimo-v2.5-pro）：**总分 100/120，路由 17/20**，满分条 8。诚实降级全线达标。**P1 缺陷：两类上下文装配丢输入**——① fault chain 合议层 3/7 偶发丢 expert_reports[]（mem-oom/zabbix/systemd-crash，port-conflict/log-flood/patrol 正常）；② 员工直派丢用户输入 1/20（redis-slow 零采集）。mock 夹具（BQ_MOCK_VERDICT/PLAN）恰好掩盖两条路径。明细见 scripts/eval-golden/score.md | 复现定位丢输入根因（ReAct/artifacts 装配）+ 后续轮次对照基线回归 |
| 宽故障词劫持 oo 员工直派 | 含「排查」的报障工单一律进 fault_chain（P0/P1 守门高于 P6 员工关键词）——oo 员工在报障语境基本不可直派；首轮评测 4/20 如此 | 待拍板：收窄故障词表 / 报障语境消歧后放行员工域（与 [[bianque-expert-routing-v2]] 方案B 同族） |

### P1 · 架构与工程

| 项 | 现状 | 备注 |
|---|---|---|
| ~~bianque-tools 版本化发布~~ | ✅ **2026-09-19 由 monorepo 合并取代（关账）**：tools 整树并入主仓 `tools/`（同模块，无 replace/第二仓），fresh clone 即完整可构建；`make tools-dist` 构建工具面，`tools-test` 随主门禁；对拍基线真相源子集随仓（tools/aiops-tools）。原 lacus/bianque-tools 仓保留作历史存档（37 文件未提交改动已吸收进 tools/，勿再在旧仓演进） | 后续若需独立发布再从 tools/ 拆分 |
| 身份守卫/OTel 实弹收尾 | 正路径已验（真 LLM 调 use_skill 零违规）；OTLP 导出已验（otelcol 22 spans） | 剩：守卫违规负路径真实触发、OTLP 接后端长期观测 |
| k8sgpt sidecar 常驻化 | nohup 会被环境回收——需 launchd/systemd 单元 | 命令行见 docs/examples/k8s-pack/README.md §1 |
| scriptvalidate 绕过面 | 正则黑名单可被旗标换序/引号/变量间接绕过 | 定位第二层；主防线在 server safety 门（待实弹） |
| SSE 跨副本 1s 延迟窗 | 进程内总线只覆盖本副本，跨副本靠 PG 轮询补 | 审批等待无感；实时观感有损，暂接受 |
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
- FR-12 推送带根因 / 总线丢弃计数接 metrics / 通知兜底（outcome + identity 双向）：
  批次十八/十九已修。
- A5/A7 立项：批次十九已实施（含真实模式实弹），见 CHANGELOG。

## 归档说明

2026-09-08～09-16 各批次明细见 `CHANGELOG.md` 对应条目；本文不再重复已勾选项。
