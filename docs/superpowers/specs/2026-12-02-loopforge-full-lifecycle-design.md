# bianque × LoopForge 全生命周期改进 — 设计文档

- 日期：2026-12-02
- 状态：三轮审计修订完成（二轮 11 项+三轮 9 项），待用户审阅（修订记录见 §0.1）
- 参照物：Tencent/LoopForge（MIT，语义范式对标）+ MCode/ZCode 会话即产品范式（2026-12-01 头脑风暴结论合并）
- 仓库：后端 `bianque-service/`（大改）、前端 `bianque-frontend/`（重写，React 底座重建）
- 前置讨论：[[2026-12-01-ux-overhaul-design.md]]（关系见 §1）

---

## 0. 裁定记录（用户已拍板，2026-12-02）

| 决策点 | 裁定 |
|---|---|
| 重构深度 | **前端重写 + 后端大改**（可破坏性重构） |
| 前端底座 | **React 底座重建**：api/types/runtime/store 四层保留，壳+组件层+设计系统+页面全重建 |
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
| LOOP 版本化编排+设计器+模板市场 | workflows 页+chains 钉链（hub chain.yaml） | 宿主大重构面（M4）+kernel 编排层核查（M0） |
| Run→Node 分层（节点状态/产物快照/实时日志/任意节点重跑） | 会话=run，步骤=step（approved_steps 批736/737 已有） | 分层补齐（M1）+kernel checkpoint 核查（M0） |
| Human gate/Needs review 每卡独立决策+超时交回 | approvals 页+approved_steps 部分放行 | 语义升级（M1） |
| 三级权限模式 | bashguard+effects 两闸硬编码，无用户可切模式 | 宿主语义升级（M1）+oagentkit bashguard 核查（M0） |
| 消息排队+Steer（托盘：引导/编辑/删除） | 队列 API 已有（批736 既有机制），无排队托盘交互面+无 Steer | 宿主接线（M1 后端/M2 前端）+kernel steer 核查（M0） |
| 沙箱 Docker per-run | terminalx+bashguard 本机执行 | 新增面（M3）+runtime containerbackend 核查（M0） |
| Runner 池 | cluster 包（多集群连接管理） | 概念升级（M3）+runtime cluster 核查（M0） |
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
- 来源三通道：IM/webhooks/tickets 既有事件驱动面自动建需求（source_type 落档）；手动 Web 创建；**自动建需求幂等（三轮审计 E15）=UNIQUE(source_type, source_ref) 去重+风暴限流**——事件重复/风暴不得炸出重复需求行
- 交付判定（PR 合入的运维诊断改译）：报告 delivered 判定=报告产出且处置建议确认（或工单回写完成），口径成文
- 迁移：新表 AutoMigrate 纯加表（批734 事故案底：不做列改名，双活迁移窗纪律）
- IDL：`idl/requirement.thrift`（idl-gen→ts-gen→映射三链，批737 正道纪律）

### 4.2 Run→Node 分层（补齐）

- session=Run、step=Node 的概念分层成文（LoopForge 顶层/子运行两层；bianque 链=子运行，链内步=节点）
- Node 面：状态徽标语义（呼吸灯/check/alert）/产物快照（JSON 产物字段）/实时日志面
- 节点级重跑语义：先 M0 核 kernel checkpoint/trajectory；框架可采纳则接线，否则宿主自建「步级重放」（重放=重新执行该步工具序列，前序产物为上下文）
- 耗时口径：只采终态顶层 run（学 LoopForge「子运行不计耗时分母」）

### 4.3 三级权限模式（统一两闸）

- 会话级 `permission_mode`：`approve`（请求批准，现状缺省）/ `auto_review`（帮我批准）/ `full`（完全权限）
- `approve`：现状缺省——bashguard 确认闸+副作用闸+审批收件箱，行为不变
- `auto_review`：**帮我批准**=独立审查自动决定，不弹卡不转人工。实现优先级：① oagentkit bashguard 若核查出「自动批准=模型独立审查」面则采纳；② 否则宿主自建 adjudicator——宿主已有两件现成件可复用（三轮审计 D12 订正路径：`internal/adjudicate` 不存在）：`internal/engine/scheduler/adjudicate`（宿主裁决器，批693 只裁决 Safe 动作的语义扩为「自动批准判定器」）+ `runtime/adjudicate` 宿主接线 `effect-adjudicate` 后台裁决循环（批695）
- **auto_review 硬边界（二轮审计 A4，红线级）**：只自动批 **Safe 只读/低危**动作（adjudicate 既有 Safe 语义为判据）；高危/不可逆动作**永远转人工**——「不弹卡」只适用于 Safe 档。编码域「帮我批准」（丢分支可重做）与运维域（真基础设施不可逆）风险级不同，不得照抄 LoopForge 全批语义
- `full`：两闸关闭（终端命令+副作用面直接放行），审计留痕（bq_audit 哈希链既有面），前端明显警示标
- 会话配置面/斜杠命令（/policy）双入口；审计记录 mode 变更

### 4.4 Needs review 每卡独立决策 + 超时交回

