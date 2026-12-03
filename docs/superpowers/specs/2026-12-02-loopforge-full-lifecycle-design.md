# bianque × LoopForge 全生命周期改进 — 设计文档

- 日期：2026-12-02
- 状态：**四轮评审（双独立评审代理）修订已落、未定稿**——二轮 11 项+三轮 9 项+四轮 30 项（修订记录见 §0.1）。**本 spec 已被证明多处核心前提错误（权限模式/编排层/沙箱/多副本派发模型均为对现状误判），建议按 §0.2 重立基线后再进入实施计划**
- 参照物：Tencent/LoopForge（MIT，语义范式对标）+ MCode/ZCode 会话即产品范式（2026-12-01 头脑风暴结论合并）
- 仓库：后端 `bianque-service/`（大改）、前端 `bianque-frontend/`（重写，React 底座重建）
- 前置讨论：[[2026-12-01-ux-overhaul-design.md]]（关系见 §1）

---

## 0. 裁定记录（用户已拍板，2026-12-02）

| 决策点 | 裁定 |
|---|---|
| 重构深度 | **前端重写 + 后端大改**（可破坏性重构） |
| 前端底座 | **React 底座重建**：api/types/runtime/store 四层保留，壳+组件层+设计系统+页面全重建（四轮评审订正：保留集合按模块点名，见 §8.6） |
| 范围节奏 | **核心链先行**：需求/运行/审批 → 编排 → 度量进化 → 平台面 |
| 沙箱与执行机器 | **两者都做**：Docker per-run 沙箱 + Runner 池；边界（二轮审计收紧）=自由命令面（终端/Script 节点）一律沙箱（不做事前破坏性分类）、结构化只读工具走真机 |
| 框架缺口处理 | **先核后提**：M0 双实据核查（bianque 形状 × 框架实际 API）→ 确认缺口提上游 issue（库内通用视角） |
| 产线纪律 | 每里程碑前后端一起走 + 43 验证，产线不断供（hostPath 原地覆盖 + 版本失配闸配方沿用） |
| 部署形态 | **多副本 k8s + 分布式 Runner 为一等公民约束**（用户 2026-12-02 补充裁定）：单副本单机（43）只是形态之一；跨副本/跨节点语义全按 §5A 横切约束设计 |

### 0.1 二轮审计修订记录（2026-12-02，用户令「审计哪里不合理，可破坏性修」）

| 级 | 发现 | 修订落点 |
|---|---|---|
| A1 | §5A 致命前提缺失：产线 DB=SQLite（单写者文件库），多 pod 并发认领不成立 | 多副本硬前提=PG/MySQL；SQLite=单副本专用+启动自检告警（§5A 开头/§5A.1/§5A.3） |
| A2 | §4.4 审批超时「按策略放行」=安全洞（LoopForge 3 分钟超时是 AI 建议类语义，误移植到安全闸） | 超时分级：安全闸类永不自动放行（escalate/hold/cancel），建议类才可交回 AI（§4.4） |
| A3 | §5.2 沙箱边界依赖事前破坏性分类=未分类命令落真机裸奔 | 收紧：自由命令面一律沙箱，结构化只读工具走真机（§5.2/§0） |
| A4 | §4.3 auto_review 无硬边界，「不弹卡」易读成全批 | 硬边界成文：只自动批 Safe 档，高危/不可逆永远转人工（§4.3） |
| B5 | §4.1 requirement 挂 session_id 单数=换会话丢历史，FK 方向反 | 翻转：sessions 挂 requirement_id，需求天然拥有会话历史（§4.1） |
| B6 | §1「批 A/B/C 按原文执行」会做一遍旧前端适配再被 M2 扔掉 | 分治：后端契约面按原文，前端消费面移交 M2（§1/§10 M1a） |
| B7 | M1 单里程碑塞五块工作，违「每批独立可部署」 | 拆 M1a 契约/M1b 领域/M1c 权限审批/M1d 排队认领（§10） |
| C8 | §8.1「不引入 react-router」是旧前提（不重写前端）的遗产禁令 | 撤禁令改实测裁定：默认沿用单源注册表模型，M2 实测定（§8.1） |
| C9 | M2 验收笔误「旧壳下」 | 改「新壳下」（§10） |
| C10 | 模板市场与既有插件市场易混同 | 域澄清（§6.3） |
| C11 | §9 #6 仓库列误标 runtime（待核包实为 kernel steer） | 修正（§9） |
| D12 | §4.3「internal/adjudicate」不存在（实查 internal/ 无此包） | 订正双真身：internal/engine/scheduler/adjudicate（宿主裁决器）+ runtime/adjudicate 宿主接线 effect-adjudicate 循环（批695）（§4.3） |
| D13 | §4.4「复用 adjudicate 定时器基建」——审批过期扫描已存在（approvals.SweepExpired+EventApprovalExpired） | timeout_policy=在 SweepExpired 之上扩展策略，不新建定时器（§4.4） |
| E14 | LoopForge 基线证据等级不足：design.md 实为前端约定文档，引擎语义系反推 | §2 加证据等级标注；M0 增第 11 项源码级对读，差异回写（§2/§9/§10） |
| E15 | 自动建需求缺幂等键，事件风暴会炸出重复需求 | UNIQUE(source_type,source_ref)+风暴限流（§4.1） |
| E16 | Runner 侧安全模型缺失（凭据下发/审计/个人机器信任边界） | §5.1 补三件（凭据 run 级子集/审计回传/信任边界成文） |
| E17 | 沙箱镜像供给未对齐 43 离线现实（批729 案底） | 私有 registry/离线拼装，禁公网拉取依赖（§5A.5） |
| E18 | 批 F 后端增量「并入 M1」落点未钉 | @注入→M1b；plan_mode/双模式→M1c（§8.4） |
| E19 | M0→M1→M2 严格串行浪费并行度 | M2 壳/设计系统层可与 M1b-d 并行开工（§10） |
| E20 | 分支策略未裁定（程序级长线工作） | 契约线 feat/ux-contracts；领域线 feat/lifecycle 或逐批直推（§10） |
| F25 | §4.1 UNIQUE(source_type,source_ref) 与手动创建冲突（手动 source_ref 为空，多条空值撞约束） | 部分唯一索引只约束自动来源（§4.1） |
| F26 | §4.3 approve 档写「行为不变」但现状行为未钉实；auto_review 差异点不明 | M1c 开工先 grep 钦实现状判据表；auto_review=显式列表缺省空（§4.3） |
| F27 | §4.4 决策集抄过头：「重试本节点」依赖 M3 节点重跑、「更新为最新版本」依赖 M4 版本化——依赖倒挂 | 决策集分两层，M1c 只落审批层决策（§4.4） |
| F28 | §4.5/§5A.2「steer 送达所有权 pod」与 §5A.4「禁 pod 间内存总线+无 pod 亲和」矛盾，投递模型无落点 | 改拉模型：动作写 DB、持有者执行循环安全点轮询取（§4.5/§5A.2） |
| F29 | §10 M1c（审批升级，含超时扫描）排在 M1d（认领机制）之前，多副本防双发依赖倒挂 | 顺序改 M1d→M1c，认领地基前移（§10） |
| G30 | **四轮独立评审**：§4.3 新增三级 permission_mode 与既有 policy_mode 四档逐一重复，且原 full 档会拆掉「L4 任何模式不豁免」=安全回退 | 作废新字段；四档判据表成文+硬边界只紧不松（§4.3） |
| G31 | §4.5 队列抽屉与 takeover 打断均已存在，「补 steer」重复建设 | 增量=编辑/引导+多副本拉模型（§4.5） |
| G32 | §6.2「chains=平台派发能力链」断言错误：chains 已是 6 类节点可视化编排（approval/condition/execute 已有） | M4 改为 chains 增量：版本化+子链（§6.2/§10） |
| G33 | §8「四层保留」层清单不成立（SSE 在 hooks、hooks+utils 6,020 行无处置、8 个 store 耦合旧壳） | 保留集合按模块点名+store 分域/壳两列（§8.6） |
| G34 | 前端重写无功能对等清单（会话域 12,204 行大量特性未提） | M2 前出「特性×去留」清单用户裁定，取代「清零」判据（§8.6） |
| G35 | M2/M4 各塞 4–6 块工作且无规模估算 | M2 拆四段、M4 缩为增量、补粗估（§8.6/§10） |
| G36 | 壳落地三条前置未写明（会话视图内联 App/Tab 挂旧顶栏槽/362 个全局类名） | §8.6 前置三条 |
| G37 | 路由：三张手抄表+ASSET_PANES 非穷尽+无实体路由；路由器决定时点晚于首个需要它的页面 | M2 开工前定映射单表+实体路由方案（§8.6） |
| G38 | 令牌「统一收编 --bq-*」=654 变量改名且前缀已被品牌标占用 | 保留 --fn-* 不改名（§8.6） |
| G39 | §8.4 多项与现状不符（斜杠命令 11 条已有/fast-deep 实为五值/草稿在 composerDraftStore/plan 已覆盖）；旧 spec 未标接管 | §8.4 改「现状×增量」；旧 spec 加接管声明（§8.6/§1） |
| G40 | extapi 挂件是后端内嵌原生 JS，与前端零共享；M2 验收挂错里程碑 | 验收换片段单测、批700 判据移 M1a（§8.6） |
| G41 | **方法论根因**：§3 缺口定性表照 memory 索引写成，未对代码核——三轮抓 2 处、独立评审再抓 6 处 | 纪律：缺口定性每行须有代码证据（文件:行）；本表 §3 四行已订正 |
| G42 | §4.4 超时：现状已是三层 deny-by-default（过期=终态），二轮 A2「修超时放行」修的是不存在的问题；`hold/escalate` 击穿终态且可能占满在飞槽位 | M1c 只交付 deny 正名+到期前催办；hold 移出 M1（§4.4） |
| G43 | **三轮 D12「订正」本身是错的**：scheduler/adjudicate 是诊断结论合议层（judge.go:3），与动作审批无关；effectgate 是崩溃对账器且不起 goroutine | 删「现成件」引用；真候选=toolgate Arbiter/DecideSystem/loopTicker（§4.4/§13） |
| G44 | 「建议类超时交回 AI 自理」边界未定，计划审批是执行前闸 | 自理只许收敛到不执行形态；分类只由服务端按 request_type 推导（§4.4） |
| G45 | delegate 落点未定义（决策枚举封闭、无指派列、零引用） | 升独立设计项，补状态迁移图+权限规则（§4.4） |
| G46 | auto 档「Safe」判据在宿主是空集（RetrySafety 零赋值）；真实只读判据是有漏判前科的启发式 | 改核 toolgate Arbiter 灰区裁决缝（§4.3/§9 #7） |
| G47 | **§5.2 前提错误**：终端命令经 SSH 在目标主机执行，per-run 容器罩不住远端；「不分类」与「写越界才审批」不能同时成立；工具服务不感知模式 | §5.2 降级为前置问题待裁；裁定前 M3 沙箱面不排期；模式通道单独立项 |
| G48 | 「PG/MySQL」里 MySQL 不存在（仅 sqlite\|postgres）；pgstore 是上游的宿主零引用 | 全文删 MySQL（§5A/§11） |
| G49 | 「不引入 Redis」为假：既有直接依赖且 cluster 硬条件 | §11 订正；形态表写明 PG+Redis+密钥三件（§5A.0/§5A.1） |
| G50 | **「ownership 锁（DB 租约）」不存在；现网 cluster=leader-only 派发**，HPA 不扩执行；摘门=行为变更且暴露 8 项会话键控进程内状态 | §5A.2 如实重写；M1d 显式裁定摘不摘门（§5A.0/§10） |
| G51 | `internal/leader`（全局作业门，fail-open）与 `internal/cluster`（租约/认领底座）被并成「既有件」 | 分开引用（§5A.0） |
| G52 | 「leader 选举或 DB 认领」当等价选项，前者 fail-open | 有外部副作用的动作只许 DB CAS；leader 门只做幂等清扫（§5A.0） |
| G53 | 跨副本 steer 应复用既有「控制事件+执行副本轮询」，非新建所有权路由 | 新增 session_steer_requested 控制事件（§5A.0） |
| G54 | 纪律只覆盖内存态，漏 pod 本地文件系统态（附件/溢出/改前归档/知识库） | 纪律扩面到副本本地状态（§5A.0/§12） |
| G55 | cluster 前提不全（共享密钥三件/连接池/RLS 仅 PG） | 补齐；双 pod+PG 隔离强度不可外推 43（§5A.0） |
| G56 | M1d「双 pod+PG 竞态」在 cluster 模式下无竞争空过；43 离线无 PG 镜像 | CI 容器 PG 为唯一验收环境；M1c 单副本验收（§5A.0/§10） |
| G57 | §5A.7「ownership 移交→续跑」不存在；回收时延超 k8s 缺省宽限 | 写明滚动窗口上界；多副本把 resume_interrupted=on 列前提（§5A.0） |
| G58 | HPA 把 LLM 并发上限乘以副本数 | 写明与供应商配额折算（§5A.0） |
| G59 | bq_requirement 缺 creator/team_id（机器判定清单）；source_ref 推导与限流键未定义 | 补列+登记 tenantpolicy（§5A.0） |
| G60 | 本 spec 的批次号引用不可靠（693=terminalx bashguard AST；695=对账接线+resume_interrupted；736=approved_steps 非队列 API；「批663」在 BATCHES.md 查无） | 批次号一律不作依据，以代码位置为证 |

