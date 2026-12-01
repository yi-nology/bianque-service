# bianque × LoopForge 程序 M0 框架核查裁定表

- 日期：2026-12-02
- 状态：11 项核查完成（六代理并行双实据核查），issue 提报见 §3，语义订正回写 spec §0.3
- 方法：每项=bianque 需求形状（file:line 实读）× 框架实际 API（file:line 实读）→ 三值裁定（采纳接线/自建/提 issue）
- 证据基线：宿主=feat/ux-contracts@9d22fa37（=master 批740 契约线 + spec 提交）；kernel 克隆 main@185a8d5 与钉版 v0.80.1-0.20261129022858-308ad1a25061 比对（dispatch/scheduling/delegate/handoff/cost/steer 无差异；checkpoint 钉版多 Clone 分界注释+store_contract_test）；runtime 克隆 main@e76d818 与钉版 v0.10.1-…-6afdcdba622a（NDJSON 契约一致）；oagentkit toolgate@v0.17.5 / tools@v0.17.0 / guardx@v0.30.0 / gopkg@v0.3.0；oekit middleware@v0.26.0 / logx@v0.14.0 / tracing@v0.5.0 / timertask@v0.5.14

---

## 1. 十一项裁定表

| # | 仓库·主题 | 裁定 | 双实据（bianque × 框架） | 缺口/动作 |
|---|---|---|---|---|
| 1 | kernel·编排承接（版本化/子链，M4） | **自建** | 宿主：graph_v3.go:181-186 六类节点、biz/router chains 路由族无 version/revision/publish/rollback、model/chain.go:8-24 无修订列 × kernel：dispatch/scheduling/delegate/handoff 全是运行时机制/判据面，无工作流资产生命周期语义（ADR-0011 显式划界） | 版本生命周期（草稿/修订/发布/回滚/子链引用）宿主自建（ChainTemplate 加修订行+发布态+回滚指针）；运行面续用已接 kernel 件（scheduling.Policy/QuotaStore 已接 spawn_capacity.go:95-101，dispatch 已接 experts/dispatch.go:107,240） |
| 2 | kernel·节点级重跑（M3/M5 回放） | **采纳接线**+提 issue | 宿主 chain_resume.go:3-12 自算信任边界（无依赖闭包/无对账/无单调闸+「同输入」硬门）× kernel checkpoint：BuildPlan/Reconcile 判据面（钉版 resume.go:186-288），宿主 StoreCAS 实现已就位（engine_store.go:18-96），sideeffect 已接 effectgate | 接线：节点级重跑=宿主裁剪 Done 构造快照→BuildPlan 出 Run 集（依赖闭包内核算）；**issue K1**：终态运行被 Blocked 后「显式重开/重跑指定已完成步骤」无 API 出口（BuildPlanWithOptions Reopen/ForceRun 提案） |
| 3 | kernel·cost 聚合（M5） | **自建**+提 issue | 宿主 SQL 双方言聚合已成型（repo_usage.go SumSessionUsageBetween、按日分桶应用层 strftime/date_trunc）× kernel cost：Event{Kind,Amount,Dims} 纯函数聚合（cost.go:100-110,aggregate.go:60），无时间窗 API；budget 已上抛 textx（CHANGELOG:101） | 维持 SQL 自建；cost.Aggregate 可选作 llm_usage 事件 Go 侧分组判据；**issue K2**：包注释 budget 悬空引用 + 规范 Kind/Dims 词表缺「金额」「时间」锚点 |
| 4 | runtime·per-run 沙箱（M3） | **采纳接线**+提 issue | 宿主 terminalx.go:74-82 SSH 直达目标主机+确认令牌进程内单例（safety.go:203-224）× runtime containerbackend：Docker/K8sJob/OpenSandbox 三任务式后端+MountPolicy 缺省全拒（mountpolicy.go:41-73）+出站禁网 fail-closed+NDJSON 契约+ApprovalGate（agentloop/approval.go:42-48）+Session.Approve 挂起续跑（session.go:131-187） | per-run=一次 backend.Exec，私有 home 走 Job.Mounts 白名单挂载；审批走 ApprovalGate+Session.Approve；k8s 形态用 K8sJob（无 Docker socket）；**issue R1**：三后端均一步式 Exec，缺会话驻留形态（Create→Exec*→Destroy 分立生命周期与跨调用文件态） |
| 5 | runtime·Runner 池（M3） | **自建**+提 issue | 宿主三态机器+负载/并发上限+自动分配需求；现有底座仅 internal/cluster/leasestore.go:1-22（22 行 pglease 委托）× runtime cluster：PG+进程内 worker 池（cluster.go:1-54），认领走 kernel taskboard（worker.go:126-166），全仓 grep 零 Runner 注册/心跳/负载/机器并发上限 | 机器池语义宿主自建；派发防双发复用 cluster/pgstore 认领判据面（pglease 底座已接）；**issue R2**：缺「远程执行机」接待缝（注册/心跳 TTL/负载上报/跨网段拉取式派发通道） |
| 6 | kernel·steer（M1d） | **采纳接线**（已接线一半） | 宿主 takeover→ErrSteered 协作中止+队列感知回 created 续跑（session_input.go:121-139,243-266）× kernel steer 五件套齐备（steer.go:54-101、run.go:19-123，#205 写序纪律「仲裁先于终报」）；agentloop 无中途注入缝是设计而非缺口（缝在轮边界 ctx Cause→finalize.Route 分流） | M1d：宿主接管收尾手写件 FinalizeSteered（finalize.go:442-458）未迁 steer.Run+Store，丢「先仲裁后落笔」写序纪律；M1d 迁移即可，无框架 issue |
| 7 | oagentkit·审批模式（M1c） | **采纳接线**（bashguard 只读档）+自建（主判定器/Arbiter 适配器） | 宿主 auto 档 plan_submit 矩阵代批实链已在跑（plan.go:155-186 → Gate.Decide → DecideSystem，decided_by=system_policy）× toolgate Arbiter 契约完整（policy.go:163-167 三值裁决+fail-safe+#132 未评级不代批；Op.Risk 设计为输入，评级留宿主） | **spec 前提订正**：§4.3「auto 档空转」以偏概全——空转面=RetrySafety 机械裁决面（Safe 零赋值），plan_submit 面矩阵代批实链存在；bashguard 只读档（bashguard.go:98-99,201-202）可直连补动词启发式漏判面；Arbiter 适配器孔位已留（conf.go:526-527+run.go:1333-1336），宿主自写。无框架 issue |
| 8 | oekit·trace 贯穿（M6.4） | **采纳接线**（HTTP 面已接线零改动）+提 issue×2 | 宿主 mw.DefaultMiddleware+logx 单源闭合（run_http.go:60-64+common_errcode.go:43）× oekit：hmw 12hex 三处同值注入（hmw.go:67-93）+logx 自动注 trace_id（slog.go:288-291）+访问/审计日志同值（accesslog.go:334） | HTTP 面=现状即达标；**spec 订正**：trace_id 实为 12 位 hex 非 32 位（spec §6.4 写 32 位）；**issue E1**（oekit/middleware）：hmw 与 OTel span 32 位双 ID 断轨未桥（traceid.FromSpanContext 已备好，hmw 未接）+IDLength 不可配；**issue E2**（oekit/timertask）：Task 无 trace 槽位+handler ctx 无桥，定时任务日志无法贯穿 |
| 9 | kernel·多副本协调（M1d/§5A） | **采纳接线**（判据/契约/测试面） | 宿主 PG CTE 认领已原子（repo_session.go:337-377）+leader fail-open（leader.go:24-27,87）+取消控制事件（session_svc.go:554→queue.go:264-297）× kernel：taskboard Board 契约+boardtest 契约测试面（taskboard.go:333-359）、coord 四原语（coord.go:1-35）、drain/deadline/reconcile 判据已接线（harness_facade.go:69/handle.go:44-50/recovery.go:246,261,318）、watchdog=事件配对不变量监视（非 keepalive）、ownership=跨区域 epoch 权威无 TTL（不采纳现期） | M1d 路径钉死：现有 PG CTE 认领补铸 claim token+fence 列，资格判定收敛 taskboard.LeaseHeld/ErrLeaseLost（boardtest 钉一致性）；**宿主新工作项**：askops 确认 nonce 进程内核销（approved.go:91-117）跨副本可重复消费——迁 DB 一次性核销表；「每会话 agentloop 实例」内存态项**不属实剔除**（8 项→7 项）；无框架 issue |
| 10 | runtime·dial-out 连接模型（M3） | **自建** | 宿主控制面与执行机跨网段现实× runtime 零网络面（cluster 派发=共享 PG 轮询 worker.go:97-107，回传=PG 事件面 worker.go:200-213，全仓无 Dial/websocket/gRPC） | dial-out 通道宿主自建；可并入 issue R2（远程执行机接待缝）；轻量替代=执行机拉取式认领（Runner=只领任务不接模型的轻副本） |
| 11 | Tencent/LoopForge·源码级对读（E14） | 对账完成 | 对读基准=spec §2.2 十条候选语义 × LoopForge Go 后端实读（file:line 见 §2） | **spec §2.2 订正五处**（见 §2）；宿主 M1b-d/M3 收窄建议八条（见 §4） |

