# bianque 待办清单（Phase③ 收尾）

> 恢复于 2026-09-08 会话：原文档缺失，按 git 进度 + 代码现状重建。
> 计划基准：`docs/PHASE3_PLAN.md`（v3.0）｜完成度门禁：`docs/DONE_CHECKLIST.md`。
> 红线（不回退即通过）：执行单点边、token 一次性、超时 deny by default、巡检/注入零执行、L4 双确认。

## 已完成（2026-09-08 深夜 · 全面整改批次：审查发现项全部修复，e2e 33/33 + make check 全绿）

| 项 | 内容 |
|---|---|
| 双跑竞态 | Create 不再直起编排 goroutine（输入落 PendingInput，dispatcher 唯一拉起）；HandleTask 入口 created→running 迁移结果必查（零行即退出）——认领与迁移双互斥 |
| panic 兜底 | HandleTask 顶层 recover→失败收敛（报告/状态/审计事件落盘，进程存活）；notifier 推送 goroutine 同样 recover |
| 真执行超时 | runner.WithTimeout 导出并套用到 toolsForServer（shell_execute 120s 请求级超时）；runner 池未装配时不再 nil 解引用 |
| 审批身份（D-2） | auth 中间件重写：自校验 Bearer JWT（JWTParse，缺 exp 400 拒），sub 注入 `bianque.operator` 上下文；Decide/Cancel 的 operator 一律取 token（请求体字段废弃）；`interactive-user` 假身份退役 |
| statemachine 接线 | repo.TransitionStep 前置 MustTransition 硬守卫；修 created→succeeded 非法转移（verify 环节改两段）；审批环节迁移失败落 failed 终态；AwaitDecision 失败不再发布伪造 decided 事件；新增 cancelled 状态与 waiting_approval→cancelled 转移 |
| 恢复语义 | 新增 RecoverInterrupted：running 会话事件静默 >10min（owner 空/本副本）→ 事务化收敛 failed（deny by default，不自动重跑）；终结路径 FinalizeSession 单事务（报告+状态） |
| 会话取消 API | POST /sessions/:id/cancel（IDL→hz 生成）：created/waiting_approval 直接 cancelled（审批单同步取消）、running 协作式（编排 ctx 中止）；cluster 他副本 409；cancelled 可注入续跑（A22/A23 实弹） |
| 事件管道 | 发布点同步落库拿 bq_event 自增 ID→Broadcast（唯一游标空间，跨重启/跨副本成立）；NewWithSeq 播种机制与 event-writer 订阅者退役；SSE 先订阅后回放（补窗口缺口）+ 1s PG 轮询兜底（跨副本可读）；落库失败响亮告警并放弃广播 |
| 密钥治理 | conf 支持 BQ_APPROVAL_SECRET/BQ_PG_DSN/BQ_JWT_SECRET/BQ_NATS_URL 环境覆盖；启动时对仓库示例 secret 告警 |
| scriptvalidate | 修复 py/python 通道错位（python 脚本此前 100% fail）；已知绕过面（旗标换序/引号/变量间接/base64 管道）登记未修——正则黑名单本就是第二层防线 |
| 工程化 | ekit 本地 replace 撤除（v0.27.2 版本化拉取）；agentkit replace 暂留（依赖未提交的 EventReasoning/Args，待其打标 v0.8.4 后撤）；.golangci.yml（v2）+ make lint（0 issues）；cover-gate（internal ≥58%，现 60.2%）；Makefile check 聚合 lint+gate；.gitea/workflows/ci.yml（需配 PRIVATE_MODULE_NETRC secret） |
| 测试补齐 | scriptvalidate 22 子测/auth 100% 覆盖/eventbus 100% 覆盖（-race 干净）；e2e 新增 A21 错误路径/A22 取消/A23 取消续跑/A24 鉴权；修复脚本 `\$` 转义导致的空转断言；DONE_CHECKLIST §1 漂移勘误 |
| 杂项 | intent Classify 接会话 ctx+60s 超时；审批 AfterFunc 决策后 Stop；randChars 拒绝采样消模偏差；joinArgs 单引号转义；truncate/mustJSON 收敛 strutil/repo；死代码清理（Lease/EventStepFinished/walkNormalize 不可达分支/aggregate seen）；CaseStep json tag 修复；bus Dropped 指标暴露；前端 ErrorBoundary/色表唯一出处/getText 401/决策 note/vitest 6 用例 |

## 遗留（本次整改明确不做，按优先级）

1. **agentkit replace 撤除**：需先把 EventReasoning/Args 提交并打标（建议 v0.8.4），撤 replace 后改版本化依赖。
2. **cluster 跨副本 running 恢复**：RecoverInterrupted 只回收 owner 空/本副本的会话；他副本死亡遗留的 running 会话需租约级回收（随 C3/C-6 后段）。
3. **scriptvalidate 黑名单绕过面**：正则逐行扫描可被旗标换序/引号包裹/变量间接/base64 管道绕过——产品定位为第二层防线（server 端 safety 门为主），如需收紧改语义解析。
4. **e2e 脚本工程性**：仍是 sleep 同步 + 端口/路径硬编码，未上 shellcheck；CI runner 需 python3/sqlite3。
5. **前端 eslint**：vitest 已接（pnpm test），lint 未接。
6. 巨函数拆分（walkNormalize/LoadRoutingTable）、biz handler 直连 repo 的分层收敛：低优。