---

## 0.2 重立基线（四轮评审结论，待用户裁定）

四轮评审证明：本 spec 的 §3 缺口定性、§4.3、§5.2、§5A 的**核心前提是对现状的误判**（把已有能力当缺口、把不存在的机制当「既有件」），且三轮自审未能发现——因为自审与初稿共用同一份（未经核对的）记忆。已做的修补是**把错误事实逐处钉正并留痕**，代价是文档结构退化（多处「覆盖上文」块）。

**建议的下一步不是直接转实施计划，而是**：
1. 以**代码为唯一依据**重写 §3 缺口定性（每行带文件:行证据），据此收敛 §4–§7 的真实增量
2. 三个需用户裁定的前置问题：**① M1d 是否摘 leader-only 门**（=执行能否水平扩展，代价是 8 项会话键控状态改造）；**② §5.2 自由命令面远程访问走宿主侧代理还是凭据进沙箱**；**③ 多副本验收环境定 CI 容器 PG、43 维持单副本**是否接受
3. M2 前端重写**功能对等清单**仍待用户裁定去留，M2a 不在本轮开工（M0 结论对 M2 数据面页的前置=M1a 已由批740 交付，契约无缺口）
4. 将本 spec 重排为 v2（去掉留痕块、以订正后事实为正文），旧版留 git 史

---

## 0.3 M0 核查结论（2026-12-02，11 项双实据核查完成，裁定表见 [m0-verdicts](2026-12-02-loopforge-m0-verdicts.md)）

六代理并行核查（含 LoopForge Go 后端源码级对读 #11）后，对本文前提的**订正与钉实**：

| 落点 | 订正/钉实 | 证据 |
|---|---|---|
| §4.3 | **auto 档并非空转**：plan_submit 面矩阵代批实链已在跑（`internal/engine/scheduler/plan/plan.go:155-186` → Gate.Decide → DecideSystem，decided_by=system_policy）；空转面=RetrySafety 机械裁决面（Safe 零赋值）。M1c 判据表可基于实链写，不必从零建判定器 | 核查代理 #7 |
| §6.4 | trace_id 实为 **12 位 hex**（oekit hmw 缺省），非 32 位；HTTP 面 trace 一致性已由 mw.DefaultMiddleware+logx 单源闭合，零缺口 | 核查代理 #8 |
| §5A.0 | 「8 项会话键控进程内状态」**订正为 7 项**——「每会话 agentloop 实例」不属实（Runner 进程单例+每步临时 runPlan，无长活 per-session loop）；另抓到真多副本 bug：**askops 确认 nonce 进程内核销跨副本可重复消费**（`tools/servers/askops/approved.go:91-117`）——M1d 新增工作项=nonce 迁 DB 一次性核销表 | 核查代理 #9 |
| §2.2 | LoopForge 对读订正五处：①assisted=纯 AI 终审（无人工卡）、auto 对必然失败草稿降级带警告确认卡；②**3 分钟超时交回=会话级 LOOP 建议卡语义，不属于 run 审批闸**（run 闸无超时、状态落库天然不依赖浏览器）；③写越界判定=命令文本正则清单（guardrail 非安全边界）；④需求状态机=backlog/todo/in_progress/in_review/done/closed/blocked/cancelled（交付态独立字段，非 pending/running/… 枚举）；⑤**会话绑定=粘性单向**（LoopForge 无更换/解除端点）——宿主 B5 翻转 FK 后仍应提供更换/解除，LoopForge 无此面是简化不是范式 | 核查代理 #11（源码级） |
| §5A/§2 | **多副本防双发范式印证**：LoopForge 无 leader，纯 DB 租约（owner+generation+lease_until，FOR UPDATE 条件更新+易主 bump generation+非持有者拒写 run 状态）；SSE=DB revision 轮询——宿主 M1d 路径（PG CTE 认领补铸 claim token+fence + taskboard.LeaseHeld 判据 + 不引 ownership）与该范式同构 | 标 #9/#11 |
| §6.2/M4 | kernel 无工作流资产生命周期语义（ADR-0011 划界），M4 版本化=宿主自建（ChainTemplate 修订行+发布态+回滚指针）；节点级重跑改挂 kernel checkpoint.BuildPlan+Reconcile（宿主 StoreCAS 已就位 engine_store.go:18-96）；**kernel issue K1 已提**：终态运行显式重开无 API 出口 | 核查代理 #1/#2 |
| §5.2/M3 | containerbackend 三任务式后端（Docker/K8sJob/OpenSandbox）+ApprovalGate 齐备=**采纳接线**；缺会话驻留形态（Create→Exec*→Destroy）→**issue R1 已提**；Runner 池/dial-out 自建，缺远程执行机接待缝→**issue R2 已提** | 核查代理 #4/#5/#10 |
| §4.3/M1c | toolgate Arbiter 契约完整、宿主已留适配器孔位（conf.go:526-527+run.go:1333-1336）——**框架不缺判定缝，无 issue**；bashguard 只读档（tools/bashguard）可直连补动词启发式漏判面 | 核查代理 #7 |
| M1a | **已由批740 UX 契约线交付**（批A errcode 单源+批B1 keyset 分页+批B2 team SQL 下沉+批B4 events 互斥+批C1/C2 frames=report 单源+批C3/C4 delegate 委派；均已合入 master）；本程序 M1a 验收=对批740 的验收继承 | git 史 5491b49b/cc2f17ea/8f85650f/b347b31d/41454b11/7a355f55/57567081 |

### 0.3.1 上游 issue 提报记录（提后回拉核盘，结果回填）