---

## 2. LoopForge 源码级对读（#11）——spec §2.2 语义订正

判定基准：confirmed/corrected/not found。以下仅列订正项（confirmed 项从略，全表见核查代理报告）。

| # | 语义 | 判定 | LoopForge 实现证据 | 订正/补充 |
|---|---|---|---|---|
| 1 | 三级权限模式 | corrected | internal/httpapi/assistant_approval.go:17-128 | assisted=**纯 AI 终审**（规则快路径或独立审查模型放行/拒绝，不产生人工卡）；auto=全部直接执行但**必然失败草稿降级为带警告确认卡**（auto 也不放行） |
| 2 | 审批闸超时 | corrected | assistant_proposals.go:461,506-519；run_ops.go | **3 分钟超时交回=会话级 LOOP 建议卡语义（timing=start），不属于 run 审批闸**——run 闸无超时、永久 waiting；状态落库即天然不依赖浏览器。宿主 G42「现状三层 deny-by-default+过期=终态」与此印证同构 |
| 3 | 写越界判定 | corrected | assistant_native_external.go:14-48 | 写越界判定=**命令文本正则清单**（git push/gh 写/HTTP 写/publish/kubectl 等），自认「guardrail 而非安全边界」；沙箱内读写命令一律放行 |
| 4 | 消息排队+Steer | confirmed | chatbot/src/QueuedMessages.jsx:4-105 | 全部 confirmed（托盘=引导/发送/编辑/删除）；群聊视图用先 stopTurn 再重发的打断式 steer |
| 5 | 重跑/回放 | confirmed | run_ops.go:418-620、evolution_replay.go:98-210 | confirmed；补充：回放限制严格（仅未绑仓 LOOP、禁外部凭据/MR 门禁/脚本节点、断网沙箱 fail-closed）；「换新正文重跑」经 EvoAssetOverride |
| 6 | 幂等发布 | confirmed | repo/catalog.go:632-734 | confirmed（published 且 publishedRevision==revision→no-op；同内容保存不新增修订+乐观锁 409） |
| 7 | 口径规则 | confirmed | analytics_dashboard.go:193-228 等 | confirmed；交付时间细微订正：lastMerge=max(merged_at) 只在统计面，缺合入时间行显式排除 |
| 8 | 需求实体 | corrected | domain/issue.go:9-69 | **状态枚举=backlog/todo/in_progress/in_review/done/closed/blocked/ccancel**；运行态由关联 run 推导，交付态独立字段 DeliveryState；**会话绑定=粘性单向**（绑定后无更换/解除端点）——宿主 B5 翻转 FK（sessions 挂 requirement_id）实现上仍应提供更换/解除（LoopForge 无此面是简化不是范式） |
| 9 | 多副本/认领 | confirmed | domain/run.go:16-18、repo/runs.go:1374-1426、run_state.go:42-45、tasks.go:53-83、run_admission.go:36-49、run_state.go:79-139 | **无 leader，纯 DB 租约**（owner_instance_id+lease_until+generation，FOR UPDATE 条件更新+易主 bump generation+非持有者拒绝写 run 状态）；派发防双发=Task 主键幂等键+INSERT IGNORE；队列晋升经 run_admission_locks 串行化；SSE=每 500ms 轮询 DB revision。**对宿主 §5A 是重大印证**：G50「ownership 锁不存在」=对，M1d 路径=DB 行级租约+generation（与 kernel taskboard.LeaseHeld 判据面吻合） |
| 10 | 引擎执行语义 | confirmed | domain/run.go:104-113、run_recovery.go:112-255 | confirmed（run/node 双层状态机、崩溃恢复=in-flight 重置 pending 从最近持久检查点续跑、子运行不计分母 analytics_dashboard_signals.go:54-63）；补充：执行耗时=节点区间并集（run_timing.go:11-14） |