- 每张审批卡独立决策集合（批736/737 approved_steps 已奠基：勾选+SKIPPED 双保险）：扩为统一「决策选项集」——确认通过/重试本节点/直接继续/不重试/取消/更新为最新版本
- 超时分级（二轮审计 A2 订正，原「按策略放行」是安全洞）：**安全闸类审批超时永不自动放行**——到点只做升级通知（SLA 转派/逐级上报）或保持挂起/取消，绝不放行；**建议类**（AI 编排建议等非安全语义，学 LoopForge timing=start 3 分钟）才可超时交回 AI 自理。审批单挂 `expires_at`+`timeout_policy(escalate|hold|cancel)`，**服务端不依赖浏览器**。宿主已有两件现成机制（三轮审计 D13 订正）：`approvals.SweepExpired` 审批过期扫描（background.go，EventApprovalExpired 事件+metrics expired 均已有）与 `effect-adjudicate` 周期裁决循环（批695）——timeout_policy 是 SweepExpired 之上的策略扩展，不新建定时器
- 审批 delegate（旧 spec 批 C）：`decision=delegate`+`delegate_to`，审批权转移落审计
- 跨副本纪律：超时定时器禁止各副本各跑各的（双发）——leader 选举单实例执行或 DB 原子认领，见 §5A.3/§5A.8

### 4.5 消息排队 + Steer

- 后端：队列 API 族已有（批736 既有 queue/promote/delete）→ 补 steer 语义（运行中打断注入）：M0 核 kernel steer；框架可采纳则接线，否则宿主自建（当轮 LLM 调用前注入 user 消息=下一轮触发词）
- 跨副本纪律：队列状态 DB 单源，禁止 pod 内存态；steer 注入必须送达**持有会话所有权的 pod**（经所有权锁定位），见 §5A.2/§5A.3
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

**存储前提（二轮审计 A1 补，全章成立的前提）：多副本形态要求 PG/MySQL**（GORM 双方言+pgstore 既有能力，批663 案底）；**SQLite=单副本形态专用**——SQLite 是单写者文件库，多 pod 共享卷并发写不可靠，不作为多副本协调面。部署文档/启动自检明示该约束（SQLite+多副本配置=启动告警）。

### 5A.1 部署形态矩阵

| 形态 | DB | 定位 |
|---|---|---|
| 单副本单机（43 K3s 单节点，现状产线） | SQLite（现状） | 全功能基线，每里程碑的最低验收形态 |
| 控制面多副本（HPA，多 pod） | **PG/MySQL（硬前提）** | 一等公民：M1/M3/M6 全部按多副本语义实现+验收；双副本竞态验收形态=双 pod+PG（43 加 PG 或 CI 容器 PG） |
| 分布式 Runner（跨集群/跨网段，如 43+106+用户集群） | 控制面 DB 同上 | M3 Runner 池设计边界；控制面单套，Runner 侧 dial-out |

### 5A.2 单写者与所有权

- 同一会话/run 同一时刻至多一个 pod 执行：ownership 锁（DB 租约）定位「谁持有会话」；steer/取消/续跑动作路由到持有 pod 或经 DB 状态转移生效
- internal/leader + internal/cluster 既有件盘点复用；M0 增核 kernel `ownership/coord/drain/watchdog/reconcile`（框架机制件，见 §9 表 #9）
- 取消语义跨副本统一（旧 spec B7 案底：本副本 200 vs 他副本 202）→ 统一 202-accepted + 轮询终态，前端按业务码分派不按 HTTP 分支猜测

### 5A.3 共享状态与原子认领

- 队列/Steer/审批超时定时器/定时任务/幂等发布基线核对：全部 DB 单源；跨副本动作 = **DB 原子认领（claim）模式**——PG 用 `SELECT ... FOR UPDATE SKIP LOCKED` / `DELETE ... RETURNING` 认领原语，MySQL 用单行 UPDATE 抢占；SQLite 形态=单副本豁免（无并发认领面）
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

- React+Vite 保留；**api/types/runtime/store 四层保留**（SSE 接线/类型契约/状态管理已实弹验证）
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
- 判据：旧 views/components 文件清零（保留 api/types/runtime/store 四层）

「旧文件清零」指壳/components/views 层；api/types/runtime/store 四层按 §8.1 保留。

---

## 9. M0 框架核查与 issue 清单（双实据纪律）

每项核查产出三值裁定：**采纳接线 / 自建 / 提 issue**。提 issue 遵守上游 issue 通用性纪律（库内通用视角，宿主定制内容全删，宿主实测只留一句中性佐证；提完回拉远端正文核盘）。

