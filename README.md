# bianque（扁鹊）· 麒麟智能运维多智能体平台

基于 **agentkit + ekit + Hertz + Eino** 的运维多智能体引擎，取代 OpenCode 版 `kyaiops-agents`。
望闻问切——采集、判读、根因、方案；治理前置，权限即拓扑。

- 设计文档：[`docs/PHASE1_PLAN.md`](docs/PHASE1_PLAN.md)（v1.3，双模式设计）
- 完成度检查：[`docs/DONE_CHECKLIST.md`](docs/DONE_CHECKLIST.md)（9 维 gate）

## 快速开始（standalone，零外部依赖）

```bash
# 单测 / 门禁
GONOSUMCHECK=git.enjoye.top/* go test ./... -count=1
make check

# mock 模式启动（不花 LLM 钱；意图走关键词表，agent 回复为占位报告）
BQ_LLM_MOCK=1 go run . -env local

# 实弹：配置百炼 Key + 本机部署 kyaiops-tools（etc/config-local.yaml 的 mcp.ask-ops.enabled=true）
export BAILIAN_API_KEY=sk-...
go run . -env local
```

## API 速览（统一响应 `{code,data,message,trace_id}`）

```bash
# 创建会话（报障入口）
curl -X POST :8900/api/v1/sessions -d '{"entry":"incident","input":"内存OOM，帮我检查","host":"localhost"}'

# 会话详情（状态机 + 环节树） / SSE 事件流（断线续看 ?after=<event_id>）
curl :8900/api/v1/sessions/<sid>
curl -N :8900/api/v1/sessions/<sid>/events

# 审批（治理闸门：批准才执行；30min 超时 deny by default）
curl :8900/api/v1/approvals/<aid>
curl -X POST :8900/api/v1/approvals/<aid>/decide -d '{"decision":"approved","operator":"me"}'

# 案例最终报告（Markdown）
curl :8900/api/v1/cases/<case_id>/report
```

## 双运行模式

| 模式 | 存储 | 定时任务 | 依赖 | 状态 |
|---|---|---|---|---|
| `standalone`（默认） | SQLite（glebarez 纯 Go，无 CGO） | 进程内 | **零依赖**，单文件交叉编译麒麟 arm64/amd64 | **Phase① 已实现** |
| `cluster` | PostgreSQL | timertask RedisBackend + distlock | MySQL→PG / Redis / Nacos / worker 选主 | Phase③（契约先行） |

## 目录速览

```
internal/
├── engine/        # 编排引擎核心（协议/派发守卫/运行时/调度器/状态机/事件总线/执行器）
├── agents/        # agent 声明式定义（defs/*.yaml）+ prompt 资产（go:embed）
├── llm/           # 模型链路由（缺省快链 + 强模型前缀链）+ mock 桩
├── service/       # 审批闸门 + 会话管理
├── repo/          # GORM（SQLite / PostgreSQL 双方言）
├── handlers/      # Hertz 薄封装 + SSE
└── conf/          # 配置
```

## 治理铁律（不可绕过，测试钉住）

1. 执行单点：`workflow/heal-execute` 仅 `compliance/change-control` 审批后可达（`dispatch` 治理双断言）。
2. 执行类动作 `requires_approval` 恒 true（`protocol.Validate` 拦截 + approval_subject 强化）。
3. 审批凭据一次性核销（`decide_token`），30 分钟超时 deny by default。
4. LLM 无写权限；Phase① 执行器一律 dry-run。