---

## 3. 上游 issue 提报清单（6 项，库内通用视角）

| ID | 仓库 | 标题 | 状态 |
|---|---| bodies |---|
| K1 | yi-nology/goagent-kernel | checkpoint：终态运行被 BuildPlan 判 Blocked 后，宿主「显式重开/重跑指定已完成步骤」没有 API 出口 | 提报中 |
| K2 | yi-nology/goagent-kernel | cost：包注释引用的 budget 包已上抛出仓（悬空引用）；规范 Kind/Dims 词表缺「金额」与「时间」锚点 | 提报中 |
| R1 | yi-nology/goagent-runtime | containerbackend：任务式执行后端缺会话驻留形态——分立生命周期（Create/Exec*/Destroy）与跨调用文件态 | 提报中 |
| R2 | yi-nology/goagent-runtime | cluster：缺「远程执行机」接待缝——注册/心跳/负载上报与跨网段拉取式派发通道 | 提报中 |
| E1 | oekit/middleware | hmw 与 OTel TraceID 双轨断开，建议提供 span 桥接开关与 IDLength 可配 | 提报中 |
| E2 | oekit/timertask | Task 无 trace 槽位、Handler ctx 无桥，定时任务日志无法贯穿 | 提报中 |

---

## 4. 对宿主 M1b-d/M3 的收窄/借鉴建议（核查产出）

