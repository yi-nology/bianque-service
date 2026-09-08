# bianque 待办清单（Phase③ 收尾）

> 恢复于 2026-09-08 会话：原文档缺失，按 git 进度 + 代码现状重建。
> 计划基准：`docs/PHASE3_PLAN.md`（v3.0）｜完成度门禁：`docs/DONE_CHECKLIST.md`。
> 红线（不回退即通过）：执行单点边、token 一次性、超时 deny by default、巡检/注入零执行、L4 双确认。

## 已完成（本次恢复会话，2026-09-08）

| 项 | 内容 | 提交 |
|---|---|---|
| D1 | 控制台 React 版收尾：App.tsx（会话列表/环节树/SSE/审批卡片含 L4 短语框/报告渲染/多轮续跑/鉴权设置/决策深链）；SSE 历史回放补 payload；embedded_console 构建标签嵌入 web/dist（`make build-console`/`release-standalone`） | 2035549 |
| N1/N2 | 审批 IM 卡片推送四通道（wecom/dingtalk/feishu/raw，octopus 走 raw）+ 决策回链（/console#approval=）+ 快速通道（risk≤max_risk 短超时档，缺省关）+ 单测×4 | 2035549 |
| e2e | start_bianque 自建自启修复（调试残留短路），13/13 复绿 | 2035549 |
| E1④⑤ | config_manager/system_manager 灰度：治理评审文档×2 + ScreenSteps 灾难模式×7 + 测试补齐（含 mv /etc 规则收紧） | 6a1e9af |
| E2 | Prometheus（/metrics + 会话/审批/LLM tokens 指标，事件订阅驱动零侵入）+ logredact 日志脱敏（URL 凭据/键值对/Bearer，落点 NATS 日志）+ auth 匿名前缀（console/metrics 放行） | 6a1e9af |
| R1 | 专家路由数据化（对齐 kyaiops《路由表设计规范》）：`internal/agents/agents.yaml` 唯一路由事实源（消歧/P0-P6 优先级/P6 分组兜底 + want_plan_keywords/route_desc 扩展）+ 校验矩阵启动强制（悬空/权限边/stub 直路由/重叠无消歧/兜底缺失/P0-P4 覆盖/分组合法/裸泛词 lint）+ clarify 反问通道（Decision.Action + 调度器渲染）；新增专家只改注册表不改调度器；顺手修复 ops-scheduler→system-patrol 缺失 allow 边（守卫盲区）；e2e 复绿 | 4312180/f606253 |
| R1+ | 路由完善：**LLM 语义面单测**（stub 捕获分类提示词，锁死同源生成面——15 路由行+concept+route_desc 覆盖+缺省描述格式+输入透传，变异验证可红；映射/concept/低置信三路径）；**修复 LLM 置信度门槛死配置**——根因在 agentkit（门槛校验在 Do()，Classify 无校验），已在 agentkit 本体修复（门槛下沉 Classify + 置信度钳位 [0,1]），bianque 撤自守 workaround；路由指标 `bianque_intents_total{source,priority,target}`（intent_routed 事件订阅，零侵入）；e2e 新增 A18 消歧澄清/A19 消歧分流/A20 P6 专家直达（19/19）；SYSTEM_INTRO §3.2 同步新路由架构 | 本次/ac81c46 |
| chore | 知识飞轮运行时归档（knowledge/cases/）不入库 | f0021de |

此前已完成（M1/M2/M3 部分，见 git log）：C1 集群选主/认领/故障转移、C2 NATS 外发、D2 JWT、K1 知识飞轮、obsx stage、E1②③ 治理文档+黑名单、真机交付物（systemd+DEPLOY.md）、IDL 契约漂移测试。

## 待办（按优先级）

0. **【2026-09-08 真实模式实弹测试发现】**（真实 LLM 端到端 4 轮：2 轮审批闭环 succeeded、1 轮 action=none 直接收敛、1 轮审批通过后实例被并行 e2e 的 pkill 中断）
   - **崩溃恢复缺口（建议高优）**：审批通过后编排进程若死掉，会话永久卡 waiting_approval——审批行已 approved 不会过期，dispatcher 只认领 created 会话（复现：sess-0908-56qq99/h5bk9g）。恢复语义建议：启动时扫描 approved 未核销（token_used_at IS NULL）审批单 → 重新进入 executeAndVerify。
   - **plan steps 执行契约错位（建议高优）**：heal-plan 实弹把"行动指南 JSON"（{action,purpose,...}）当 steps 项输出，RealRun 契约是"每步一条可直接执行的命令"。实弹中 shell 拿到 JSON 文本仍报 exit=0、post-verify 照过——实际什么都没执行（假成功）。修复方向：heal-plan prompt/协议约束 steps 必须为单条可执行命令（advisory 内容进 description/needs_followup），且 RealRun 对非命令形态步骤 fail-fast。
   - **协议健壮性 backlog**：真实 LLM 会把散文粘进 JSON 结构（`invalid character '内' after object key:value pair`，现修复通道只管栅栏/散文包裹/标量归一/非法转义/尾逗号/未闭合），另见 decision 自造枚举（"hold"）。方向：repairJSON 增结构位全角标点修复 + 解析失败把逐字错误位置回喂重试；专家 prompt 增"输出前自检 JSON 合法性"。
   - 观察项：同输入真实 LLM 方案形态不稳定（action=none 直接收敛 vs 要求执行），审批门命中率约 50%——真实模型行为，非缺陷。