| # | 仓库·主题 | bianque 需求形状 | 待核包/API | 核查产出 |
|---|---|---|---|---|
| 1 | goagent-kernel·编排层 | 用户可编排版本化工作流（M4） | dispatch/scheduling/delegate/handoff/protocol | 机制件 vs 编排 DSL 缺口定性；确认缺口→提 issue |
| 2 | goagent-kernel·节点级重跑 | 任意节点重跑/回放重跑（4.2/5.3） | checkpoint/trajectory | checkpoint 语义覆盖面；缺口→issue |
| 3 | goagent-kernel·cost 聚合 | 按日/维度归集 token/cost（7.1） | cost/budget | 聚合 API 有无；缺口→issue |
| 4 | goagent-runtime·per-run 沙箱 | Docker per-run+私有 home+审批联动（5.2） | containerbackend | 隔离语义可采纳性；缺口→issue |
| 5 | goagent-runtime·Runner 池 | 三态+负载+并发上限+自动分配（5.1） | cluster | Runner 池语义有无；缺口→issue |
| 6 | goagent-kernel·排队+Steer | 排队托盘+打断注入（4.5） | kernel steer + agentloop 输入模型 | steer 语义覆盖面；缺口→issue |
| 7 | oagentkit·审批模式 | 帮我批准=独立审查自动决定（4.3） | bashguard | 自动批准面有无；缺口→issue |
| 8 | oekit·trace 贯穿 | trace= 日志一致+前端一键复制（6.4） | trace/obs 相关件 | 贯穿面有无；预期缺口少 |
| 9 | goagent-kernel·多副本协调 | 单写者/任务认领/drain/看门狗（5A） | ownership/coord/drain/watchdog/reconcile | 机制可采纳性；缺口→issue |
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
| M1c | 三级权限模式（auto_review Safe 硬边界）+Needs review 决策集+超时分级（安全闸永不放行） | 审批语义三值实弹（approve/auto_review/full 各一）+超时分级实弹 |
| M1d | 排队/Steer 后端+所有权认领（M1 多副本语义主战场） | 双副本竞态测试钉死（双 pod+PG）；steer 送达所有权 pod 实弹 |
| M2 | 前端重写一期（新壳+设计系统+核心链五页+工作台范式；含 M1a 前端消费面落地） | 新壳下核心链五页全走查 PASS；CDP 走查（批727 配方）；extapi 批700 判据回归；dist 首屏对比 |
| M3 | Runner 池+沙箱混合模型+节点级重跑 | Runner 三态 CRUD+派发实弹；沙箱 run 实弹（写越界审批联动）；重跑实弹 |
| M4 | 工作流版本化+节点类型+设计器+模板市场 | 版本化幂等发布实弹；Script/Human gate/子链节点实弹；设计器走查 |
| M5 | 成本/效能/RSI/知识审核流+前端三期收尾 | 旧文件清零判据+dashboard 聚合对账（服务端聚合 vs llm_usage 原始记账）+RSI 回放验证实弹 |
| M6 | 一键安装+定时任务 | start.sh 式配方+定时任务实弹（Trace 贯穿判据） |

多副本判据贯穿全里程碑：M1d（定时器/队列/认领）、M3（Runner 派发防双发）、M6（定时任务防双发）验收含**双副本竞态语义测试**——形态=**双 pod+PG**（43 加 PG 或 CI 容器 PG；并发认领单测/集成测试钉死；43 单机 SQLite 为最低验收形态，多副本语义不降级、不因 SQLite 缺席而免验）。

---

## 11. 非目标

- 不换后端框架（Hertz/Kitex/SQLite/GORM/SSE 底座保留）；不换前端组件库与状态管理（antd v6 保留）；**不引入 Redis 新依赖**——多副本协调面=PG/MySQL 单源（§5A），SQLite=单副本形态专用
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
| 多副本竞态（双发/丢失/内存态漂移） | DB 原子认领+单写者纪律（§5A）；双副本并发认领测试钉死；批734 ctx 形态盘点纪律延伸到认领站点 |
| 内存态残留（历史单机假设的隐性 pod 内存态） | M1 开工先做「pod 内存态盘点」（队列/缓存/锁/定时器全查），逐项迁 DB 单源或标注只作读加速 |
| 范围蔓延 | 核心链先行裁定；模板市场/AI 编排助手标低优先可后移；每里程碑独立可停 |

---

## 13. 既有资产与批系衔接（防重复造轮子）

| 既有面 | 衔接 |
|---|---|
| approved_steps 部分放行（批736/737） | §4.4 决策选项集的地基 |
| 队列 API 族（批736 既有 queue/promote/delete） | §4.5 排队语义地基 |
| adjudicate 裁决件（批693） | §4.3 auto_review 判定器候选底座+§4.4 超时交回定时器基建 |
| ZCode ToolCallBlocks 工具卡注册表（批640） | §8.4 工具卡延续 |
| ToolArgsModel 出站收敛/temperature/MCP 启停（批718/724/738） | 工具面保持 |
| creator 隔离（批733/734） | 新实体全挂 admit ctx 注入+强制谓词 |
| 契约线批 A/B/C（旧 spec） | §4 前置；sessions keyset 分页/错误码/SSE 统一先行 |
| hub 包生态（chains/插件市场/技能） | M0 采纳/自建裁定涉及时才触碰；M4 编排层引用不改造 |
| extapi 挂件双出口 | 兼容承诺延续：只加不删；每批批700 判据回归 |
| 43 部署配方（hostPath 原地覆盖+版本失配闸+健康闸三层） | 全程沿用 |
| memory/审计哈希链/访问日志/评测 evaltool | M5 RSI 观察环节数据源；审计留痕面延续 |