1. 审批闸决策集六端点建模（approve/retry/pass/decline-retry/cancel/refresh-sop）——每个是幂等落库动作；pass 只对失败节点开放（宿主 M1c 范围=F27 审批层决策子集）。
2. 「3 分钟超时交回」=会话级建议卡语义，不搬进审批闸；审批闸无超时、状态落库天然不依赖浏览器（宿主 G42 三层 deny-by-default 印证同构）。
3. 写越界判定起步形态=工具入参命令文本抽取+正则清单，文档化为 guardrail 非安全边界（宿主 M3 待裁前置问题的起步形态）。
4. 「帮我批准」=纯 AI 终审（规则快路径+独立审查模型）+必然失败草稿降级带警告确认卡（宿主 auto 档已具同构链，M1c 判据表口径）。
5. 多副本防双发=DB 行级租约（owner+generation+lease_until FOR UPDATE 条件更新+易主 bump generation+非持有者拒写）——无需 leader；SSE 跨副本=DB revision 轮询（宿主 M1d 路径与 §5A G50 一致）。
6. 幂等发布=repo 层内容归一化比对，相同整段 no-op（宿主 M4 版本化的判定面）。
7. 交付口径三件套（全 MR 合入才 merged/deliveredAt 单调去重/lastMerge=max 且缺合入时间排除）——宿主交付判定口径成文底稿。
8. 耗时分母只收终态顶层 run+节点区间并集（非墙钟）；token/cost 三态（reported/estimated/unknown）+「未识别模型」不伪造（宿主 M5 口径底稿）。

---

## 5. M0→后续里程碑路径修订（基于核查结论）

- **M4 版本化编排**：资产生命周期自建（ChainTemplate 修订行+发布态+回滚指针+漂移检测），运行面续用已接 kernel 件；节点级重跑把 chain_resume 的 path+ref 自算改挂 checkpoint.BuildPlan+Reconcile（StoreCAS 已就位）。
- **M1d**：现有 PG CTE 认领补铸 claim token+fence，资格判定收敛 taskboard.LeaseHeld（boardtest 钉一致性）；FinalizeSteered 迁 steer.Run（#205 写序纪律）；askops nonce 迁 DB 核销表；不引 ownership（跨区域权威）。
- **M3**：#4 直接接线 containerbackend（k8s=K8sJob 后端）；#5/#10 自建机器池（注册/心跳/负载/分配+dial-out 或拉取式），派发原子性复用 pglease/taskboard 判据面。
- **M1c**：auto 档判据表已具实链（plan_submit 矩阵代批），M1c=四档判据表成文+硬边界契约测试+Arbiter 适配器自写接孔位。
- **M5**：成本聚合维持 SQL 自建；issue K2 提的词表锚点若上游采纳则对齐。

---

## 6. 核查纪律说明

- 双实据：每项结论 bianque 侧与框架侧 file:line 均为核查代理实读（非记忆/推测）；六项代理报告全文留档本会话（K1/K2/R/O/EK/LF）。
- 上游 issue 通用性纪律：正文库内通用视角（无宿主名/批号/业务词），宿主实测只留一句中性佐证；提后回拉远端正文核盘。
- 版本锚点：kernel dispatch/scheduling/delegate/handoff/cost/steer main 与钉版无差异，checkpoint/cost 以钉版为准；runtime NDJSON 契约两版一致；oagentkit toolgate main 与钉版 SAME。