1. **C-3/C-4 双副本审批语义实弹记录**
   副本 A 提交审批 → 副本 B timertask 到期撤销（expired 语义一致）；副本 A 批准 → 副本 B AwaitDecision/RealRun HMAC 核销通过；篡改 token 双副本均拒。设计已就位（HMAC 行内推导），缺双副本实弹记录。

2. **C3/C-6 MCP 集中部署（HTTP 化）**
   agentkit v0.8.2 `ServerConfig.URL`（streamable http）已支持；bianque 侧缺口：`conf.MCPServer` 加 `url` 字段 + main.go 装配 URL 分支（stdio/URL 二选一）；五 server 容器化交付；stdio↔http 等价对照用例（C-6）。⚠️ terminal-assistant confirm_token 在进程内存——HTTP 化后必须单实例部署。

3. **N-1 真实 IM 实弹联调**
   结构已落地（卡片/回链/决策后状态卡），需真实企微/钉钉/飞书 webhook（或 octopus raw 网关）验证：L2+ 审批单 5s 内收卡、点决策链接深链直达、决策后收状态卡。

4. **E-1 四工具实弹绑定（麒麟目标机）**
   灰度②③④⑤（file/package/config/system_manager）当前为"治理就绪"形态：宿主侧黑名单 + 评审文档齐；实弹绑定需 (a) kyaiops-tools 侧 `_safety_gate` 对应分级落地（config 认证面 HIGH、system mask/账户 HIGH），(b) 麒麟机复验后勾选治理文档"实弹记录"。

5. **E-3 真机交付验收记录**
   systemd unit + DEPLOY.md 已备（5568dfa）；缺麒麟实机上 A1/A12/A16 三用例 + 资源门槛（空载 RSS<150MB）的执行记录。

6. **K-2 Milvus 可插拔（可延后）**
   案例量 >500 再启用（R5）；KnowledgeService 换绑 Milvus 后端 + 检索不回退对照用例集。控制台知识检索页随此项（需后端检索 API）。

7. **R-2 P6 专家按需落地（路由表已就位，可延后）**
   kernel-vmcore/cpu-scheduler/filesystem/ha-cluster/database/jvm/container-virt/compatibility/migration/package/hardware-ras/gpu-npu/sosreport 等 14 个领域专家：按三步注册（defs def → agents.yaml 路由条目 → 权限边），消歧规则随冲突域补充（磁盘满/延迟/死锁/cgroup 等 v2 已梳理）；stub 期只允许登记 P6。规范见 `docs/ROUTING_DESIGN.md`。

## 门禁速查

```bash
make check          # gofmt + vet + race + cover
make e2e            # A 用例一键验收（当前 19/19）
make build-console  # 本机二进制（内嵌 React 控制台）
make release-standalone  # 双平台交叉编译（内嵌控制台）+ sha256
```

## 未实现 / 未接线清单（2026-09-08 代码盘点）

| 项 | 现状 | 归属 |
|---|---|---|
| 会话取消 API | 状态机有 cancelled 终态，但无任何 HTTP 端点能取消 running/waiting_approval 会话（用户只能等超时） | 建议补：POST /sessions/:id/cancel |
| running 搁浅恢复 | RecoverApproved 只管 waiting_approval；进程死于 running 的会话重启后无人认领 | 恢复语义扩展 |
| 审批 pending 期间崩溃 | 恢复不介入 pending（正确）；但重启后用户补批准 → 恢复循环 30s 宽限后会自动接管执行 ✅ 已实测闭环 | 已验证 |
| E1 四工具实弹绑定 | file/config/package/system_manager 在执行路径零引用——RealRun 只用 shell_execute；灰度=治理就绪而非已开放 | 待麒麟机 + _safety_gate |
| C3 MCP HTTP 化 | conf.MCPServer 无 url 字段；stdio server 串行阻塞（多 agent 共享一 server 互相拖慢）为架构级限制 | Phase③ 后段 |
| K2 Milvus 可插拔 | 零代码 | 案例量 >500 再启 |
| 知识检索 API + 控制台知识页 | 知识库仅 agent 工具可用，无 HTTP 端点 | 随 K2 |
| P5 概念类 websearch 兜底 | 返回引导话术（降级符合设计），公开资料检索未接 | Phase④ 候选 |
| octopus 模板渲染 | raw 透传已通，模板渲染 Phase④ | Phase④ |

## 实弹回归②（2026-09-08 晚，kylin-39 跳板实弹）

- **ask-ops 跳板拓扑修复**（lacus/kyaiops-tools）：probe_host 裸 TCP 不认 ProxyJump 误判不可达 → 走 ssh 探测；paramiko 经跳板连接无硬超时冻结单线程 MCP server → ProxyCommand + ConnectTimeout/KeepAlive + 线程硬超时兜底。
- **MCP 工具调用请求级超时**（c73faa7）：Pool.Timeout 只管建连，工具请求无超时——远端命令挂起冻结整个 agent（两 agent 共享一 stdio server 互相拖死）。runner.toolsFor 包 120s 超时装饰器。
- **decision 'pending' 缩写归一**（c73faa7，实弹：memory-analysis 重试轮被白名单误拦）。
- **崩溃恢复全链路实弹闭环**：审批挂起时杀进程 → 重启 → API 补批准 → 恢复循环（by=recovery 补审计）→ RealRun 真执行 → 步骤失败诚实收敛 failed。方案 steps 已是新契约形态（可执行命令，精准锁定注入进程 PID）。
- 多轮续跑（终态会话注入重触发）、P5 概念类降级话术、真实模式 A5 注入负例均实测通过。
