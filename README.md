# bianque（扁鹊）· 麒麟智能运维多智能体平台

基于 **agentkit + ekit + Hertz + Eino** 的运维多智能体引擎，取代 OpenCode 版 `kyaiops-agents`。
望闻问切——采集、判读、根因、方案；治理前置，权限即拓扑。

- 设计文档：[`docs/PHASE1_PLAN.md`](docs/PHASE1_PLAN.md)（v1.3，双模式设计）｜Phase③：[`docs/PHASE3_PLAN.md`](docs/PHASE3_PLAN.md)
- 完成度检查：[`docs/DONE_CHECKLIST.md`](docs/DONE_CHECKLIST.md)（9 维 gate）｜待办：[`bianque-pending.md`](bianque-pending.md)

## 快速开始（standalone，零外部依赖）

```bash
# 单测 / 门禁
GONOSUMCHECK=git.enjoye.top/* go test ./... -count=1
make check

# mock 模式启动（不花 LLM 钱；意图走关键词表，agent 回复为占位报告）
BQ_LLM_MOCK=1 go run . -env local

# 实弹：真实 LLM（key 走 env 注入，名字由 etc/config-local.yaml 的 llm.api_key_env 决定）
export OPENAI_API_KEY=sk-...
go run . -env local
```

控制台（React + antd，默认构建回退单文件页）：

```bash
make build-console        # pnpm 构建 web/ 并嵌入二进制（console-build = pnpm --frozen-lockfile + vite build）
./bin/bianque -env local  # 打开 http://127.0.0.1:8900/console
```

开发热更：`cd web && pnpm dev`（vite :5173，`/api` 代理到 :8900）。

## API 速览（统一响应 `{code,data,message,trace_id}`）

```bash
# 创建会话（报障入口）
curl -X POST :8900/api/v1/sessions -d '{"entry":"incident","input":"内存OOM，帮我检查","host":"localhost"}'

# 会话详情（状态机 + 环节树） / SSE 事件流（断线续看 ?after=<event_id>，历史回放含 payload）
curl :8900/api/v1/sessions/<sid>
curl -N :8900/api/v1/sessions/<sid>/events

# 审批（治理闸门：批准才执行；30min 超时 deny by default；L4 需双确认短语）
curl :8900/api/v1/approvals/<aid>
curl -X POST :8900/api/v1/approvals/<aid>/decide -d '{"decision":"approved","operator":"me"}'

# 案例最终报告（Markdown） / Prometheus 指标（会话/审批/LLM tokens）
curl :8900/api/v1/cases/<case_id>/report
curl :8900/metrics
```

## 双运行模式

| 模式 | 存储 | 定时任务 | 依赖 | 状态 |
|---|---|---|---|---|
| `standalone`（默认） | SQLite（glebarez 纯 Go，无 CGO） | 进程内 | **零依赖**，单文件交叉编译麒麟 arm64/amd64 | **已实现** |
| `cluster` | PostgreSQL | timertask RedisBackend + distlock | PG / Redis / NATS（可选）/ worker 选主 | **Phase③ 已实现**（C1/C2 实弹通过；双副本审批语义实弹记录待补） |

## Phase③ 已落地能力（详见 [`docs/PHASE3_PLAN.md`](docs/PHASE3_PLAN.md) 与 [`bianque-pending.md`](bianque-pending.md)）

| 能力 | 说明 |
|---|---|
| Web 控制台 | 会话列表/环节树/SSE 实时进度/审批卡片（L4 短语框）/报告渲染/多轮续跑/决策深链（`/console#approval=<id>`） |
| 集群底座 | PG 主存储 + 选主（worker 拉起语义）+ NATS 事件外发 + JWT 鉴权（`bianque -mint <user>`） |
| 审批通知 | IM 卡片推送（wecom/dingtalk/feishu/raw 四通道，octopus 走 raw）+ 决策回链；快速通道（低风险短超时档，缺省关，超时仍 deny by default） |
| 知识飞轮 | 会话成功后自动归档 `knowledge/cases/`，rag.Rescan 增量索引 |
| 可观测 | obsx stage 贯穿 + `/metrics`（会话/审批/LLM tokens 指标，事件订阅驱动零侵入）+ 日志脱敏（logredact） |
| 执行面灰度 | file/config/package/system_manager 四工具治理就绪（评审文档 + 灾难黑名单 + 用例；实弹绑定待麒麟机） |
| 审批中断恢复 | 周期扫描搁浅会话：approved 未核销重入执行；expired/rejected 按 deny by default 收敛（多副本安全） |

## 目录速览

```
internal/
├── engine/        # 编排引擎核心（协议/派发守卫/运行时/调度器/状态机/事件总线/执行器）
├── agents/        # agent 声明式定义（defs/*.yaml + agents.yaml 路由表）+ prompt 资产（go:embed）
├── llm/           # 模型链路由（缺省快链 + 强模型前缀链）+ mock 桩
├── service/       # 审批闸门（含 IM 推送/快速通道）+ 会话管理
├── repo/          # GORM（SQLite / PostgreSQL 双方言）
├── handlers/      # Hertz 薄封装 + SSE
├── auth/          # JWT 鉴权（console/metrics 匿名前缀放行）
├── metrics/       # Prometheus 指标（事件订阅驱动）
├── logredact/     # 日志脱敏（URL 凭据/键值对/Bearer 打码）
├── console/       # 控制台页面伺服（embedded_console 嵌入 web/dist，缺省回退单文件页）
└── conf/          # 配置
web/               # React 控制台源码（pnpm + vite + antd）
```

## 治理铁律（不可绕过，测试钉住）

1. 执行单点：`workflow/heal-execute` 仅 `compliance/change-control` 审批后可达（`dispatch` 治理双断言）。
2. 执行类动作 `requires_approval` 恒 true（`protocol.Validate` 拦截 + approval_subject 强化）。
3. 审批凭据一次性核销（`decide_token`），超时 deny by default（快速通道只改超时档，不改语义）。
4. L4 高危变更双确认：两次批准均须精确携带确认短语（`确认执行 <request_type>`）。
5. 真执行逐步骤原样执行已批准方案；非命令形态步骤 fail-fast 拒绝（杜绝"假成功"）。
6. 中断恢复不改治理语义：仅重入"已批准未核销"的执行；终态审批按 deny by default 收敛。