## 已完成（2026-09-09 凌晨 · 第二轮深挖：自审上轮改动 + 薄弱面加固，e2e 36/36 + make check 全绿）

| 项 | 内容 |
|---|---|
| 取消语义竞态（自审发现） | 上一轮取消 API"先改库再发信号"留有"状态已 cancelled 但流程仍在执行"窗口（恰逢审批刚被批准时执行段会照常跑完）——改为信号先行；并用 `WithCancelCause` + `ErrUserCancelled` 区分用户取消与进程停机：用户取消落 cancelled 终态，**停机不落终态**留给恢复循环按搁浅语义收敛（此前停机会被误标失败） |
| LastEventAt PG 方言 bug（自审发现） | COALESCE 哨兵 `'0000-00-00 00:00:00'` 在 PostgreSQL 非法——cluster 模式恢复扫描会直接报错；改 `sql.NullTime` 承接 NULL |
| 输入校验 | input ≤ 8000 字节（此前超大请求体直落 PendingInput 文本列并进 prompt）、entry ∈ incident\|patrol\|query、host 主机名/IP 字符集白名单（host 未约束即下发 MCP 工具参数）；e2e A21 补 3 个负例 |
| scriptvalidate 危险扫描收紧 | 此前可绕过形态已覆盖：旗标换序（`-fr`/`--recursive`）、分写旗标（`-f -r`）、引号包裹目标、关键系统子目录（/etc /usr /var 等）、任意来源管道进 shell（base64 解码执行/curl\|bash 特例泛化）；良性边界（sha256sum/awk/非关键目录）测试锁定 |
| llm mock 并发安全 | mockReply 全局变量加 RWMutex（e2e 与单测并发场景）；顺手修掉自引入的 MockReply 递归（stress 测试抓到的真 FAIL，非 flake） |
| 死代码清理 | repo.MaxEventID（NewWithSeq 撤除后无引用）删除 |
| e2e 加固 | EXIT trap 进程回收兜底（此前中途失败泄漏后台服务）；`-mint` 参数位置无关化 |
| 文档同步 | README（取消端点/operator 语义/入参约束/BQ_* 环境变量）；CHANGELOG 整改批次条目；PHASE3_PLAN §7 偏差回写 |

## 已完成（2026-09-09 晨 · 第三轮深挖：性能索引 + 取消时序残余漏洞 + 审计脱敏，e2e 36/36 + make check 全绿，覆盖率 59.5%→62.5%）

| 项 | 内容 |
|---|---|
| 热查询列补索引 | 四张表此前只有 status/type 有索引——bq_event.session_id（SSE 每连接每秒轮询的唯一过滤键，表只增不减）、bq_case_step.session_id、bq_approval.session_id、session.case_id（报告查询）、approval(case_id,plan_hash) 复合（防重提查询）；gorm tag 声明，AutoMigrate 双方言自动建 |
| 取消时序残余漏洞（单测抓到） | 取消发生在最后一个 LLM 调用之后时流程"成功"返回——降级占位报告会覆盖取消报告、succeeded 事件误导审计：成功尾段补 ErrUserCancelled 检查。**连带发现并修复：取消收敛路径用已取消的编排 ctx 写库，GORM 直接中止查询，终态根本写不进去**（生产表现为用户取消后会话卡 running 10 分钟）——终态写入改 detachedCtx（recoverPanic 同步加固） |
| 审计载荷脱敏 | tool_call 参数/tool_result 文本常含连接串、webhook key、Bearer——此前直接落 bq_event 并推 SSE。logredact 新增 RedactValue 递归脱敏，接入 scheduler.pub 与 approval_svc.emit 两个发布点（审计面与日志同一标准，§3.7） |
| 测试补齐 | console 路径穿越守卫钉住（穿越形态绝不 200，双层防御：路由清洗 404 + handler 守卫）；conf.validate 表驱动（cluster 三要素/auth secret/方言分支）+ env 覆盖测试；scheduler 取消时序单测（blocking model，正是它抓到 ctx 写库 bug） |
| 小项 | approval mustJSON 收敛到 repo.MustPayload；ListSessions handler 改走 service 层（不再直连 repo） |

## 已完成（2026-09-08 早·恢复会话）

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

4. **E-1 四工具实弹绑定（目标 Linux 机）**
   灰度②③④⑤（file/package/config/system_manager）当前为"治理就绪"形态：宿主侧黑名单 + 评审文档齐；实弹绑定需 (a) kyaiops-tools 侧 `_safety_gate` 对应分级落地（config 认证面 HIGH、system mask/账户 HIGH），(b) 目标机复验后勾选治理文档"实弹记录"。

5. **E-3 真机交付验收记录**
   systemd unit + DEPLOY.md 已备（5568dfa）；缺目标 Linux 实机上 A1/A12/A16 三用例 + 资源门槛（空载 RSS<150MB）的执行记录。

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
| E1 四工具实弹绑定 | file/config/package/system_manager 在执行路径零引用——RealRun 只用 shell_execute；灰度=治理就绪而非已开放 | 待目标机 + _safety_gate |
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