| ID | 仓库 | 标题 | 提报 |
|---|---|---|---|
| [kernel#561](https://github.com/yi-nology/goagent-kernel/issues/561) | goagent-kernel | checkpoint：终态运行被 BuildPlan 划 Blocked 后「显式重开/重跑指定已完成步骤」无 API 出口（提案 BuildPlanWithOptions Reopen/ForceRun） | 已提+回拉核盘通过 |
| [kernel#562](https://github.com/yi-nology/goagent-kernel/issues/562) | goagent-kernel | cost：包注释 budget 悬空引用；规范 Kind/Dims 词表缺「金额」与「时间」锚点 | 已提+回拉核盘通过 |
| [runtime#66](https://github.com/yi-nology/goagent-runtime/issues/66) | goagent-runtime | containerbackend 缺会话驻留形态（Create/Exec*/Destroy 分立生命周期） | 已提+回拉核盘通过 |
| [runtime#67](https://github.com/yi-nology/goagent-runtime/issues/67) | goagent-runtime | cluster 缺「远程执行机」接待缝（注册/心跳/负载/跨网段拉取式派发） | 已提+回拉核盘通过 |
| [middleware#366](https://github.com/oekit/middleware/issues/366) | oekit/middleware | hmw 与 OTel TraceID 双轨断开：span 桥接开关+IDLength 可配 | 已提+回拉核盘通过 |
| [timertask#341](https://github.com/oekit/timertask/issues/341) | oekit/timertask | Task 无 trace 槽位、Handler ctx 无桥 | 已提+回拉核盘通过 |

### 0.3.2 issue 正文骨架（库内通用视角，提报时展开）

**K1（kernel checkpoint）**——现状：BuildPlan 对「快照 Status=终态 × 图内仍有未完成步骤」报 AnomalyCompleteWithPending 并清空 Skip/Run，文案承诺「内核不自动重开，需宿主**显式决定**」（resume.go:268-277），但包内无 API 表达该决定：唯一路径=伪造快照 Status 再喂判据面，与「续跑前提=快照可信」直接冲突。建议：`BuildPlanWithOptions(graph, snap, opt)`，opt 含 Reopen/ForceRun []string，内核仍用同一份依赖闭包算可信边界与 Run 序，终态检查按声明豁免并在 Plan 带 Reopened 标记。宿主实测佐证（中性）：接入方确有「已终态运行上换参数重跑指定环节」诉求。

**K2（kernel cost）**——①不自洽：cost.go 包注释「…见其包注释」指向仓内 budget 包，budget 已上抛 oagentkit/textx（CHANGELOG 有载），仓内 budget/ 目录现为空，后来者按图索骥扑空；scheduling/quota_store.go「budget 词表对齐」注释同源同病。②分型缺口：规范 Kind 无「货币金额」项（Amount int64，币种小数标度无人约定）；规范 Dims 无「时间窗」「责任人」——按日出账是跨宿主共性报表形态。建议：①budget 引用改中性表述+同步修 quota_store.go；②文档注记时间维/金额标度建议；若认可进词表则新增 DimTime/DimOwner/KindMoney。

**R1（runtime containerbackend）**——现状：Backend 接口仅 `Exec(Job)` 一步式（contract.go:23-43），三份参考实现同构；交互式命令序列（shell 会话、工作目录/已装依赖延续）只能每命令重建环境或宿主自拼挂载。建议：可选 `Session` 面——`Create(Spec)→Exec(callID)→Destroy`，ExecutionID 幂等对账复用现有机制；驻留面单列 Experimental。宿主实测佐证（中性）：接入方确有 per-run 驻留诉求。

**R2（runtime cluster）**——现状：cluster 的 worker 是副本进程内 goroutine（worker.go:97-166），副本外无「执行能力」登记与存活面；全仓无网络连接面。场景：执行机与控制面跨网段、执行机不可被 dial-in。建议：机器面（注册/心跳 TTL 判离线，复用租约 DB 时钟纪律）+负载/并发上限自报（与 Backend 自报四条同「如实声明」纪律）+拉取式派发（DB 认领即可）。

**E1（oekit/middleware）**——现状：`hmw.Middleware()` 只认 X-Trace-Id 头（hmw.go:67-93），自生成走 12 位 hex（traceid/core.go:27）；OTel server span（32 位）与日志/envelope trace_id 不同源，APM 按日志 trace_id 搜不到 trace；`traceid.FromSpanContext`（core.go:75-80）已备好桥但 hmw 未接。建议：hmw 增可选「span 优先」开关（otel SpanContext 有效时覆盖，缺省行为不变）；顺带暴露 IDLength 可配。宿主过渡：自建小中间件或网关恒传 32 位 X-Trace-Id（白名单 ≤64 已放行）。

**E2（oekit/timertask）**——现状：Task（interface.go:34-47）无 trace 字段；processTask（local.go:328-331）用后端自造 ctx 调 handler，Send 时 ctx 全丢；根包日志仅 slog.Default（logging.go:14-19）。建议：Task 增 TraceID（Send 时从 ctx 提取落 Task），执行时 ContextWith 回注 handler ctx；redis 后端随 member JSON 天然持久化。宿主过渡：HandleFire 入口自建 ctx 桥。

### 0.3.3 M1b 状态机重对成文（LoopForge 对读订正 4 落地，2026-12-02 批741）

§4.1 原状态机 `pending→running→awaiting_approval→delivered→failed/cancelled`（运行态照搬）
**作废**，按对读订正 4 重对为（实现于 internal/service/requirement，判据表钉测试）：

- **status = 工作流态**（落表）：`open(待处理) → in_progress(处理中) → done(已闭环) | failed(失败关闭) | cancelled(终态)`；
  done 仅经交付判定端点（报告确认/工单回写回执）可达——闭环必须过交付口径；cancelled 终态
- **delivery_state = 交付判定独立维度**（落表）：`''/delivered/reopened`——done 后挂新会话=复发
  （in_progress+reopened），工单复开/复发语义与 LoopForge DeliveryState 同构
- **运行态不落表**：running/awaiting_approval/pending_clarify 从关联会话派生
  （RequirementSvc.RunStates），看板徽标消费；LoopForge 同构（运行态由 run 推导）
- 合法迁移表（闭集）：open→in_progress|cancelled|failed；in_progress→cancelled|failed；
  done→in_progress(复发)|cancelled；failed→in_progress|cancelled；cancelled 终态
- 删除前置：有关联会话 409+原因；force=解除关联后删行（会话历史保留）
- 三通道自动建档幂等：部分唯一索引 (source_type,source_ref) WHERE <>manual（迁移 0007）；
  source_ref 推导=wh:<源>:<sha256(input)[:16]> / ticket:<源>:<工单键> / im:<通道>:<消息ID>
  （G59 定义钉死）；风暴限流=沿用各通道摄取层既有 per-source/per-channel 限频
- 新表登记：bq_requirement（ShapeOwnerOrTeam 新形状=creator OR 团队成员，无分享豁免）+
  tenant manifest 重生成 + 普查 13 表；creator 隔离 gormx/tenant 自动罩
- 来源三通道接线：webhook（deliver 后 best-effort）+ ticket（建链后 best-effort）+ im
  （internal/im Manager 消费侧 RequirementHook，SessionAPI 面零变更；msg.MsgID 为空跳过=
  无稳定身份不做弱幂等）

### 0.3.4 M1c 判据表交付与现状正名（2026-12-02 批743）

§4.3 重写后的交付面收敛为「成文+钉死+正名」（实查证明大部分硬边界**已存在**）：

- **判据表成文**：docs/POLICY_MODE_MATRIX.md——四档一句话文案基准（前端照抄）+ mode×risk 全格矩阵 + 执行/工具面裁决 + 硬边界八条（H1-H8 逐条代码证据+钉位）+超时催办正名+灰区仲裁器 v1 未接线留痕
- **契约测试**：internal/agents/policy_matrix_contract_test.go——**mode×risk 全格**钉死（14 格）对真实 seed 基座×上游矩阵；L4 全模式不代批（H1）+阈值钉 seed（H7：auto=2/full=3）+执行/工具面（H8 红线 nil/true/false 三态）
- **正名（G42/F26 实查结论）**：①审批超时=deny-by-default 三层**已存在**（ExpiredFor+AwaitDecision 惰性收敛+repo expires_at 过滤），M1c 无超时面新增；②**催办已存在**（SweepUnnotifiedRequests：创建实时卡+10min 补推卡=30min TTL 的到期前位点，每单两卡，失败不落标记下轮重推）——G42 交付口径由既有面满足；③**分离钳制可读文案已存在**（session_meta.go:224-226，403+指路文案「plan/confirm 不触放行可切，或请管理员关闭分离开关」；创建面同法钳制），切档 warn 级审计事件已有；④硬边界存量钉厚（L4 双确认/DecideSystem 拒 L4/过期单拒批/GrantSession L4 拒——approval_l4_test/decidesystem_test/gap_test 五文件）
- 审计门装配证据（run.go:1329）：LoadOverrides(seed 落盘副本)+clamp 只降不升+fail-fast；灰区仲裁器 LLMArbiter 配置存在 v1 未接线（nil=fail-safe 升人审，M0 #7 裁定不提 issue）

### 0.3.5A M1b-2（@ 注入）定性钉底（2026-12-02 实查）

- **前端 @ 语义实锤**：@=专家钉扎快捷面（Composer.tsx:255-273——选中=运行中钉扎 SetSessionPinned，**并从输入剥掉 @token**，「钉扎是会话属性不是消息内容」）；批 F 的「资源引用注入」是**另一语义**，两义共用一个 @ 符号会打架
- **M1b-2 定性**：@ 扩展为多类型候选——@专家→钉扎（既有语义不动）；@技能/@知识/@文件→结构化标记 `[@type:name]` 保留在消息里，后端轮次启动时解析标记→检索资源内容→注入 prompt 上下文（注入点=dialogHistory/user_input 装配段）。需双端协同（前端候选扩展+芯片渲染、后端标记解析+per 类型检索+词表钉测试），**独立成批实施**（M2a 并行期，不塞 M2a 本身）

### 0.2 裁定落定（2026-12-02 用户令「全都保留+按这个模式」）

§0.2 三问全部落定（用户授权主动拍板+建 issue 跟踪）：
1. **功能对等清单=全保留**：M2=全量对等重建（清单底稿 2026-12-02-m2-feature-inventory.md 全部条目保留）；M2a/b/c/d 工作项已拆 issue（枢纽仓 yi-nology/bianque）
2. **沙箱远程访问路径=宿主侧结构化代理（G47 路径 a）**：运维域凭据不进沙箱容器——自由命令经宿主侧代理触达远端（带审批+审计，复用 terminalx dispatchFn 面），沙箱只承担本地草稿/采集隔离；结构化只读工具走真机（二轮 A3 收紧维持）；M3 沙箱面据此解冻排期
3. **三套档位不收敛**：conv_mode（对话深度）/policy_mode（放行策略）/thinking（推理强度）语义正交；收敛=破坏词表契约+prompt_segments「只讲模式语义不写阈值」纪律；M2 前端照抄三切换器，收敛评估挂 M5（不承诺）
4. M1b-2（@ 注入多类型候选）双端 issue 同批建立

### 0.3.5 补充钉实（§8.6 之外的新事实；M1b-2 定性见上 0.3.5A）

- 前端仓批B3/C3/C5/C6 已适配批B1 {items,next_cursor} 破坏性变更与 delegate UI（前端 main 已推），后端+前端契约同窗成立。
- 批740 台账行 65529c1d 记录十七任务终审闭环；本程序 M1a 验收=继承批740 验收（全量 0 FAIL+lint 0+43 实弹契约指纹）。
- idl-gen 注释被吞第 9 次实弹（本会话亲历+原样补回，案底延续）。

---

## 1. 与既有 spec 的关系（防两 spec 打架）

旧 spec `2026-12-01-ux-overhaul-design.md`（已批准，方案 B）：

| 旧 spec 内容 | 处置 | 理由 |
|---|---|---|
| 批 A/B/C（契约线：错误码单源/keyset 分页/SSE 统一/审批 delegate/approved_steps DTO） | **保留，并入 M1a**（后端契约面；前端消费面移交 M2，见下方口径） | 契约不依赖前端形态；M1 领域底座建立在契约之上；F7/approved_steps 已由批737 落地 |
| 批 D/E/F（范式线：斜杠命令/@引用/排队/中断回填/计划模式/双模式） | **被本程序 M2 前端重写吸收** | 这些是「会话即产品」工作台的特性，新工作台按构造内置；不单独按旧前端实现一遍 |
| 批 G/H（视觉线：token 清理/三态组件/稳定 key/分包/巨石拆分） | **被本程序前端重写取代** | 重建的组件层按构造满足（token 单源/稳定 key/懒加载/小组件）；旧文件里的存量债随重写消亡 |

本 spec 不修改旧 spec 正文。批 A/B/C 执行口径（二轮审计修订 B6）：**后端契约面按原文执行；其前端消费面（ApiError errorCode 分派/keyset 分页消费/ErrorBoundary 等）移交 M2 新前端按构造落地，不按旧前端单独实现一遍**——否则 M1 做一遍、M2 重写扔一遍。

---

## 2. LoopForge 对标基线（调研结论，2026-12-02 抓取）

**定位**：腾讯开源自托管编码智能体交付平台（MIT）。主链路：聊天驱动 → Docker 沙箱 → LOOP 可视化工作流 → PR 交付 → 效能度量 → RSI 进化。与 bianque（运维诊断 Agent 平台）域同构：**需求 → 编排 → 运行 → 审批 → 交付 → 度量 → 进化**全生命周期。借鉴的是语义范式；Docker 沙箱、PR 追踪等编码域概念按运维诊断场景改译（PR→工单回写/修复验证）。

**证据等级标注（三轮审计 E14）**：本节语义来自 LoopForge README+design.md，而 design.md 实为**前端约定文档**，执行引擎语义系从交互规则反推。M0 第 11 项做 Go 后端源码级对读（引擎/审批/认领三面），反推语义与实现对账，差异回写本 spec；对账完成前 §4/§5 语义一律视为「候选语义」。

### 2.1 领域模型
- **LOOP**（版本化可视化工作流/SOP）：草稿/修订/发布/共享范围/健康指标；节点=画布，AI 编排助手生成草稿；子 LOOP 嵌套
- **Requirement**（需求）：优先级/责任人/环节状态（运行中/排队/待澄清/待确认/失败/已合入）；会话主需求可关联/更换/解除；删除前置条件+强制删除清理执行数据
- **Run**（运行）：顶层运行+子运行（子运行不计耗时分母）；进行中/排队/待确认/已暂停/已完成/失败/已取消/待指令
- **Node**：当前活动（扫光文字）/实时日志/模型信息/JSON 产物
- **Role**（角色）：prompt+执行器+模型+思考强度+rules+Skills+MCP+知识库开关；版本+版本历史
- **Runner**（执行机器）：平台机器/个人绑定/项目共享；负载/并发上限/自动分配
- **Schedule Job**（定时 AI 任务）：提示词任务+LOOP 自动派发；执行记录保留 200 条
- **Skill/知识中心**：来源（平台默认/自定义）、角色开关、候选→待审核→已写回/驳回
- **RSI（进化）**：问题→修改稿→回放→小范围试用→发布→观察→回滚；currentVersion/liveHash/drifted 版本核对

### 2.2 执行引擎语义
- **三级权限模式**：请求批准 / 帮我批准（独立审查自动决定，不弹卡不转人工）/ 完全权限
- **审批闸语义**：Human gate 节点暂停 run；待确认页每张卡是独立决策（确认通过/重试本节点/直接继续/不重试/取消流程/更新为最新 LOOP）；`timing=start` 建议 3 分钟超时交回 Agent 自行处理（**服务端不依赖浏览器**）
- **写外审批联动**：沙箱内原生操作默认执行；`git push` 等写沙箱外的命令需审批（审批面只在「写越界」时出现）
- **消息排队+Steer**：生成中新消息默认排队（可「立即发送」打断）；排队消息=引导/编辑/删除；停止立即中断无中间态
- **重跑/回放**：失败重试本节点；任意节点重跑；回放验证（历史样本换新正文重跑，成对样本统计效果）
- **幂等发布**：重复发布版本不变；保存相同内容不新增修订；试用/发布前核对线上基线（liveHash）
- **口径规则**：交付只在全部 PR 合入后按最后合入时间计一次；Token 缺失显示「未识别模型」不伪造；耗时只采终态顶层；部分失败不伪装全零

### 2.3 前端范式
- 全局壳：56px icon bar + 304px 二级侧栏（可拖动记忆宽度）+ 顶栏（视图自带 H1 时自动隐藏）
- 设计令牌单源 `--hui-*`；交互公约：悬停只改颜色、浮层单开、对话框统一排队（afConfirm/afPrompt/afAlert）、prefers-reduced-motion、e2e 钩子（#pageTitle 恒更挂载点）
- SSE 打补丁式状态徽标（呼吸灯/check/alert + 平滑过渡）；ECharts 实例注册表复用
- 研发效能=服务端聚合只读面（AnalyticsRepo，按日/周/月分桶）；报告导出=SSR SVG 自包含 HTML

### 2.4 沙箱/Worker
- per-run Docker 沙箱、每执行器每 run 私有 home（模型/MCP 配置）；平台 worker/沙箱/本地执行机三态
- 安全边界：Docker socket=宿主 daemon 控制，官方明示「面向可信团队」，不建议公网暴露

---

## 3. 对标映射与缺口定性

| LoopForge 面 | bianque 现状 | 缺口定性 |
|---|---|---|
| Requirement 实体+看板 | 会话即需求，无需求实体 | 后端新增实体+前端两页（M1/M2） |
| LOOP 版本化编排+设计器+模板市场 | **chains 已是 6 类节点可视化编排**（含 approval 闸/condition 路由/设计器/AI 助手；四轮评审订正） | 增量=版本化+子链+模板市场（M4）；先核宿主 graph_v3 再核 kernel（M0） |
| Run→Node 分层（节点状态/产物快照/实时日志/任意节点重跑） | 会话=run，步骤=step（approved_steps 批736/737 已有） | 分层补齐（M1）+kernel checkpoint 核查（M0） |
| Human gate/Needs review 每卡独立决策+超时交回 | approvals 页+approved_steps 部分放行 | 语义升级（M1） |
| 三级权限模式 | **policy_mode 四档已有**（confirm/auto/plan/full，运行中可切，L4 不豁免；四轮评审订正） | 判据表成文+硬边界复核只紧不松（M1c）；auto 判定器可否增强（M0） |
| 消息排队+Steer（托盘：引导/编辑/删除） | **队列抽屉与 takeover 打断均已有**（四轮评审订正） | 增量=编辑/引导+多副本拉模型（M1d/M2） |
| 沙箱 Docker per-run | **终端命令经 SSH 在目标主机执行**（四轮订正，非「本机执行」） | 前置问题待裁（G47）；裁定前 M3 沙箱面不排期 |
| Runner 池 | 宿主 `internal/cluster` 仅 22 行租约/认领底座 | 新增面（M3）+runtime cluster 核查（M0） |
| 定时 AI 任务+模板派发 | zeus/task 平台级+IM/webhooks/tickets 事件驱动 | 宿主新增面（M6） |
| 知识审核流（候选→待审核→写回/驳回） | knowledge 页+kbgroup | 宿主新增审核流（M5） |
| RSI 进化生命周期 | evals 页+evaltool | 宿主新增生命周期（M5） |
| 成本/效能度量+口径规则 | obs+llm_usage 记账 | 聚合面自建（M5）+kernel cost 核查（M0） |
| 研发效能 dashboard+SSR SVG 报告导出 | 无 | 前端新页（M5） |
| 全局壳/设计令牌单源/交互公约/e2e 钩子 | 侧栏+octop-tokens.css 单源 | 前端重写（M2） |
| 一键安装 | helm+deploy-43.sh | 宿主新增配方（M6） |

---

## 4. 后端大改设计（M1：领域底座）

### 4.1 Requirement 实体（新）

- 表 `bq_requirement`：id/title/priority/owner/status/source_type(webhook|ticket|im|manual)/source_ref/created_at/updated_at（**不含 session_id——二轮审计 B5 翻转 FK**）
- 状态机（学 LoopForge）：`pending(待澄清) → running → awaiting_approval → delivered → failed / cancelled`；删除前置条件=无活跃 run 或强制删除清理执行数据
- 绑定（FK 在会话侧，二轮审计 B5 翻转）：sessions 挂 `requirement_id`（可空）——一个需求可跨多个会话（重开/续诊），需求的 run 历史=按 requirement_id 反查会话，不因更换会话丢历史；会话可关联/更换/解除需求（学 LoopForge 关联语义）；需求列表/看板按状态列聚合
- 来源三通道：IM/webhooks/tickets 既有事件驱动面自动建需求（source_type 落档）；手动 Web 创建；**自动建需求幂等（三轮审计 E15 修订，四轮 F25）=部分唯一索引只约束自动来源**：`UNIQUE(source_type, source_ref) WHERE source_type <> 'manual'`（PG 部分索引；MySQL 用生成列+唯一索引；SQLite 支持部分索引）——手动创建 source_ref 为空不受约束，否则手动建两条同类需求会撞约束；风暴限流照旧
- 交付判定（PR 合入的运维诊断改译）：报告 delivered 判定=报告产出且处置建议确认（或工单回写完成），口径成文
- 迁移：新表 AutoMigrate 纯加表（批734 事故案底：不做列改名，双活迁移窗纪律）
- IDL：`idl/requirement.thrift`（idl-gen→ts-gen→映射三链，批737 正道纪律）

### 4.2 Run→Node 分层（补齐）

- session=Run、step=Node 的概念分层成文（LoopForge 顶层/子运行两层；bianque 链=子运行，链内步=节点）
- Node 面：状态徽标语义（呼吸灯/check/alert）/产物快照（JSON 产物字段）/实时日志面
- 节点级重跑语义：先 M0 核 kernel checkpoint/trajectory；框架可采纳则接线，否则宿主自建「步级重放」（重放=重新执行该步工具序列，前序产物为上下文）
- 耗时口径：只采终态顶层 run（学 LoopForge「子运行不计耗时分母」）

### 4.3 执行策略模式（四轮评审 G30 重写：不新增字段，沿用既有 policy_mode 四档）

> **本节原设计（新增三级 permission_mode）作废，原条目留痕于下。** 评审实锤：`policy_mode` 四档早已存在且用户可在运行中切换（`internal/model/session.go:60-64`、`internal/service/session/session_meta.go:212-226` SetPolicyMode、前端 Composer `/确认 /自动 /计划 /全放`）：`confirm`（缺省，变更前确认）/ `auto`（低风险系统代批）/ `plan`（只审不执行）/ `full`（L1-L3 代批）。原设计三档与之逐一对应（approve=confirm、auto_review=auto、full=full），属重复造轮子；**且原 `full`「两闸关闭直接放行」会拆掉既有「L4/灾难命令黑名单任何模式不豁免」法律=安全回退，禁止**。

重写后的设计（M1c 范围相应收缩）：
1. **四档语义成文为判据表**：grep 实查 policy 裁决矩阵，逐档写明「哪级自动放行/哪级弹卡/哪级硬拒」，作为前端文案与测试基线
2. **硬边界复核（只紧不松）**：`auto` 的「低风险」判据与 `full` 的 L1-L3 判据是否够硬——高危/不可逆永远不在代批范围；L4 不豁免法律写进契约测试钉死
3. **审批分离钳制成文**：`require_separate_approver` 开启时切 auto|full 被拒（既有行为），前端须给可读提示而非裸 403
4. **auto 档「谁做灰区裁决」能否扩展**（四轮 G46 订正）：原写「以 adjudicate Safe 语义为判据」——**该判据在宿主是空集**（`RetrySafety` 全仓零赋值，`internal/engine/runtimeface/tools.go:24-25` 注明「本仓工具幂等性未经逐个断言」），照做则 auto 档什么都不批；真实只读判据是工具名动词启发式+手工白名单（`runner.go:843-860`，有漏判前科），不可挪作自动批准依据。M0 #7 改核 **toolgate/policy 的 `Arbiter` 灰区仲裁缝与矩阵阈值面**，有增益才接
5. 斜杠命令沿用现有四条，不新增 `/policy`

- 会话级 `permission_mode`：`approve`（请求批准，现状缺省）/ `auto_review`（帮我批准）/ `full`（完全权限）
- `approve`（请求批准，现状缺省）：行为不变——bashguard 确认闸+副作用闸+审批收件箱。**「现状」须钉实（四轮 F26）**：M1c 开工第一步=grep 实查 bashguard/effects 当前的实际放行/拦截规则（哪些级别自动放行、哪些弹卡、哪些硬拒），把 approve 档语义写成判据表；**不得在未查清现状行为前动模式切换代码**——现状里若已有「低危自动放行」逻辑，它属于 approve 档固有行为，不是 auto_review 的差异点；auto_review 的差异点=在 approve 基础上**再**自动批哪一档（须显式列表，缺省为空=与 approve 等价，逐步放开）
- `auto_review`：**帮我批准**=独立审查自动决定，不弹卡不转人工。实现优先级：① oagentkit bashguard 若核查出「自动批准=模型独立审查」面则采纳；② 否则宿主自建 adjudicator——宿主已有两件现成件可复用（三轮审计 D12 订正路径：`internal/adjudicate` 不存在）：`internal/engine/scheduler/adjudicate`（宿主裁决器，批693 只裁决 Safe 动作的语义扩为「自动批准判定器」）+ `runtime/adjudicate` 宿主接线 `effect-adjudicate` 后台裁决循环（批695）
- **auto_review 硬边界（二轮审计 A4，红线级）**：只自动批 **Safe 只读/低危**动作（adjudicate 既有 Safe 语义为判据）；高危/不可逆动作**永远转人工**——「不弹卡」只适用于 Safe 档。编码域「帮我批准」（丢分支可重做）与运维域（真基础设施不可逆）风险级不同，不得照抄 LoopForge 全批语义
- `full`：两闸关闭（终端命令+副作用面直接放行），审计留痕（bq_audit 哈希链既有面），前端明显警示标
- 会话配置面/斜杠命令（/policy）双入口；审计记录 mode 变更

### 4.4 Needs review 每卡独立决策 + 超时交回

> **四轮评审重写（G42–G45，覆盖本节原设计，原文留痕于下）**
> - **G42 超时：现状已是三层 deny-by-default**——上游 gopkg/approval 的 `ExpiredFor`（Decide）+`AwaitDecision` 惰性收敛+repo `expires_at > now`，**过期是终态**，`Request` 结构无 policy 字段；超时结果=会话按失败收敛（`plan.go:377-380`）；已按风险分档超时。即：二轮 A2 担心的「超时自动放行」**本来就不存在**，我修的是一个不存在的问题。原 `timeout_policy(escalate|hold|cancel)` **作废**：`hold` 要同时改上游两处谓词+宿主 CAS+执行凭据 expiry 绑定，且（按代码结构推断、未实跑）挂起的会话会占满缺省 8 个在飞槽位→cluster 下 leader 停摆；`escalate` 无指派人模型可上报。**M1c 只交付：现状正名为 `deny`+「到期前 N 分钟催办通知」（不改状态、不延 expiry）**。`hold` 移出 M1，立项前提=上游 Request 增字段+槽位与等待解耦+指派模型成文。
> - **G43 三轮 D12 订正本身是错的**：`internal/engine/scheduler/adjudicate` 是**诊断结论合议层**（`judge.go:3-5`，输入 `[]protocol.Report`，`RunVerdictJudge`），与动作审批无关；`effectgate` 是崩溃后未知态对账器且不起 goroutine（`effectgate.go:22`）。§13 把它列为「候选底座」作废。真候选=toolgate `Arbiter` 灰区仲裁缝 / `DecideSystem` 代批路径 / leader 门控 `loopTicker`。
> - **G44 「建议类超时交回 AI 自理」钉死边界**：计划审批是**执行前闸**（plan=方案获批但不执行），「自理」只许收敛到不执行形态（`FinalizePlanOnly`），禁止读成「自行决定是否继续」；安全类/建议类分类**只由服务端按 `request_type` 推导**，禁客户端或模型写入（否则是提权面）。
> - **G45 delegate 落点未定义**：`ValidDecision` 只接受 approved|rejected、表无指派列、服务层零引用——是全新工作，不是一句话条目。须补状态迁移图+权限规则（不改 expiry、不豁免 `by != CreatedBy`、与审批分离开关的交互），升为独立设计项，M1a 只留占位。

- **审批卡决策集分两层（四轮 F27 解依赖倒挂）**：M1c 只落**审批层决策**——确认通过/部分放行（approved_steps 已有）/拒绝/转派（delegate）/取消会话；「重试本节点」依赖节点级重跑（**M3**）、「更新为最新版本」依赖工作流版本化（**M4**）——这两项**不在 M1c 范围**，各自里程碑到位后再加进决策集，不得提前写进 IDL 留空实现
- 超时分级（二轮审计 A2 订正，原「按策略放行」是安全洞）：**安全闸类审批超时永不自动放行**——到点只做升级通知（SLA 转派/逐级上报）或保持挂起/取消，绝不放行；**建议类**（AI 编排建议等非安全语义，学 LoopForge timing=start 3 分钟）才可超时交回 AI 自理。审批单挂 `expires_at`+`timeout_policy(escalate|hold|cancel)`，**服务端不依赖浏览器**。宿主已有两件现成机制（三轮审计 D13 订正）：`approvals.SweepExpired` 审批过期扫描（background.go，EventApprovalExpired 事件+metrics expired 均已有）与 `effect-adjudicate` 周期裁决循环（批695）——timeout_policy 是 SweepExpired 之上的策略扩展，不新建定时器
- 审批 delegate（旧 spec 批 C）：`decision=delegate`+`delegate_to`，审批权转移落审计
- 跨副本纪律：超时定时器禁止各副本各跑各的（双发）——leader 选举单实例执行或 DB 原子认领，见 §5A.3/§5A.8

### 4.5 消息排队 + Steer

> **四轮评审 G31 订正现状：队列与打断均已存在。** 排队抽屉含「立即执行/移除」（`src/components/session/SessionControls.tsx:74-105`）、队列端点族（router `/queue` `/promote` delete）、`injectInput(takeover)` 接管注入=中断当前轮立即开新一轮（`src/api/sessions.ts:121-133`，sessionStore 已处理 `steered`）。原「补 steer 语义」属重复建设。

真正的增量：
1. 排队项**编辑**与**引导**（引导=追加说明不抢跑；与 takeover「打断重开」的边界成文）
2. **多副本拉模型**（F28）：队列状态须实查现状是 DB 还是 pod 内存（M1d 开工首查），内存态则迁 DB
3. 轮次结束自动 promote 首条（接管旧 spec 批 E 条目）
4. 前端排队托盘体验（M2，建立在既有抽屉上而非新建）

- 后端：队列 API 族已有（批736 既有 queue/promote/delete）→ 补 steer 语义（运行中打断注入）：M0 核 kernel steer；框架可采纳则接线，否则宿主自建（当轮 LLM 调用前注入 user 消息=下一轮触发词）
- 跨副本纪律：队列状态 DB 单源，禁止 pod 内存态；**steer 投递机制（四轮 F28 钉实，原「送达所有权 pod」与 §5A.4 禁 pod 间总线矛盾）**：steer 只写 DB（queue 表），**持有 pod 的执行循环在每轮 LLM 调用前主动读 DB 取 steer**（拉模型，无 pod 间推送）——不依赖「找到持有 pod 并投递」；同 pod 可加内存通知做低延迟优化，但正确性只靠 DB 轮询点。见 §5A.2/§5A.3
- 前端：排队托盘（引导/编辑/删除）M2 落地

---

## 5. 执行面设计（M3）

### 5.1 Runner 池（执行机器池）

- 概念升级：cluster 包（多集群连接管理）→ Runner 池（**执行机器三态**：平台机器=43 等托管集群 / 个人绑定机器 / 项目共享机器；负载、并发上限、自动分配开关）
- Runner 注册/心跳/负载上报；run 派发时按「自动分配→优先共享→回退平台」选择
- 43 现实约束：产线是单机 ARM64；Runner 池模型按「多 Runner 注册、单平台 Runner 起步」设计，单机不阻塞模型落地
- 分布式纪律（§5A.6）：Runner 反向连接（dial-out）优先，NAT/防火墙友好；控制面多副本时任一副本可接待注册/心跳，任务派发经 DB 原子认领防双发；离线判定=心跳超时（DB 时间戳）
- 前端执行机器页（三态列表+负载+并发上限+自动分配开关）
- Runner 侧安全模型（三轮审计 E16）：凭据按最小授权下发（run 级子集，接批736 凭据子集签发语义）；动作审计回传落 bq_audit；个人绑定机器信任边界成文（Runner 只读拉任务，不反向开放控制面能力）

### 5.2 Docker per-run 沙箱（混合模型）

> **四轮评审 G47：本节前提错误，降级为「前置问题待裁」，裁定前 M3 沙箱面不排期。** 实锤：终端命令**经 SSH 在目标主机执行**（`tools/servers/terminalx/terminalx.go:74-82` `dispatchFn(host, command…)`），本机只是 `IsLocal(host)` 特例。后果：
> 1. per-run 容器只罩得住控制面侧进程，**罩不住 SSH/kubectl 触达的远端**。沙箱不带凭据无法诊断；带凭据则「越界」发生在网络上，容器文件系统边界看不见
> 2. 二轮 A3「不做事前破坏性分类」与「写越界才审批」**不能同时成立**——不分类就判不出越界
> 3. 工具服务**不感知模式**（`SafetyGate` 签名无模式入参；确认令牌是工具子进程进程内单例 `safety.go:204`，TTL 300s；宿主 `internal/` 对 `confirm_token` 零引用）→ 四档策略在终端闸上**没有落点**，两套确认系统互不相通
>
> **待裁前置问题（需用户裁定）**：自由命令面的远程访问走哪条路——(a) 宿主侧结构化代理（带审批，沙箱只承担本地草稿隔离，审批仍走现有 toolgate+方案提审）；(b) 凭据挂进沙箱（则必须给出 SSH/kubectl 出站代理的审计与拦截设计）。工具服务侧的模式通道（签名/有效期/绑定 run）**单独立项**。

- **混合模型裁定（二轮审计 A3 收紧）**：**自由命令面（terminalx/终端命令/Script 节点）一律沙箱**——不做事前破坏性分类（bashguard 分级只能覆盖已知模式，未分类命令落真机=裸奔；「沙箱内默认执行+写外审批」正是 LoopForge 语义的正着用）；**结构化只读工具**（MCP 采集/查询类，需真实集群访问）走真机
- per-run 沙箱：每 run 一个容器，私有 home（模型/MCP 配置挂载），run 结束回收；**sandbox backend 双形态**（§5A.5）：k8s 部署=集群原生 Pod/Job（K8s API+RBAC 最小权，不碰宿主 Docker socket）；本地/单机开发=Docker（LoopForge 式）；接口单一、按部署形态自动选择
- 审批联动：沙箱内原生操作默认执行；**写沙箱外**（真集群/真机操作）走审批闸——审批面只在「写越界」时出现（学 LoopForge）
- 安全边界成文：Docker socket=宿主 daemon 控制（LoopForge 官方警告沿用），沙箱镜像面/资源限额/网络策略入 runbook
- M0 先核 runtime containerbackend：隔离语义/私有配置/审批联动面可采纳则接线

### 5.3 节点级重跑/回放

- M0 核 kernel checkpoint/trajectory 后定性：采纳接线 or 宿主自建（重放=重新执行该步工具序列+前序产物上下文）
- 回放验证（RSI 前置）：历史 run 样本换新参数重跑，成对样本统计效果——M5 RSI 的机制底座

---

## 5A. 多副本与分布式部署形态（横切约束，2026-12-02 用户补充裁定）

单副本单机（43）只是形态之一；控制面多副本（HPA）与 Runner 分布式（跨集群/跨网段）为一等公民设计约束。**判定纪律：任何跨请求语义的状态一律 DB 单源；pod 内存态只许读加速。**

**存储前提（二轮 A1；四轮 G48/G49 订正）：多副本形态要求 PG**（宿主方言仅 `sqlite|postgres`，`internal/repo/open.go:35-51`；~~MySQL~~ 不存在；~~pgstore 既有能力~~ 是上游 runtime 的、宿主零引用）；**SQLite=单副本形态专用**（cluster 模式配 SQLite 启动即拒，`config.go:1105`）；~~不引入 Redis~~ cluster 模式**硬依赖** Redis。详见 §5A.0。

### 5A.0 四轮评审重写（独立评审实锤，覆盖 §5A 下文冲突表述）

**存储（G48/G49）**：宿主方言**仅 `sqlite|postgres`**（`internal/repo/open.go:35-51`；mysql 驱动仅 indirect）——全文「MySQL」作废；`pgstore` 是上游 goagent-runtime 的、宿主零引用，不构成宿主「既有能力」。**Redis 是既有直接依赖且 cluster 模式硬条件**（`internal/conf/config.go:1104-1124`：cluster 要求 postgres+redis.addr+approval.secret+凭证主密钥）——§11「不引入 Redis／协调面=PG 单源」作废。

**派发模型（G50）**：「ownership 锁（DB 租约）」**不存在**（`model/session.go:16` `Owner` 普通字符串，无 TTL/fencing）。现状 cluster=**leader-only 派发**（`internal/service/common/dispatcher.go:21-24,61` `if !d.isLeader() { continue }`）：HPA 副本只扩 API/SSE，**不扩执行**，leader 是在飞执行的 SPOF。§5A.2「leader 选举不承载 per-request 语义」为假。**摘 `isLeader` 门=行为变更，M1d 须显式裁定做不做**；摘了之后才暴露的会话键控进程内状态 8 项（取消句柄表/每会话 agentloop/审批 waiter/到期定时器/bashguard 确认令牌/派发槽位/事件总线 Hub/交互终端会话）逐项标「只读加速／须迁 DB／须改控制事件」。`internal/cluster`=pglease 租约+会话认领底座（22 行，`ClaimPendingSessions` PG 分支 `FOR UPDATE SKIP LOCKED` **已有可用**）；`internal/leader`=全局作业门且 **fail-open**（`leader.go:23-27`）——两套机制，不得合并引用。

**纪律修正**：
- **G52** `internal/leader` fail-open → **有外部副作用的动作只许走 DB CAS 认领；leader 门只用于幂等清扫**。「leader 或认领」二选一作废
- **G53** 跨副本动作复用**既有「控制事件+执行副本轮询」**模式（`WatchCancelRequests`，`session_svc.go:546-559`；`ErrSteered` 已存在；队列数据面已在 `bq_session_input`）——F28 拉模型的实现落点=新增 `session_steer_requested` 控制事件，**不新建所有权路由**
- **G54** 纪律扩面：「副本本地状态（**内存与文件系统**）不得承载跨请求语义」——附件目录/工具输出溢出存档/**目标主机改前内容归档（回滚依据）**/本地知识库 cases 均为 pod 本地盘，逐项裁共享卷或随 pod 消亡
- **G55** cluster 前提补齐：共享密钥三件+连接池（副本数×max_open ≤ PG max_connections 80%）+**RLS 仅 PG 生效、SQLite 全空操作**→「双 pod+PG」测到的隔离强度不能外推到 43 SQLite，验收加 SQLite 租户谓词等价用例

**验收环境（G56）**：cluster 模式 leader-only 下「双 pod 竞态」**无竞争、空过**；真竞争只在 `standalone+PG`。43 离线拿不到 PG 镜像且在产线节点起第二套栈与「产线不断供」相冲 → **CI 容器 PG 为唯一验收环境**；用例须写明 mode、密钥预置、并发注入方式与断言（两侧认领尝试计数>0、同一会话恰一侧成功）。M1c 单副本验收，多副本语义并入 M1d 回归。

**其余**：**G57** §5A.7「ownership 移交」不存在（编排是进程内 goroutine；缺省恢复=failed；`resume_interrupted` 是轮级重规划且缺省关、43 未配）；回收时延（租约 60s+30s 宽限／静默 10min）超 k8s 缺省 30s 宽限期——须写明滚动窗口上界与超时后 fail/resume，多副本形态 `resume_interrupted=on` 列为前提。**G58** `max_inflight` 是单副本上限，HPA 把 LLM 并发上限乘以副本数——写明 HPA 上限与供应商配额折算，或全局并发治理列前置。**G59** `bq_requirement` 补 `creator`/`team_id` 并登记 tenantpolicy（`docs/tenant_tables.txt` 机器判定）；`source_ref` 推导规则（告警指纹+时间窗）与限流键待定义。**文档漂移**：`docs/SCALE_DESIGN.md` 称「任一副本的 dispatcher 可认领」与代码不符，须订正。

### 5A.1 部署形态矩阵

| 形态 | DB | 定位 |
|---|---|---|
| `standalone`+SQLite（43 现状） | SQLite | 本 pod 派发 / LocalBackend 定时器；全功能基线 |
| `standalone`+PG | PG | **各 pod 都认领**（唯一有真竞争的形态）/ 定时器各跑、靠唯一约束裁定 |
| `cluster`（一等公民目标形态） | **PG+Redis+共享密钥三件** | **仅 leader 派发**（`dispatcher.go:61`）/ RedisBackend；HPA 副本只扩 API/SSE、**不扩执行** |
| 分布式 Runner（跨集群/跨网段，如 43+106+用户集群） | 控制面同上 | M3 Runner 池设计边界；Runner 侧 dial-out（宿主 `internal/cluster` 是租约/认领底座，非多集群连接管理） |

### 5A.2 单写者与所有权

- 同一会话/run 同一时刻至多一个 pod 执行：ownership 锁（DB 租约）定位「谁持有会话」；**跨副本动作一律「写 DB 状态、持有者轮询取」（四轮 F28 拉模型）**——steer/取消/审批决定都是写 DB，持有 pod 在执行循环的安全点（每轮 LLM 调用前、工具调用前）读 DB 生效；不做 pod 间投递（§5A.4 禁 pod 间内存总线，连接面无 pod 亲和，投递模型无落点）
- internal/leader + internal/cluster 既有件盘点复用；M0 增核 kernel `ownership/coord/drain/watchdog/reconcile`（框架机制件，见 §9 表 #9）
- 取消语义跨副本统一（旧 spec B7 案底：本副本 200 vs 他副本 202）→ 统一 202-accepted + 轮询终态，前端按业务码分派不按 HTTP 分支猜测

### 5A.3 共享状态与原子认领

- 队列/Steer/审批超时定时器/定时任务/幂等发布基线核对：全部 DB 单源；跨副本动作 = **DB 原子认领（claim）模式**——PG 用 `SELECT ... FOR UPDATE SKIP LOCKED` / `DELETE ... RETURNING` 认领原语（宿主 `ClaimPendingSessions` 已有，`repo_session.go:337-377`）；SQLite 形态=单副本豁免（无并发认领面）
- leader 选举仅用于「单实例后台作业」类（定时器扫描/清理/聚合），不承载 per-request 语义
- 内存缓存只作读加速，失效以 DB 为准（批734 案底：ctx 形态盘点盲区——认领站点同样全查裸 ctx）

### 5A.4 SSE 跨副本

- 现状 DB 兜底轮询（每流 1 QPS 量级）天然跨副本，保留为可达性兜底；M1 契约批 B 的 fanout 增效按「**同 pod** 共享订阅」实现，不得引入 pod 间内存总线
- 跨副本事件到达性以 DB 为准：客户端断线重连+游标续传既有件（不重构承诺沿用）

### 5A.5 沙箱 k8s 原生形态（M3 修正）

- 控制面部署于 k8s 时，per-run 沙箱=**集群原生 Pod/Job**：控制面经 K8s API 创建（ServiceAccount+RBAC 最小权），**不依赖宿主 Docker socket**
- 本地/单机开发形态=Docker socket（LoopForge 式）；运行时按部署形态自动选择 backend（`docker | k8s-job`），接口单一
- 沙箱网络策略/资源限额/节点亲和（数据面贴近 Runner 机器）入 runbook；安全边界成文沿用 §5.2
- 沙箱基镜像供给（三轮审计 E17）：43 离线现实（批729 案底：镜像库清空+源四堵）——基镜像走私有 registry/离线拼装配方，沙箱运行面禁公网拉取依赖

### 5A.6 Runner 分布式（M3 修正）

- **Runner 反向连接（dial-out）优先**：Runner 主动向控制面建连/轮询领任务，NAT/防火墙友好（106 与 43 非同网段是既有现实）
- 控制面多副本：任一副本可接待 Runner 注册/心跳；任务派发经 DB 原子认领防双发；连接面无 pod 亲和要求
- 心跳/负载上报写 DB 单源；Runner 离线判定=心跳超时（DB 时间戳），不依赖单 pod 内存态

### 5A.7 优雅停机与恢复

- pod 滚动更新：SSE 先排空（drain 窗口），在途 run 经 ownership 移交或租约超时回收 → resume_interrupted 既有面（批693）续跑
- 健康探针分 liveness/readiness：readiness 摘除后不接新 SSE/新任务认领，存量走完或移交
- 会话进程崩溃恢复=租约超时自动回收+重派（不依赖单 pod 存活）

### 5A.8 定时任务与后台作业（M6 修正）

- cron/定时器触发经 DB 原子认领（防多副本双发）或 leader-only 执行；执行记录+Trace ID 落库
- 审批超时交回（§4.4）同款纪律：leader 扫描或逐单认领，绝不多副本双发

---

## 6. 编排层设计（M4）

### 6.1 工作流版本化

- 工作流实体版本化：草稿/修订/发布/回滚；**幂等发布**（重复发布版本不变；保存相同内容不新增修订）
- 发布前基线核对（liveHash 式）：产线运行中版本 vs 设计稿漂移检测（drifted 标记）
- 共享范围：项目私有/团队共享/平台模板三档

### 6.2 节点类型扩面（学 LoopForge）

> **四轮评审 G32 重写：chains 已是用户可编辑的可视化编排层，M4 改为在其上做增量。** 实锤：图模型已有 6 类节点 `agent|tool|condition|approval|notify|execute`（`internal/agents/graph_v3.go:180-187`、`src/utils/chainGraph/types.ts:106`）——`approval`=人工闸门（即 Human gate）、`condition`=确定性分支（即条件路由）、`execute`=预置处置（≈Script 节点但走平台治理闭环）；节点级错误策略含 `fail-branch`；设计器 `ChainDagEditor`（1,012 行）+`utils/chainGraph`（2,303 行）已存在；自然语言生成草稿的 AI 编排助手已有（`src/api/chains.ts:127-135`）。原「chains=平台派发能力链、本节=新增用户可编排层」断言错误，照做会得到两套 DSL、两个设计器。下文「扩面」清单作废留痕。

M4 增量范围：
1. **版本化**：修订/发布/回滚/漂移检测（真缺口）
2. **子链节点**：链引用链（真缺口）
3. **确定性命令节点**：优先给既有 `execute` 加产物声明，不新建类型
4. 设计器沿用 ChainDagEditor，只加版本条与发布栏；「重做边」未定义，暂不立项
5. 模板市场（低优先）

- 现状：chains 钉链（hub chain.yaml 四节点）+ experts
- 扩面：**Script 节点**（确定性 shell，无 AI，产物声明+依赖门）/ **Human gate 节点**（人工闸，复用 4.4 审批基建）/ **子链节点**（嵌套）/ 条件路由+分支汇合 / 重做边
- 节点声明产物与依赖，依赖满足后引擎才启动该步（依赖门）
- 与 chains 的关系：chains=平台派发的能力链（保持）；本节=用户可编排层（新增）。两层并存，编排层可引用 chains 作为子链节点
- M0 先核 kernel 编排层（dispatch/scheduling/delegate/handoff 有机制件无编排 DSL）→ issue 或宿主自建 orchestration 包裁定

### 6.3 可视化设计器（前端）

- 画布：节点/边/条件路由/重做边；版本发布/回滚 UI；AI 编排助手（低优先，M4 尾）
- 模板市场：版本化模板+新需求自动派发 LOOP（低优先）；**域澄清（审计 C10）=工作流模板归 workflows 域**，与既有插件市场（hub 包扩展中心）并存不混同

### 6.4 定时任务（M6 并入此处设计）

- AI 定时智能体任务：提示词任务+工作流自动派发；执行记录轮转保留（LoopForge 200 条口径）；Trace ID 贯穿（32 位 trace= 与日志一致，一键复制排障）

---

> M4 范围=版本化+节点类型+设计器+模板市场（模板市场与定时任务均低优先可后移至 M6）。
---

## 7. 度量与进化设计（M5）

### 7.1 成本核算

- 牌价表（模型→单价）+ llm_usage 归集（按日/责任人/模型分桶）；「未识别模型」不伪造口径成文
- M0 先核 kernel cost/budget 聚合 API；可采纳则接线，不可则宿主自建聚合只读面（学 LoopForge AnalyticsRepo：筛选/计数/分页/概览全在服务端）

### 7.2 效能 dashboard + 报告导出

- 前端新页：总览（成功率/运行数/人工决策数/token 按日/周/月分桶）+ 交付面（诊断成功率/处置闭环率）
- SSR SVG 自包含报告导出（学 LoopForge 静态 HTML/SVG 导出）
- 口径规则成文：部分失败不伪装全零；耗时只采终态顶层 run

### 7.3 RSI 进化生命周期

- 改进任务生命周期：问题→修改稿（专家 prompt/规则/技能修订）→回放验证（5.3 机制底座）→小范围试用（按团队/用户范围）→发布→观察→回滚
- 版本核对：currentVersion/liveHash/drifted 三态（专家/技能/工作流版本 vs 产线运行版本）
- 复用 evals 页+evaltool 既有评测面为「观察」环节数据源

### 7.4 知识审核流

- 知识文档生命周期：候选→待审核→已写回/驳回；角色级开关（哪些专家启用知识审核流）
- 与 kbgroup 既有面整合，不另起炉灶

---

## 8. 前端重写设计（M2 一期 / M4 二期 / M5 三期）

### 8.1 底座裁定

- React+Vite 保留；~~api/types/runtime/store 四层保留~~ **保留集合按模块点名，见 §8.6（四轮评审：SSE 在 hooks、store 有 8 个文件耦合旧壳）**
- 重建范围：App.tsx/routes/壳（SideNav/TopBar）/components 全部/设计系统
- 组件库不换（antd v6 保留）。路由/数据层库裁定（审计 C8）：旧 spec「不引入 react-router/react-query」的前提=不重写前端仓，前提已被本程序推翻——**不再继承禁令**；默认沿用单源路由注册表模型（routes.ts 单源是好资产，保留其模型），react-router/react-query 是否引入由 M2 重写实测裁定（hash 深链/assetNavStore 深链翻译机器在新壳中仍显笨重则换，否则不换）

### 8.2 新壳 IA（M2）

- icon bar（56px 式业务导航+底部设置）+ 二级侧栏（304px 可拖动记忆宽度）+ 顶栏（视图自带 H1 时自动隐藏）
- 工作台组=侧栏导航（总览/会话/需求/审批/工作流/知识）；设置组=侧栏底部齿轮进入（能力/集成/管理三小节——既有 IA 延续）
- 视图迁移 strangler 式：新壳落地时旧视图先原样嵌入新壳，逐批重建迁移；迁移完成的旧文件删除
- e2e 钩子：#pageTitle 恒更挂载点 + 视图无自带 H1 判定逻辑

### 8.3 设计系统（M2）

- 令牌单源：octop-tokens.css 延续扩展为新 tokens（--bq-* 命名统一收编）；新增代码纪律=禁硬编码色值
- 交互公约成文（docs/ 交互公约.md）：悬停只改颜色不改布局、浮层单开、对话框统一排队、prefers-reduced-motion、错误态三态组件（EmptyState/ErrorState/RetryState）
- 路由级分包按构造满足（lazy+Suspense 骨架）；事件行稳定 key（事件 ID 作 key）

### 8.4 会话即产品工作台（M2，吸收旧 spec 批 D/E/F）

- 流式可见+工具卡（ZCode ToolCallBlocks 对标，批640 注册表延续）
- 排队消息托盘（引导/编辑/删除；立即发送=打断）+ Steer
- 中断回填（取消/失败/超时后草稿回填 Composer；sessionStore draft 持久化）
- 斜杠命令（/compact /model /expert /policy /share /fork /rename /export /help + 新增 /runner /mode）
- @ 引用（资源面板+chip；结构化标记 `[@type:name]` 后端注入——旧 spec 批 F 的后端增量**并入 M1b**（三轮审计 E18 钉落点））
- 计划模式（后端 plan_mode 复用审批机制——旧 spec 批 F **并入 M1c**（E18））
- 双模式切换（fast/deep）+/compact 上下文用量指示条（llm_usage 累计）——双模式落 **M1c**（后端 mode 配置已有，核对+暴露）
- 权限模式快捷切换（M1 permission_mode 的前端面）

### 8.5 迁移序（M2 一期 → M4 二期 → M5 三期）

- 一期：新壳+设计系统+工作台/会话/需求列表/看板/审批收件箱（核心链四页+总览）
- 二期：流程设计器（新页）+ 工作流列表重构 + 执行机器页
- 三期：效能 dashboard+RSI 工作台+知识审核流页+设置区全量迁移收尾（旧文件删尽=重写完成判据）
- 判据：~~旧 views/components 文件清零~~ **由 §8.6「功能对等清单」判据取代**（`src/views` 目录不存在；保留集合按模块点名）

「旧文件清零」指壳/components/views 层；api/types/runtime/store 四层按 §8.1 保留。

---

### 8.6 四轮评审修订（独立评审实锤，覆盖 §8 上文冲突表述）

**保留集合（取代 §8.1「四层保留」）**：SSE 接线不在四层内（在 `src/hooks/useSessionEvents.ts`、`useOverviewActivity.ts`）；hooks+utils 共 6,020 行原文无处置；store 有 8 个文件反向 import 壳/待重建组件。改为**按模块点名**：
- 保留：`api`、`types/api`（ts-gen 生成件+`envelope.ts`）、`runtime/projections`（保留目录与测试基座，**形状随会话工作台调整**——它是「事件→视图模型」投影而非传输层，§4.2/§4.4 会改其输出）、hooks 中 `useSessionEvents/useOverviewActivity/useConnectionGrace`、utils 中 `chainGraph/localStorage/usage/wireEvent/sessionStatus/coerce/toolName/noticeText`
- 域 store 保留 7 个（session/auth/theme/experts/workflows/assetScope/createSession）；**壳/组件 store 随重建** 8 个（pageHeader/workbench/assetNav/chainDraft/automationDraft/automationEditDirty/composerDraft/pluginManagement）
- 新约束（lint 钉）：store 不得 import components/routes
- sessionStore 是单会话单例——「需求跨多会话」/看板实时态需按会话 id 分片或另建多会话只读投影，列入会话工作台段

**功能对等清单（取代「旧文件清零」判据）**：会话域 66 文件 12,204 行含大量本 spec 未提的特性（BrainView 1,394 行、工作台坞四 Tab、TargetPendingCard/IntentRouteCard/PlanReportView/VerdictCard/SpawnCard/QuestionCard/ArtifactCard/SpillViewer/TodoProgressPanel、只读分享 ShareView、报告受众档位）。**M2 开工前出「现有页面×特性×去留（保留/合并/废弃）」清单，由用户裁定**；完成判据=「清单内保留项全部有对应用例」。另：`src/views` 目录不存在，视图在 `src/components/<域>/*View.tsx`。

**壳落地前置三条**：①会话视图内联在 `App.tsx:279-371`，须先抽成 `SessionView` 组件才能嵌入；②工作流/知识页 Tab 挂在旧壳标题行槽（`pageHeaderStore`），新顶栏须渲染 header 槽或把 Tab 切换器挪回视图内；③旧视图依赖 362 个全局 CSS 类名（含壳作用域规则），新壳须保留 `.page`/`.settings-embed` 容器类并整包加载旧 CSS 直到 M5，写明删除时点。

**路由**：页面→组件映射有三张手抄表（routes.ts / App.tsx / SettingsView 的 `ASSET_PANES` 非穷尽——漏登记渲染空白且编译不报错）；路由正则不支持路径段，实体作用域路由（需求详情/设计器版本/RSI 任务/节点日志）每页要另写正则；8 处独立 hashchange 监听。**M2 开工前定**：映射收敛为一张表并删 `ASSET_PANES`；实体路由方案二选一（判据=strangler 首日旧深链可用：`#/experts` 翻译、`#approval=`/`#session=` IM 回链）。路由器决定时点从「M2 实测」提前到「壳落地前」。

**令牌**：`octop-tokens.css` 已有 654 个 `--fn-*`；`--bq-*` 前缀已被品牌标占用（`styles.css:1661-1666`）。裁定：**保留 `--fn-*` 不改名**（迁移期零成本），`--bq-*` 不作全局令牌前缀。

**信息架构**：8 个新页面中执行机器/设计器/dashboard/RSI/知识审核流在 §8.2 无归属；`ROUTES` 缺驱动二级侧栏的字段。M2 开工前补完整两级 IA 表（每个现有页+新页一行），`ROUTES` 加 `section/icon/order/header`（顶栏隐藏用声明式字段，不做 DOM 探测）。

**M2 拆四段**：M2a 壳+令牌+旧视图原样嵌入（零行为变化）→ M2b 会话工作台 → M2c 需求列表+看板 → M2d 审批+总览。粗估一期新写 17k–22k 行（按存量与仓库历史速率折算，不含人力与并行度信息）。

**§8.4 改为「现状×增量」**：斜杠命令已有 11 条（`Composer.tsx:47-58`，含对话模式五切与 `/解钉`）——沿用现有词表只增补，`/mode` 与现有模式命令重复故不新增；双模式实为 `auto|quick|deep|general|explore` 五值而非 fast/deep，切换器已在 Composer；上下文指示 `ContextWindowRing` 已有；草稿持久化在 `composerDraftStore`（非 sessionStore）；计划模式=`policy_mode=plan` 已覆盖「只审不执行」，增量仅「批准后放行执行」（清偿批724 老缺口）。

**extapi**：挂件是后端仓内独立原生 JS（`internal/extapi/assets/widget.js`，由 `assets.go` 内嵌，不走前端构建链），前端重写不可能破坏其 SSE 帧——M2 验收改为「ExtApiView/ChainEmbedModal 重建后片段生成单测全绿」，「批700 判据」移到 M1a；`source_type` 加 `extapi`；extapi 发起的运行在四档策略/人工闸节点下的行为须定义（extapi 自钉 plan 策略，`internal/extapi/workflows.go:8-14`）。

---

## 9. M0 框架核查与 issue 清单（双实据纪律）

每项核查产出三值裁定：**采纳接线 / 自建 / 提 issue**。提 issue 遵守上游 issue 通用性纪律（库内通用视角，宿主定制内容全删，宿主实测只留一句中性佐证；提完回拉远端正文核盘）。

| # | 仓库·主题 | bianque 需求形状 | 待核包/API | 核查产出 |
|---|---|---|---|---|
| 1 | 宿主 graph_v3 → goagent-kernel·编排层 | chains 版本化/子链（M4） | **先核宿主 `internal/agents/graph_v3.go`**，再核 dispatch/scheduling/delegate/handoff | 版本化/子链能否由 kernel 机制件承接；确认缺口→issue |
| 2 | goagent-kernel·节点级重跑 | 任意节点重跑/回放重跑（4.2/5.3） | checkpoint/trajectory | checkpoint 语义覆盖面；缺口→issue |
| 3 | goagent-kernel·cost 聚合 | 按日/维度归集 token/cost（7.1） | cost/budget | 聚合 API 有无；缺口→issue |
| 4 | goagent-runtime·per-run 沙箱 | **先裁 §5.2 前置问题**（SSH 远程执行下的沙箱边界）再核 | containerbackend | 隔离语义可采纳性；缺口→issue |
| 5 | goagent-runtime·Runner 池 | 三态+负载+并发上限+自动分配（5.1） | runtime `cluster`（宿主 internal/cluster 仅租约/认领底座） | Runner 池语义有无；缺口→issue |
| 6 | goagent-kernel·排队+Steer | **steer 已存在（`ErrSteered`），核查对象=如何跨副本送达** | kernel steer + 宿主控制事件模式 | 跨副本送达缺口定性；缺口→issue |
| 7 | oagentkit·审批模式 | auto 档「谁做灰区裁决」能否扩展（4.3） | **toolgate/policy 的 `Arbiter` 与矩阵阈值面**（bashguard 是命令分级器，非裁决缝） | 先核既有 auto 判据；有增益才接 |
| 8 | oekit·trace 贯穿 | trace= 日志一致+前端一键复制（6.4） | trace/obs 相关件 | 贯穿面有无；预期缺口少 |
| 9 | goagent-kernel·多副本协调 | 摘 leader-only 门后的按会话所有权（5A.0） | ownership/coord/drain/watchdog/reconcile | 对照宿主 pglease+`ClaimPendingSessions`（SKIP LOCKED 已有）；缺口→issue |
| 10 | goagent-runtime·分布式集群面 | Runner dial-out/多副本接待（5A.6） | cluster | 连接模型语义；缺口→issue |
| 11 | Tencent/LoopForge·源码级对读 | §2.2 引擎语义系反推（E14） | LoopForge Go backend internal/（引擎/审批/认领三面） | 反推 vs 实现对账；差异回写本 spec |

---

## 10. 里程碑与验收判据

每批流程沿用项目惯例：现场核实 → 实现 → 测试 → commit → push → memory 记账 → 43 部署需用户令。

并行性与分支裁定（三轮审计 E19/E20）：M2 的壳/设计系统/令牌层不依赖 M1b-d 数据面，可与 M1b-d **并行开工**（M1a 契约先行仍是 M2 数据面页的前置）；分支=契约线沿用 feat/ux-contracts，领域线（M1b 起）另起 feat/lifecycle 或经用户裁定逐批直推。

| 里程碑 | 范围 | 验收判据 |
|---|---|---|
| M0 | 框架核查 11 项（含 LoopForge 源码级对读）+ issue 提报 + 采纳/自建裁定表 | 缺口清单成文；每项三值裁定有双实据；issue 已提并回拉核盘；LoopForge 反推语义对账差异回写 |
| M1a | 旧 spec 批 A/B/C 后端契约面（错误码单源/keyset 分页/SSE 统一/审批 delegate）；前端消费面移交 M2 | 全量 0 FAIL+lint 0+43 实弹（契约产线指纹） |
| M1b | Requirement（FK 会话侧）+Run-Node 分层成文+需求来源三通道 | 需求实体 CRUD+状态机+看板聚合 SQL 实弹 |
| M1b | Requirement（FK 会话侧）+Run-Node 分层成文+需求来源三通道+@ 标记后端注入 | 需求实体 CRUD+状态机+看板聚合 SQL 实弹；自动来源幂等（重复事件不建重复行） |
| M1d | **多副本语义地基**：显式裁定是否摘 `isLeader` 门+会话键控进程内状态 8 项逐项裁置（以既有两份台账为基线）+steer 跨副本控制事件+副本本地文件系统态裁置 | **CI 容器 PG**（`standalone`+PG 真竞争形态）竞态用例：两侧认领尝试计数>0、同一会话恰一侧成功；双 pod 下 steer N 秒内打断 |
| M1c | **policy_mode 四档判据表成文+硬边界复核（只紧不松）**+审批分离钳制可读提示+审批层决策集（通过/驳回/取消/部分放行）+超时语义正名（现状 deny-by-default 即「永不放行」）+到期前催办通知+delegate 独立设计项 | 判据表契约测试钉死（含 L4 不豁免/变更直调恒拒）+催办通知实弹+分离开关下切 auto/full 的可读提示；**单副本验收**，多副本语义并入 M1d 回归 |
| M2 | 前端重写一期，**拆四段**（M2a 壳+令牌+旧视图原样嵌入零行为变化 → M2b 会话工作台 → M2c 需求列表+看板 → M2d 审批+总览）；含 M1a 前端消费面落地 | 功能对等清单（用户裁定）保留项全有对应用例；CDP 走查（批727 配方）；ExtApiView/ChainEmbedModal 片段单测全绿；壳落地首屏不劣于基线（现 dist 未压缩约 3.6MB、零路由懒加载） |
| M3 | Runner 池+沙箱混合模型+节点级重跑 | Runner 三态 CRUD+派发实弹；沙箱 run 实弹（写越界审批联动）；重跑实弹 |
| M4 | **chains 增量**：版本化（修订/发布/回滚/漂移）+子链节点+模板市场（低优先）；设计器沿用 ChainDagEditor | 版本化幂等发布+漂移检测实弹；子链节点实弹；设计器版本条走查 |
| M5 | 成本/效能/RSI/知识审核流+前端三期收尾 | 旧文件清零判据+dashboard 聚合对账（服务端聚合 vs llm_usage 原始记账）+RSI 回放验证实弹 |
| M6 | 一键安装+定时任务 | start.sh 式配方+定时任务实弹（Trace 贯穿判据） |

多副本判据贯穿全里程碑：M1d（地基：租约/认领/队列）、M3（Runner 派发防双发）、M6（定时任务防双发）验收含**双副本竞态语义测试**——验收环境=**CI 容器 PG**（四轮 G56：43 离线拿不到 PG 镜像且与产线不断供相冲；cluster 模式 leader-only 下无竞争会空过，须 `standalone`+PG 形态；43 单机 SQLite 为最低验收形态，多副本语义不降级、不因 SQLite 缺席而免验）。**里程碑依赖链（四轮 F29 钉明）**：M1a 契约 → M1b 领域 → **M1d 认领地基 → M1c 审批升级**（原 M1c→M1d 顺序倒挂：审批超时扫描在多副本下防双发依赖认领机制）。

---

## 11. 非目标

- 不换后端框架（Hertz/Kitex/SQLite/GORM/SSE 底座保留）；不换前端组件库与状态管理（antd v6 保留）；~~不引入 Redis 新依赖——协调面=PG/MySQL 单源~~ **四轮订正：Redis 是既有直接依赖且 cluster 模式硬条件；方言仅 sqlite|postgres（§5A.0）**
- 不做**多控制面跨区域多活**（边界=单控制面多副本 + 分布式 Runner dial-out；跨区域只做 Runner 侧分布式，控制面数据面单套 DB）
- 不动 kylin/106 对接面与 hub 包生态（chains 钉链保持，编排层引用不改造）
- 不做 LoopForge 的 Git 平台深度集成（PR 追踪改译为工单回写/修复验证，不接 GitHub/GitLab 平台）
- 不做 Docker socket 直通公网部署形态（安全边界沿用 LoopForge 官方警告）
- 旧 spec 批 D/E/F/G/H 不按旧前端单独实现（被本程序吸收/取代，见 §1）

---

## 12. 风险登记

| 风险 | 预案 |
|---|---|
| 产线不断供 vs 大重构 | 每里程碑独立可部署；43 hostPath 原地覆盖+版本失配闸配方沿用；破坏性 schema 变更走批734 双活窗纪律（只加表/列，不改名） |
| 框架缺口伪缺口（宿主接线缺口误提 issue） | M0 双实据纪律；批732 案底（五条裁定三错） |
| 前端重写与并行会话赛跑 | strangler 式迁移+每批触面隔离全绿后再提交；活跃期禁 stash（批665 事故案底） |
| LoopForge 安全语义照抄风险（二轮审计实锤两处已收窄：超时自动放行/帮我批准全批） | 每面落 §3 映射表逐项对账；**安全闸类语义（审批超时/自动批准/写外判定）逐条过运维域收窄问**：可重做吗？不可逆吗？；改译点（PR→工单回写/交付判定口径）成文入验收判据 |
| 沙箱安全边界 | Docker socket=宿主 daemon 控制（LoopForge 官方警告沿用）；沙箱镜像/资源限额/网络策略入 runbook；写越界审批联动必测 |
| 契约批（旧 A/B/C）部署窗 | sessions 列表响应形状破坏性变更→前后端同窗切换（旧 spec §7 预案沿用） |
| 多副本竞态（双发/丢失/内存态漂移） | DB 原子认领+单写者纪律（§5A.0）；**leader 门 fail-open——有外部副作用的动作只许 DB CAS 认领**；CI 容器 PG 竞态用例；批734 ctx 形态盘点纪律延伸到认领站点 |
| 副本本地状态残留（内存+文件系统） | **以既有 SCALE_DESIGN.md / CONTROL_PLANE_LEADER.md 为基线做增量**（background.go 已标 leader 10 处/replica 18 处）；摘 `isLeader` 门后 8 项会话键控状态逐项裁置；附件/溢出存档/改前归档/本地知识库=文件系统态同办（注意 SCALE_DESIGN「任一副本可认领」已与代码不符） |
| 范围蔓延 | 核心链先行裁定；模板市场/AI 编排助手标低优先可后移；每里程碑独立可停 |

---

## 13. 既有资产与批系衔接（防重复造轮子）

| 既有面 | 衔接 |
|---|---|
| approved_steps 部分放行（批736/737） | §4.4 决策选项集的地基 |
| 队列数据面（`bq_session_input`，既有）+takeover/`ErrSteered`+跨副本取消控制事件 | §4.5 地基；增量=跨副本 steer 控制事件+编辑/引导 |
| ~~adjudicate 裁决件~~ **四轮订正：`scheduler/adjudicate` 是诊断结论合议层，与动作审批无关，不作候选底座** | §4.3 灰区裁决真候选=toolgate `Arbiter`/`DecideSystem`/leader 门控 `loopTicker`（有增益才接） |
| ZCode ToolCallBlocks 工具卡注册表（批640） | §8.4 工具卡延续 |
| ToolArgsModel 出站收敛/temperature/MCP 启停（批718/724/738） | 工具面保持 |
| creator 隔离（批733/734） | 新实体全挂 admit ctx 注入+强制谓词 |
| 契约线批 A/B/C（旧 spec） | §4 前置；sessions keyset 分页/错误码/SSE 统一先行 |
| hub 包生态（chains/插件市场/技能） | M0 采纳/自建裁定涉及时才触碰；M4 编排层引用不改造 |
| extapi 挂件双出口 | 兼容承诺延续：只加不删；每批批700 判据回归 |
| 43 部署配方（hostPath 原地覆盖+版本失配闸+健康闸三层） | 全程沿用 |
| memory/审计哈希链/访问日志/评测 evaltool | M5 RSI 观察环节数据源；审计留痕面延续 |
