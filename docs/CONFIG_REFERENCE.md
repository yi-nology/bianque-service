# 配置参考（自动生成，勿手改）

> **本文件由 `make config-ref` 从 `internal/conf` 的结构体声明生成。**
> 改配置面 = 改结构体 → 重跑生成器；手改本文件会被 `make config-ref-check` 判为漂移。
>
> 生成器：`internal/tooling/configref`（AST 读取声明处注释，故说明与代码同源）。
> 未在此列出的键**会被拒载**（顶层配置严格模式：未知键启动即失败）。

共 259 个配置键。

## access_log

| 键 | 类型 | 说明 |
|---|---|---|
| `access_log.enable` | `*bool` | 三态，nil=缺省开 |
| `access_log.retention_days` | `int` | 默认 30 |

## alert

| 键 | 类型 | 说明 |
|---|---|---|
| `alert.change_sources` | `[]string` | ChangeSources 变更关联 webhook 事件源名单（批次九十一，robusta「告警关联最近 变更」先例）：名单内源最近 30 分钟的 accepted 事件摘要附进告警会话输入（仅新建 路径携带）。空=关闭（缺省）。 |
| `alert.correlate_window` | `Duration` | ChainRoutes 告警→诊断链路由规则（批次二百零三退役）：conf seed 形态与 /chains/routes conf 只读视图一并撤除——bq_alert_route（事件源页管理）为 唯一规则源，链触发匹配与触发器视图均读 DB。 CorrelateWindow 告警关联降噪窗口（批次九十一，G1b）：同拓扑键（host，回落 labels.cluster）窗口内首条建会话、余者挂组注入既有会话（跨指纹跨档；critical 恒不关联）。0=关闭（缺省——关联语义改变会话拓扑，交由实例显式开启）。 |
| `alert.merge_max` | `int` | 缺省 10 |
| `alert.merge_window` | `Duration` | MergeWindow 风暴合并窗口：窗口内同源告警超过 MergeMax 条 → 注入最新告警会话而非新建。 |
| `alert.webhook_token` | `string` | WebhookToken Bearer 鉴权令牌；空=端点整体 403（不裸奔，显式配置才启用）。 |

## approval

| 键 | 类型 | 说明 |
|---|---|---|
| `approval.ask_user_timeout` | `Duration` | AskUserTimeout ask_user 提问卡挂起窗口（批次二百五十一，缺省 5m）：轮内等待 受单轮预算钳制，超窗专家按声明假设继续——与审批窗分开配置（超时仍 deny by default 管道同一实现）。 |
| `approval.curated_only` | `bool` | CuratedOnly 编目强制门（批次九十四，默认关）：开启后执行类方案必须引用已装包 的编目变更块（recommendation.change_ref）——自由 steps 处方被拒绝提审。 |
| `approval.default_mode` | `string` | DefaultMode 会话缺省执行策略模式（请求未带 policy_mode 时；spec 2026-09-14-policy-modes-audit-gate-design）。 |
| `approval.fast_track.enabled` | `bool` | 快速通道（WP-N2）：低风险短超时档；默认关（保持 Phase② 语义） |
| `approval.fast_track.max_risk` | `int` | 走快速档的最高风险等级（默认 1=仅 LOW） |
| `approval.fast_track.timeout` | `Duration` | 快速档超时（默认 5m）；超时仍 deny by default |
| `approval.llm_arbiter.enabled` | `bool` |  |
| `approval.llm_arbiter.model` | `string` | 空=llm.model |
| `approval.require_separate_approver` | `bool` | RequireSeparateApprover 审批人≠提审人强制分离（默认关）：开启后 approve 类决策的 operator 不得等于提审人（会话创建者），防止同一身份自提自批高危变更；reject 恒允许。 提审人来自会话创建者（Creator 顺流 Approval.CreatedBy）；鉴权关闭期无身份不生效。 |
| `approval.secret` | `string` | 执行凭据 HMAC 密钥；cluster 必填（跨副本共享），standalone 空=启动随机 |
| `approval.timeout` | `Duration` | 审批超时（deny by default）；测试可配 30s |

## attachments

| 键 | 类型 | 说明 |
|---|---|---|
| `attachments.dir` | `string` | 落盘根（缺省 data/attachments，相对工作目录） |
| `attachments.enabled` | `*bool` | 总闸（缺省 true；false=上传 403，存量语义零变化） |
| `attachments.inject_max_kb` | `int` | 单附件注入 LLM 的文本上限（缺省 48，超出截断标注） |
| `attachments.max_file_mb` | `int` | 单文件上限（缺省 10） |
| `attachments.max_files_per_message` | `int` | 单条消息附件数上限（缺省 5） |
| `attachments.unbound_retention_hours` | `int` | 未绑定文件留存（缺省 24h，启动清扫） |

## audit

| 键 | 类型 | 说明 |
|---|---|---|
| `audit.enable` | `*bool` | 三态，nil=缺省开（AuditOn 取值） |
| `audit.forward.batch_size` | `int` | 单轮取批上限，默认 200 |
| `audit.forward.poll_seconds` | `int` | 游标轮询周期秒，默认 10 |
| `audit.forward.syslog_addr` | `string` | SyslogAddr RFC5424 外发（host:port；msg=同构 JSON）。空=不发。 env BQ_AUDIT_SYSLOG_ADDR。 |
| `audit.forward.syslog_network` | `string` | SyslogNetwork udp（缺省）\| tcp。 |
| `audit.forward.webhook_secret` | `string` |  |
| `audit.forward.webhook_url` | `string` | WebhookURL JSON POST 外发端点（过 netguard SSRF 守卫）；配了 WebhookSecret 则带 HMAC-SHA256 签名头 X-Bianque-Signature: sha256=<hex>。 env BQ_AUDIT_WEBHOOK_URL / BQ_AUDIT_WEBHOOK_SECRET。 |
| `audit.retention_days` | `int` | RetentionDays 本地链保留天数：0=永保留（缺省，长期审计语义）；>0 按 ts 清扫 ——清扫会截断链头，链校验自动降级为「最早存活行起」（防截断对账靠外发面）。 负数非法（validate 拦截）。 |

## auth

| 键 | 类型 | 说明 |
|---|---|---|
| `auth.admin_password` | `string` |  |
| `auth.admin_user` | `string` | AdminUser/AdminPassword admin 播种（首次启动用户表为空时建号；env 可覆盖）。 双空缺省 admin/admin——登录响应带 default_password 标记引导改密。 |
| `auth.anon_force_fast` | `*bool` | AnonForceFast 匿名会话强制快档（缺省开；显式 false=关——e2e 主实例关， reasoning/运行窗口类断言依赖深档节奏）。 |
| `auth.anon_quota.daily_questions` | `*int` |  |
| `auth.anon_quota.ip_daily` | `*int` |  |
| `auth.enabled` | `*bool` | Enabled 鉴权总闸（指针三态；nil=缺省 true——2026-09-22 安全批起 secure by default：无 auth 段的新部署强制登录。存量开发/e2e 配置须显式 enabled: false）。 env BQ_AUTH_ENABLED=0 可临时回到无鉴权模式。 |
| `auth.force_password_change` | `bool` | ForcePasswordChange 播种账号**强制改密**（批次四百四十三，企业级初始口令治理）。 |
| `auth.isolation` | `*bool` | Isolation 会话数据隔离开关（spec 2026-09-21-identity-isolation-accesslog）： true（缺省）=会话按归属隔离（匿名按 client_id、登录按用户名、admin 全见、分享豁免）； false=维持旧「全员全见」行为（e2e 主实例/不想隔离的存量部署兜底）。 |
| `auth.jwt_secret` | `string` | HS256 签名密钥（enabled 时必填） |
| `auth.oidc.auto_link` | `*bool` | 同名本地账号自动绑定（缺省 true；false=冲突即拒） |
| `auth.oidc.client_id` | `string` |  |
| `auth.oidc.client_secret` | `string` | 机密客户端（token 端点 POST 凭据） |
| `auth.oidc.console_redirect` | `string` | 回调落回前端地址（缺省 /console/） |
| `auth.oidc.issuer` | `string` | 发现文档 <issuer>/.well-known/openid-configuration |
| `auth.oidc.scopes` | `[]string` | 缺省 openid profile email |
| `auth.oidc.team_sync.auto_create` | `*bool` |  |
| `auth.oidc.team_sync.enabled` | `*bool` |  |
| `auth.oidc.team_sync.group_prefix` | `string` |  |
| `auth.oidc.team_sync.prune` | `*bool` | 双向回收（批次二百四十五）：true=登录 groups 差集回收 oidc 来源成员（manual/owner 行恒豁免；缺省 false=只增不删） |
| `auth.oidc.username_claim` | `string` | 账号映射 claim（缺省 preferred_username，回落 email→sub） |
| `auth.password_policy.max_length` | `int` | MaxLength 最大长度：0=缺省 64；**硬封顶 72 字节**——bcrypt 只校验口令 前 72 字节，超出部分不参与校验 ⇒ 超长口令会让「两个不同口令等价」。 |
| `auth.password_policy.min_length` | `int` | MinLength 最小长度：0=缺省 8。 |
| `auth.reg_ip_daily` | `*int` | RegIPDaily 注册端点按 IP 每日尝试上限（缺省 5；显式 0=不限，防脚本批量注册）。 |
| `auth.register_disabled` | `bool` | RegisterDisabled 注册面关闭闸（批次一百六十二攻击面收敛；缺省 false=现行 邀请码注册面在线）。邀请码+IP 日限是注册面的既有门槛，本闸是部署级 kill switch：收敛后注册端点一律 403，新成员走 admin 邀请码之外再无自助入口—— 互联网可达的部署建议关闭。env BQ_AUTH_REGISTER_DISABLED=1。 |
| `auth.token_ttl` | `Duration` | 默认 12h |
| `auth.user` | `string` | mint 默认用户 |
| `auth.user_quota.daily` | `*int` |  |
| `auth.user_token_budget` | `int` | UserTokenBudget 登录用户每日 token 预算（批次八十七；0=缺省不限）：按 creator 当日 bq_session 用量汇总判定，超限 429——问答数之外的第二个成本杠杆。 |

## automation

| 键 | 类型 | 说明 |
|---|---|---|
| `automation.max_total` | `int` | 规则总数上限（防失控；缺省 200） |

## chain

| 键 | 类型 | 说明 |
|---|---|---|
| `chain.allow_execute` | `bool` | AllowExecute 链内 execute 节点总闸，缺省关：关闭时 execute 节点一律降级留痕 不执行——平台不开闸，模板写了也不跑。开启后仍必经审批闸门/黑名单/safety 门。 |
| `chain.max_graph_depth` | `int` | MaxGraphDepth 图模型单次执行的层数预算（0=缺省 16）。层数=拓扑深度。 |
| `chain.max_graph_nodes` | `int` | MaxGraphNodes 图模型单次执行的节点预算（spec 2026-10-22 §5.6；0=缺省 64）。 预算耗尽即终止并留痕——防「图写太多节点把一次会话拖死」。 |
| `chain.wf_engine` | `string` | WFEngine 只读巡检工作流的执行引擎路由（迁移 M1，PHASE2_PLAN §1A）： ""（缺省）/off = 既有图执行器；readonly = 只读子集（agent/tool/condition， 无审批/通知/副作用/子链）经 runtime Workflow 引擎执行；其余值按 off 并留日志。 路由在链入口一次定死——运行中不回落（同任务禁双写）。 |
| `chain.wf_store` | `string` | WFStore 只读链 wf 路径的快照存储形态（迁移 M1 深水区）： ""（缺省）/memory = 进程内（重启失快照，只读链可安全重跑）； mysql = 宿主主库持久快照（bq_wf_snapshot，kernel StoreCAS 判据： 条件更新 WHERE seq < ?，跨重启续跑）。所有权闸仍为进程内（多副本 独占待 Board 面，M1 单副本假设）。未知值装配期按 memory 并留日志。 |

## cluster

| 键 | 类型 | 说明 |
|---|---|---|
| `cluster.instance_id` | `string` | 副本标识（默认 hostname）；选主 holder 与会话认领 |
| `cluster.lease_ttl` | `Duration` | LeaseTTL 实例心跳租约 TTL（批次一百三十三，0=缺省 60s；负=关闭心跳判定回落 纯事件静默）。打点间隔 15s——调小须同步评估丢拍余量。心跳存活的他副本名下 running 会话免检（长步骤事件静默不再误收），租约过期名下会话快速回收。 |
| `cluster.recover_boot_grace` | `Duration` | RecoverBootGrace 启动孤儿对账宽限（批次二百八十四）：进程启动即收割「本副本 名下+running+最后事件早于进程启动」的孤儿——不等 recover_stall 事件静默， 消灭发版重启后「会话卡 running+输入排队死锁」窗口（sess-1010 在案）。0=判据 last_event < boot；正值=额外宽限（双进程重叠部署保护垫）；负=关闭启动对账。 |
| `cluster.recover_dead_owner` | `Duration` | RecoverDeadOwner 他副本死主回收阈值（0=缺省 30m）。杀主实测可调短。 |
| `cluster.recover_stall` | `Duration` | RecoverStall 本副本/孤儿 running 会话的事件静默回收阈值（0=缺省 10m）。 双进程杀主实测与慢链路环境可调短/调长。 |
| `cluster.resume_interrupted` | `bool` | ResumeInterrupted 中断自动续跑（批695，缺省关）：进程死亡/发版重启留下的 running 会话不按失败收敛，而是放回 created 并注入一条续跑说明，由派发面 认领下一轮继续（本轮未收口的工具调用已在账本/副作用闸里，按结论续跑或对账）。 |

## console

| 键 | 类型 | 说明 |
|---|---|---|
| `console.terminal.enabled` | `bool` |  |
| `console.terminal.idle_timeout` | `Duration` | IdleTimeout 会话空闲回收时限（分钟）；0=缺省 30 分钟。 |
| `console.terminal.max_sessions` | `int` | MaxSessions 单进程并发会话上限；0=缺省 8。 |
| `console.terminal.shell` | `string` | Shell 启动的 shell；空=从 $SHELL 推导，回落 /bin/bash。 |

## credentials

| 键 | 类型 | 说明 |
|---|---|---|
| `credentials.key_command` | `string` | KeyCommand KMS 对接命令（批次二百七十六 密钥治理；env BQ_CREDENTIAL_KEY_COMMAND）： 执行取 stdout 的 32 字节 hex/base64 密钥（Vault/云 KMS CLI 直对接）。加载链 env → command → file → 生成；command 按空白切 argv 直 exec 不过 sh -c。 |
| `credentials.master_key_env` | `string` | 缺省 BQ_CREDENTIAL_KEY；未配置时自动生成 data/credentials.key |

## decision

| 键 | 类型 | 说明 |
|---|---|---|
| `decision.api_key_env` | `string` | APIKeyEnv 密钥所在环境变量名（空=无密钥；Laya 自托管未开 LAYA_API_KEY 时合法）。 |
| `decision.base_url` | `string` | BaseURL 端点根地址（不含 /v1/systemone）。空=决策面未配置。 |
| `decision.min_confidence` | `float64` | MinConfidence 采纳门槛（0-1 闭区间）。低于门槛不采纳该次决策结果。 **0=未配置**（装配时用缺省 0.5，勿当「门槛为零」）。 |
| `decision.mode` | `string` | Mode 生效模式：off（缺省）\| shadow \| active。 |
| `decision.model` | `string` | Model 默认模型/检查点名（空=服务端自选；Laya 侧可给 english/multilingual/typed-decisions）。 |
| `decision.timeout` | `Duration` | Timeout 单次请求超时（0=默认 10s）。 |

## eval_auto

| 键 | 类型 | 说明 |
|---|---|---|
| `eval_auto.enabled` | `bool` | 缺省关；开启即消耗真实额度——boot WARN 显性化（warnEvalAuto） |
| `eval_auto.interval` | `Duration` | Interval 触发间隔；enabled 时缺省 24h，显式非正值在 validate 拒载。 |
| `eval_auto.set_id` | `uint64` | 目标案例集 id（admin 面 /api/v1/evals 创建；enabled 时必填） |

## events

| 键 | 类型 | 说明 |
|---|---|---|
| `events.retention_days` | `int` | RetentionDays 事件保留天数（按 created_at 批量清扫，只清过程留痕，会话行/ 报告/用量台账不动）：0=缺省 30；负数=永保留（旧行为）。 |

## experts

| 键 | 类型 | 说明 |
|---|---|---|
| `experts.dir` | `string` |  |

## ext_api

| 键 | 类型 | 说明 |
|---|---|---|
| `ext_api.addr` | `string` | 缺省 127.0.0.1:8990（独立端口：REST+SSE，非主服务面） |
| `ext_api.allowed_origins` | `[]string` | AllowedOrigins 跨源嵌入放行的来源（浏览器同源策略）。空=只同源可用 （挂件与 API 同源时零配置即可用）；"*"=全放行（慎用：等于把 token 的 可达面扩到任意站点）。 |
| `ext_api.enabled` | `bool` |  |
| `ext_api.token` | `string` | Bearer 凭据（常量时间比对）；空=enabled 拒启 |

## generalist

| 键 | 类型 | 说明 |
|---|---|---|
| `generalist.iterative_explore` | `bool` |  |
| `generalist.max_concurrent_spawns` | `int` | MaxConcurrentSpawns 全局 spawn 并发容量上限（批次五百五十）：跨会话合计 在跑的子任务数硬上限（dispatch_explore 每次调用起 3 路并行 + dispatch_agent 单派 1 路，无此闸则总量随会话数**无界**——每个子任务是完整 LLM 会话， 无界并发直接放大成无界模型并发与配额消耗）。 0=缺省 8（与 dsh maxActiveSubagents 同款）；负值=不限（兼容旧行为，慎用）。 语义=**准入不排队**：满即拒（报错文本自带成因与处置），不阻塞等待—— 排队会把「容量已满」变成「任务卡住」，用户无从分辨。 |
| `generalist.max_explore_rounds` | `int` |  |
| `generalist.spawn_quota_global` | `bool` | SpawnQuotaGlobal spawn 并发配额是否**跨副本**（批次五百八十八，kernel scheduling.QuotaStore 收编）： false（缺省）= 进程内计数（现状：多副本实际合计上限 = N × max_concurrent_spawns）； true        = 走 DB 账本（bq_quota_ledger/bq_quota_lease），多副本合计不超上限。 依赖 DB；上限 0/负（不限档）时账本自动不启用。**缺省关=不改变既有行为**。 |

## identity_guard

| 键 | 类型 | 说明 |
|---|---|---|
| `identity_guard.enable` | `*bool` | Enable yaml 三态（nil=缺省开，显式 false=关；GuardOn 取值）。 |
| `identity_guard.on_checksum_mismatch` | `string` | abort_step（默认）\| fail_call |
| `identity_guard.on_name_mismatch` | `string` | fail_call（默认）\| abort_step |

## im

| 键 | 类型 | 说明 |
|---|---|---|
| `im.enabled` | `bool` | 总闸（回环通道自证不依赖总闸） |
| `im.loopback` | `bool` | 回环通道：HTTP 注入 + 出站回执 |
| `im.loopback_member` | `bool` | LoopbackMember 第二回环实例（批次八十五，BQ_IM_LOOPBACK_MEMBER=1 强开）： 通道 loopback-m，群路由 member 档——e2e 同实例双态验证用。 |

## intake

| 键 | 类型 | 说明 |
|---|---|---|
| `intake.matrix.listed_unaddressed` | `string` | ListedUnaddressed 在白名单但未点名（缺省 inferred，仅当作用域接收全部消息）。 |
| `intake.matrix.unlisted_addressed` | `string` | UnlistedAddressed 不在白名单但点名（缺省 ignore；explicit=谁点名都接）。 |
| `intake.matrix.unlisted_unaddressed` | `string` | UnlistedUnaddressed 不在白名单且未点名（缺省 ignore）。 |
| `intake.mode` | `string` | legacy（缺省） \| observe \| enforce |

## intent

| 键 | 类型 | 说明 |
|---|---|---|
| `intent.memory_hint.enabled` | `bool` | 总闸（缺省 false） |
| `intent.memory_hint.min_sessions` | `int` | 经验成立下限（0=缺省 2） |
| `intent.min_confidence` | `float64` | MinConfidence LLM 分类置信度门槛（0-1 开区间；0=缺省 0.6）。校准方法： golden 路由集（internal/engine/scheduler/testdata/golden_routing.yaml）+ go run ./cmd/tool routecheck，在真实 LLM 档上扫阈值取召回/误派平衡点。 |
| `intent.semantic.embedding.api_key_env` | `string` |  |
| `intent.semantic.embedding.base_url` | `string` |  |
| `intent.semantic.embedding.dim` | `int` |  |
| `intent.semantic.embedding.model` | `string` |  |
| `intent.semantic.enabled` | `*bool` | 总闸（缺省 true；embedding 未配=事实关闭） |
| `intent.semantic.min_score` | `float64` | cosine 近邻下限（0-1；0=缺省 0.5） |
| `intent.semantic.query_instruction` | `string` | QueryInstruction 查询侧 instruction 前缀（批次二百二十九）：指令感知模型 （Qwen3-Embedding 类）官方用法=query 侧带任务指令、条目侧不带——只拼在 用户输入向量化之前，条目向量化与词面/LLM 面零触碰。空=不加（bge 类非 指令模型须保持空，前缀会稀释原始语义）。校准：cmd/tool routecheck -semantic -semantic-instruction。 |

## knowledge

| 键 | 类型 | 说明 |
|---|---|---|
| `knowledge.dir` | `string` | 本地知识库目录（rag.Local TF-IDF 检索；空=禁用） |
| `knowledge.flywheel` | `*bool` | 知识飞轮：会话成功后归档进 cases/（缺省 true） |
| `knowledge.flywheel_group_cap` | `*int` | FlywheelGroupCap 知识组饱和上限（批次二百二十七）：同用户输入（标题冒号后段， 规范化见 internal/kbgroup）归档超限即跳过写盘——同输入反复诊断各归档一份， 生产实测 4441 份仅 259 组、>94% 索引行是重复副本挤占 topK（评估文档 docs/RAG_ASSESSMENT_20261008.md）。nil=缺省 5；显式 0=关闭去重。存量压缩 走 cmd/bq-kbclean --dedupe（键语义同源 internal/kbgroup）。 |
| `knowledge.review_experts` | `[]string` | ReviewExperts 知识审核流名单（M5-D）：命中的专家/链 slug 的飞轮归档 **不直写**，转入待审队列（bq_knowledge_review），人工批准后落盘+索引。 |

## license

| 键 | 类型 | 说明 |
|---|---|---|
| `license.file` | `string` |  |

## llm

| 键 | 类型 | 说明 |
|---|---|---|
| `llm.api_key_env` | `string` | 从环境变量读 API Key，不落配置文件 |
| `llm.aux_hourly_calls` | `*int` | AuxHourlyCalls 蒸馏族辅助 LLM 调用每小时上限（批次二百八十三，octop-harness 1.0.2 反面教训——推理档模型跑蒸馏辅助调用成本失控被迫紧急封顶）。按模型链 slug 独立滑窗，覆盖 platform/memory-distill、platform/memory-page、 platform/runbook-distill 三个辅助档案；打满即跳过本轮（fail-soft，蒸馏族 本就 best-effort）。三态指针：nil=缺省 60；显式 0=不限（关闭时启动 WARN 显性化）；>0 自定义。env BQ_LLM_AUX_HOURLY_CALLS。 |
| `llm.base_url` | `string` | OpenAI 兼容端点（百炼） |
| `llm.breaker.cooldown` | `Duration` | 冷却期（默认 2m） |
| `llm.breaker.enable` | `*bool` | 三态：nil=缺省开 |
| `llm.breaker.trip` | `int` | 连续失败阈值（默认 3） |
| `llm.call_concurrency` | `int` | CallConcurrency 单模型在飞调用上限（批次四十四，对标 ZCode workflow-concurrency -governor）：按模型名限并发——扇出（故障链 4 路并行/巡检多域/并行链分支）同时打 同一端点时的 429 风暴治理。0=不限（缺省，保守默认）；排队等待计入调用耗时。 |
| `llm.context_tokens` | `int` | ContextTokens 模型上下文窗口（0=默认 128k）；MaxOutputTokens 单次输出上限 （0=由窗口派生，下限 4096）；Timeout 单次请求超时（0=默认 60s）。按部署模型 实际参数配置，避免默认值与真实窗口失配。 |
| `llm.fallback_model` | `string` | FallbackModel 备份模型（failover）：主模型 429/5xx/网络/超时且调用方未取消时 整请求切备模型重放（ReAct 主路径与意图分类同享）。空或与 model 相同=不启用。 |
| `llm.fast_extra_body` | `map[string]any` |  |
| `llm.max_output_tokens` | `int` |  |
| `llm.model` | `string` | 缺省链（快模型）：意图/聚合/stub |
| `llm.pricing.<key>.input_per_m` | `float64` |  |
| `llm.pricing.<key>.output_per_m` | `float64` |  |
| `llm.rpm_burst` | `int` | RPMBurst 令牌桶突发容量（可选；缺省=rpm 本身）。 |
| `llm.rpm_limit` | `int` | RPMLimit 单模型每分钟调用配额（批739c：43 实弹 sess-1201-jsqt7xau——dispatch_explore 3 路并发+主环+spawn 专家打爆网关 per-model RPM，attempt_retried×23/49 调用 12 分钟）。 按模型名令牌桶（rps=rpm/60，burst 缺省=整分钟配额容单分钟突刺），Wait 排队节奏化， 与在飞闸正交（等待不计在飞额度）。0=不限（缺省，行为不变）。 |
| `llm.strong_model` | `string` | 强模型链：StrongPrefixes 前缀的 agent 走该模型 |
| `llm.strong_prefixes` | `[]string` | StrongPrefixes 强模型链前缀（agent slug 前缀匹配）。空=内置默认 [workflow/heal-plan, specialists/security-assistant]（治理敏感/生成类）。 |
| `llm.thinking_extra_body` | `map[string]any` | ThinkingExtraBody / FastExtraBody per-request 请求体扩展（批次二百五十八，经 agentkit v0.14.5 agentrun.ModelOptions→eino WithExtraFields 透传）：会话思考档 on/off 各自下发给供应商的 provider-specific 字段（如 DeepSeek 的 {"thinking":{"type":"enabled"}}、GLM 的 {"thinking":{"type":"enable"}}、部分端点 的 {"enable_thinking":true}/{"reasoning_effort":"high"}）。map[string]any 原样 并入 OpenAI 兼容请求体顶层。缺省空=零注入——思考档维持既有「换模型链」实现 （deep/fast 角色档切换），本字段是给「支持 thinking 参数直传而非仅换链」的端点 的可选升级，二者可并用。auto 档不下发（两 map 任一都不适用）。judge 治理链恒不 下发（合议质量不随会话档位漂移，同选模纪律）。 |
| `llm.timeout` | `Duration` |  |

## market

| 键 | 类型 | 说明 |
|---|---|---|
| `market.cache_ttl` | `Duration` | CacheTTL hub bundle 取件缓存 TTL（批599 B）：>0 启用（缓存目录 <data>/market-cache/，命中期内直接复用、过期重取、源 clone 失败回落陈旧 缓存并打日志——降级可见不伪装新鲜）；0=禁用（缺省，per-request clone， 行为与批598 一致——「配置齐即激活须显性化」纪律：缓存是性能优化，启用= 显式配置而非存在即接管）。 |
| `market.hub_url` | `string` | HubURL hub 来源：git URL 或本地目录；空=官方 hub（markettool.DefaultHubURL）。 |
| `market.ref` | `string` | Ref 可选 git 分支/标签；空=远端默认分支（本地目录来源忽略本项）。 |

## mcp

| 键 | 类型 | 说明 |
|---|---|---|
| `mcp.concurrency` | `string` | Concurrency url 模式 server 全局并发档（批次五十六，对标 ZCode 注解→ concurrentSafe 映射）：serial=整 server 互斥（缺省，k8sgpt 类上游并发 缺陷的保守档）；annotations=注解驱动（readOnly+idempotent 读读并行、 其余互斥，依赖 agentkit v0.10.19 目录注解）。concurrent 全并发档仅在 per-server 提供（自担风险，不给全局缺省）。 |
| `mcp.connect_timeout` | `Duration` | ConnectTimeout 连接+列工具缺省预算（批次五十六 B 超时分层：连接/列举与 调用分离；per-server timeout 覆盖此值；0=agentkit 缺省 30s）。探活另有 独立 5s 预算（agentkit DefaultProbeTimeout，不占本值）。 |
| `mcp.idle_reap` | `Duration` | IdleReap 连接闲置回收（agentkit mcp 租约面，v0.10.18 沉淀）：非零时启动 后台协程，闲置超过该时长的池连接关闭（下次调用透明重建）。0=关闭（缺省， 存量行为）。须显著大于 mcp.tool_timeout——在途工具调用不触碰闲置时钟。 |
| `mcp.mask_output` | `bool` | MaskOutput 低敏感掩码回填（A3，spec §3）：工具输出 IPv4/会话主机 → «Tn» 进 LLM， 报告面回填真名。默认关（打开前评估对真实模式命令建议质量的影响）。 |
| `mcp.output_budget_bytes` | `int` | OutputBudget 单次工具输出预算字节（A4，spec 2026-09-14-aiops-uplift-design §4）： 超限头尾截断+全文落盘 spill_dir。0=缺省 64KB；负数=关闭。 |
| `mcp.servers.<key>.auth.client_id` | `string` | 空=依赖 IdP DCR（动态注册） |
| `mcp.servers.<key>.auth.client_secret` | `string` | 支持 $ENV 引用；DCR+公开客户端可空 |
| `mcp.servers.<key>.auth.metadata_url` | `string` | 空=从 base URL .well-known 发现 |
| `mcp.servers.<key>.auth.scopes` | `[]string` |  |
| `mcp.servers.<key>.auth.type` | `string` | 恒 "oauth2"（其他值拒载——授权码+PKCE 单形态） |
| `mcp.servers.<key>.command` | `[]string` |  |
| `mcp.servers.<key>.concurrency` | `string` | Concurrency url 模式并发档覆盖（批次五十六）：default/空=跟 mcp.concurrency； serial=整 server 互斥；annotations=注解驱动读读并行；concurrent=全并发 （自担风险，仅给自研已知并发安全的 server）。 |
| `mcp.servers.<key>.credentials` | `[]string` | Credentials 凭证引用（凭证平面）：条目 "type:*"（该类型全部 enabled 实例）或 "type:name"； 缺省=不注入任何凭证（安全默认）。boot 时由 Stager 物化（spec §7）。 |
| `mcp.servers.<key>.cwd` | `string` |  |
| `mcp.servers.<key>.enabled` | `*bool` | 缺省 true；本机未部署该 server 时置 false |
| `mcp.servers.<key>.env` | `[]string` | 纯名=透传进程 env，KEY=VALUE=字面注入 |
| `mcp.servers.<key>.headers` | `map[string]string` | Headers HTTP 请求头（如 Authorization: Bearer ...），仅 url 模式生效； 值支持 $VAR / ${VAR} 环境变量展开（空展开=丢弃该头并告警，头值不落日志）。 |
| `mcp.servers.<key>.output_budget_bytes` | `int` | OutputBudget per-server 输出预算覆盖（批次五十六 B 结果预算分级）： 0=跟 mcp.output_budget_bytes 全局；负=该 server 关闭预算（自研已知小输出）。 |
| `mcp.servers.<key>.selfcheck` | `*bool` | Selfcheck 是否参与 /health 的 mcp-tools 自检（selfcheck_health 逐 server 跑 `<binary> selfcheck <server>`）。nil=缺省参与；第三方 MCP 二进制（如 k8sgpt serve --mcp）没有该子命令——置 false 跳过，可用性降级为 tools/list 懒探测。 |
| `mcp.servers.<key>.timeout` | `Duration` | 建连 + Initialize 超时（调用超时统一走 mcp.tool_timeout） |
| `mcp.servers.<key>.url` | `string` | URL HTTP（streamable）传输端点；与 command 二选一，都配/都空启动即败。 |
| `mcp.spill_dir` | `string` | SpillDir 预算溢出落盘根目录（实际路径 <spill_dir>/<session_id>/）；空=data/spills。 |
| `mcp.spill_ttl` | `Duration` | SpillTTL 存档按龄清理（批三百零一，dsh「retention-period cleanup」对标）： 非零时写侧顺手删除超过该龄的存档（32 份数护栏另管，量纲不同各管各）；0=不按龄 （存量行为，按数护栏即全部）。无后台任务纪律不变——清理只在写存档时顺手做。 |
| `mcp.tool_timeout` | `Duration` | 单次 MCP 工具调用超时（覆盖 agent 采集面；调度器真执行路径暂为固定 120s），缺省 2m |
| `mcp.workspace_archive_dir` | `string` | WorkspaceArchiveDir 目标主机文件改动归档根目录（批次四百五十五，阶段六）： Agent 在目标机上改写文件**之前**，terminalx 把**改前内容**落盘到 <dir>/<session_id>/，控制台据此算「改了什么」的差异。 ⭐ 旧内容**不进 LLM 上下文**（只落盘；tool result 逐字不变）—— 否则那份内容会占模型上下文、触发输出预算截断，而对模型无用。 ⭐ 缺省空=**该能力关闭**（不落盘、不报错）：与「配置齐即激活」相反—— 归档能力要有显式目录授权。 装配面会把它转成绝对路径注入给 terminal-assistant 工具进程 （BQ_WORKSPACE_ARCHIVE_DIR）——工具进程的 cwd 可能与服务器不同。 |

## mcp_server

| 键 | 类型 | 说明 |
|---|---|---|
| `mcp_server.addr` | `string` | 缺省 127.0.0.1:8976（独立端口：Streamable HTTP，非主服务面） |
| `mcp_server.enabled` | `bool` |  |
| `mcp_server.token` | `string` | Bearer 凭据（常量时间比对）；空=enabled 拒启 |

## memory

| 键 | 类型 | 说明 |
|---|---|---|
| `memory.subject_page_auto_refresh.enabled` | `bool` | 总闸（缺省 false） |
| `memory.subject_page_auto_refresh.interval_minutes` | `int` | 扫描周期（0=缺省 30） |
| `memory.subject_page_auto_refresh.max_per_round` | `int` | 每轮重生成上限（0=缺省 3） |

## mode

| 键 | 类型 | 说明 |
|---|---|---|
| `mode` | `string` | Mode 运行模式：standalone（默认，SQLite 零依赖）\| cluster（Phase③，契约先行）。 |

## nacos

| 键 | 类型 | 说明 |
|---|---|---|
| `nacos` | `nacos.Bootstrap` | Nacos 留空（ServiceName 为空）即不注册——standalone 零依赖的关键。 |

## nats

| 键 | 类型 | 说明 |
|---|---|---|
| `nats.url` | `string` | 事件外发（可选；空=仅 PG+SSE） |

## notify

| 键 | 类型 | 说明 |
|---|---|---|
| `notify.base_url` | `string` | 控制台外网前缀，决策回链（<base_url>/console#approval=<id>） |
| `notify.channel` | `string` |  |
| `notify.session_reports` | `*bool` | SessionReports 手工会话终态报告卡推送（闭环第一公里：告警/报障进来 → 诊断 → 结论回推 IM）。三态 nil=缺省开；仅 URL 非空时实际发送。自动化会话仍走 AutomationOutcome（成功静默）不重复推；用户主动取消的会话不推（自己取消的自己知道）。 |
| `notify.url` | `string` |  |

## openai_compat

| 键 | 类型 | 说明 |
|---|---|---|
| `openai_compat.addr` | `string` | 缺省 127.0.0.1:8977（独立端口：SSE 流式，非主服务面） |
| `openai_compat.enabled` | `bool` |  |
| `openai_compat.token` | `string` | Bearer 凭据（常量时间比对）；空=enabled 拒启 |

## otel

| 键 | 类型 | 说明 |
|---|---|---|
| `otel.capture_content` | `*bool` | CaptureContent 是否把 LLM prompt/completion 与工具参数/结果正文写进 trace （批次五百九十三 Langfuse 接入）——**指针三态，缺省 false（只记元数据）**。 |
| `otel.content_max_chars` | `int` | ContentMaxChars 单条正文抓取上限（rune；缺省 4000，≤0 按缺省）。 超限截断并在尾部留痕（…[truncated N chars]）——截断事实必须可见，不静默丢尾。 |
| `otel.enable` | `bool` | 默认关（无 collector 部署不空转） |
| `otel.endpoint` | `string` | protocol=grpc（缺省）：host:port 如 collector:4317；protocol=http：完整 URL（Langfuse 形态 https://<lf>/api/public/otel/v1/traces） |
| `otel.headers` | `map[string]string` | Headers http 形态的导出请求头；值支持 $VAR/${VAR} 环境引用（expandOTelHeaders 启动展开，空展开=剔除该头——密钥不落配置文件纪律，同 mcp headers）。 |
| `otel.insecure` | `*bool` | Insecure 指针三态：nil=缺省明文（内网 collector）；显式 false=collector 走 TLS。 曾是 bool 且 applyDefaults 无条件强写 true——用户配 insecure: false 被静默改回明文。 |
| `otel.metrics` | `bool` | Metrics 是否导出 OTLP Metrics（含 Go runtime 指标）——**缺省关**。 |
| `otel.protocol` | `string` | Protocol 导出协议（批次一百八十八 R6b 观测出口）：grpc（缺省，存量语义）\| http （OTLP/HTTP protobuf——Langfuse/SaaS 类后端的通用入口）。http 形态 headers 才生效 （Langfuse Basic Auth：Authorization: Basic ${BQ_LF_BASIC}）。 |
| `otel.sample_ratio` | `float64` | 默认 1.0 |

## patrol

| 键 | 类型 | 说明 |
|---|---|---|
| `patrol.analyzer_first` | `bool` |  |

## plugin

| 键 | 类型 | 说明 |
|---|---|---|
| `plugin.trash_retention_days` | `int` | TrashRetentionDays 历史版本保留天数：0=缺省 7；负数=永保留（显式语义， 非未配置）；>0 按天清扫（启动时清一次）。 |

## ptc

| 键 | 类型 | 说明 |
|---|---|---|
| `ptc.max_calls` | `int` | 绑定调用次数上限；0=缺省 50 |
| `ptc.max_output_bytes` | `int` | 绑定输出累计字节上限；0=缺省 256KB |
| `ptc.timeout` | `Duration` | 墙钟预算（vm.Interrupt 中断）；0=缺省 30s |

## rag

| 键 | 类型 | 说明 |
|---|---|---|
| `rag.backend` | `string` | local \| milvus |
| `rag.embedding.api_key_env` | `string` | key 的环境变量名 |
| `rag.embedding.base_url` | `string` | OpenAI 兼容 /v1 根（不含 /embeddings） |
| `rag.embedding.dim` | `int` | 向量维度（需与模型输出一致） |
| `rag.embedding.model` | `string` |  |
| `rag.milvus.address` | `string` | host:port（compose 网络内 milvus:19530） |
| `rag.milvus.collection` | `string` | 缺省 agentkit_knowledge |
| `rag.milvus.max_index_files` | `int` | MaxIndexFiles 向量面收录文件数上限（批次三百三十五：0/缺省=默认 500， 负值同缺省）。超限按修改时间取最近 N 个，其余由 Local TF-IDF 词料路 覆盖（hybrid 双路互补）。重扫已是增量形态（sha256 台账 .milvus-index-state.json，未变文件零 embedding 调用）——上限只约束 首次建索引的一次性成本，大语料接入（如 redhat-docs 2385 篇）按 embedding 吞吐评估后放宽（生产环境 6000）。 |

## redis

| 键 | 类型 | 说明 |
|---|---|---|
| `redis.addr` | `string` | cluster 模式：timertask Redis 后端（自动化定时任务的跨副本预约） |

## sandbox

| 键 | 类型 | 说明 |
|---|---|---|
| `sandbox.backend` | `string` | docker \| k8s-job（空=docker） |
| `sandbox.docker_endpoint` | `string` | DockerEndpoint 空=宿主缺省 socket；unix:///path 或 http://host:port。 |
| `sandbox.enabled` | `bool` |  |
| `sandbox.image` | `string` | Image 启用态必填（带 digest 的引用原样携带）。 |
| `sandbox.k8s_namespace` | `string` | K8sNamespace/K8sServiceAccount 集群原生形态（RBAC 由集群侧预先准备）。 |
| `sandbox.k8s_service_account` | `string` |  |
| `sandbox.ttl` | `Duration` | TTL 泄漏兜底（缺省 3600s、下限 60s；逐调用墙钟预算另轴）。 |
| `sandbox.work_dir` | `string` | WorkDir 驻留环境缺省工作目录（空=镜像缺省）。 |

## scheduler

| 键 | 类型 | 说明 |
|---|---|---|
| `scheduler.artifacts_budget` | `int` | ArtifactsBudget 上游产物注入视图总预算（批次一百二十七，字节）：runner 组装把 artifacts 按分级摘要渲染进下游 prompt，超限从最旧报告起降级为单行（近的保全量）。 0=缺省 120KB；负=不限（不做总量降级，保留字段级截断）。 |
| `scheduler.compact_threshold_tokens` | `int` | CompactThresholdTokens 跨轮压缩压力阈值（批次三十六）：摘要+近轮结论估算 token 超过才起【历史压缩】环节折叠（0=缺省 2200；负=压缩面整体关闭，行为=现状）。 估算口径为字符÷3、CJK×2（scheduler/compact.EstimateTokens），非 provider 真值。 |
| `scheduler.context_window_tokens` | `int` | ContextWindowTokens 上下文窗口口径（批次二百八十七，请求压力计基线，dsh token-meter 对标）：0=缺省 128000；负=压力面整体关闭（构成条不带压力字段、 高水位告警与压缩预折叠闸不触发，存量行为）。平台级单值口径——会话选模各 模型窗口不同，v1 不按模型分档，按在用模型的最小窗口设保守值。 |
| `scheduler.continuation_wall_clock` | `string` | ContinuationWallClock 续跑墙钟模式：per_turn（缺省，每轮独立计时=旧行为）\| shared（首轮起算共享 deadline，自动续跑轮沿用同一锚点，超时统一 timed_out）。 |
| `scheduler.control_plane_leader` | `*bool` | ControlPlaneLeader 控制面 leader 门（多副本下只让 leader 跑**全局**控制面 作业：审批到期清扫 / 事件保留清扫 / 审计外发与清扫 / 定期在线评测 / 知识归档 兜底扫描）。选主复用实例心跳表（确定性、无协调、无新增状态面），见 internal/leader 与 docs/CONTROL_PLANE_LEADER.md。 nil=缺省开；false=全副本都跑（存量语义——控制面作业幂等，多跑只是浪费， 唯在线评测多跑会直接重复烧 LLM 配额）。 |
| `scheduler.drain_timeout` | `Duration` | DrainTimeout 轮次排水预算（批次二百九十四，差距审计 P0-2）：SIGTERM 优雅 停机时等在途轮自然收敛的上限（0=缺省 60s；负=关闭排水=存量语义「停机即 杀轮，留给启动对账收敛」）。turn ctx 与根 ctx 取消脱钩由本开关控制；部署侧 docker stop grace / k8s terminationGracePeriod 须 ≥ 本值+启动对账余量。 |
| `scheduler.failover_cross_domain` | `*bool` | FailoverCrossDomain 瞬态错误跨域兜底全局旋钮：nil=条目/表级/代码缺省（false）。 权限/审批类错误任何配置下都不跨域。 |
| `scheduler.failover_same_domain` | `*int` | FailoverSameDomain 同域改派次数全局旋钮（专家调度设计 2026-09-24 阶段一）： 覆盖 agent.yaml 未显式声明的条目；nil=条目/表级/代码缺省（1）。 |
| `scheduler.max_auto_continues` | `*int` | MaxAutoContinues 单会话自动续跑上限（P1-4 续跑预算）：排队续跑与目标续跑共用 同一计数。nil=缺省 5；0=禁用自动续跑（排队输入在收尾即结算 discarded 并明示）； 负数=不限（旧无界行为）。达限续跑改落 succeeded+needs_review 收敛并通知。 |
| `scheduler.max_depth` | `int` | 派发深度上限（对应 subagent_depth=5） |
| `scheduler.max_inflight` | `int` | MaxInflight 单副本在飞编排上限（2026-10-03 会话平面审计）：dispatcher 认领量 不超过空闲槽位，超出部分留 created 等下一拍——告警风暴/自动化批量触发不再 无界并发烧 LLM/DB。0=缺省 8；负数=不限（旧行为）。 |
| `scheduler.request_snapshot` | `bool` | RequestSnapshot 模型可见请求存档（批次二百八十六，对标 deepseek-harness 「model-visible means logged」）：true=每个 LLM 环节把实际发给模型的 system+query 全文落 bq_request_snapshot（每会话保留最新 16 份，写侧修剪）。 缺省关=显式开关纪律（评测 replay 归因/诊断取证/审计重建部署开启；存储面 单环节数十 KB 量级，常开须评估库容）。 |
| `scheduler.retry_queued_on_failure` | `bool` | RetryQueuedOnFailure 失败路径排队自动重试（默认关）：编排失败且队列非空时 是否自动以排队输入重开一轮（仍受 MaxAutoContinues 预算约束）。缺省关=保守 取向（对齐 ZCode「中断后队列不自动续跑」），但失败收尾会明示结算排队并留痕。 |
| `scheduler.session_timeout` | `Duration` | SessionTimeout 单次编排任务（HandleTask 一轮）的墙钟上限；0 = 关闭（缺省）。 各层超时（intent 60s/环节 15m/工具 120s）有界但不封顶，最坏 = 环节数×15m； 到点以 timed_out 终态强制收敛（FR-12 对自动化可见，deny-by-default 家族语义）。 注意等待审批同样计入：生产建议 ≥ 审批 TTL（confirm 人工确认场景勿配过小值）。 |
| `scheduler.session_token_budget` | `int64` | SessionTokenBudget 会话累计 token 预算（prompt+completion 汇总列；0=不限）。 超限后不再自动续跑，与 MaxAutoContinues 同一 needs_review 收敛路径。 |
| `scheduler.step_timeout` | `Duration` | StepTimeout 单环节 LLM 运行上限（默认 15m；0 走默认）：ReAct 循环理论上限 = MaxIterations×(LLM 超时+工具超时)，事件持续产生时恢复循环永不判死——环节级 硬上限到点强制收敛为环节失败（降级占位），编排得以推进或收尾。 |
| `scheduler.step_timeout_overrides` | `map[string]Duration` | StepTimeoutOverrides 按派发目标覆盖单环节上限（批次一百八十）：键=专家/链 slug（=意图决策的 dec.Target），未命中走 StepTimeout；conv_mode=deep 再 ×2。 内置缺省见 scheduler builtinStepTimeoutOverrides（k8s-cluster-audit=30m）。 |
| `scheduler.supervisor_enabled` | `bool` | SupervisorEnabled Supervisor-lite 总门（专家调度设计 2026-09-24 阶段二，缺省关）： 仅开放型会话（目标驻留）每轮收尾由 LLM 调度员四选一（续当前/改派/升级合议/ 建议结束）；确定性链不受影响。决策失败 fail-open 按存量规则续跑。 |
| `scheduler.turn_token_budget` | `int64` | TurnTokenBudget 单轮 token 预算（prompt+completion，单次 HandleTask 一轮内累计；0=不限）。 与 SessionTokenBudget 互补：后者只闸「自动续跑」，而单轮内多环节/多次重试照样能 烧掉数十万 token（2026-12-04 43 实弹：四项巡检的续跑轮 68 次调用、88.7 万 prompt token）。本轮累计达预算即协作取消本轮（failed 收敛并明示已用/预算；已完成环节 保留在历史可续跑），缺省 0=关（存量行为零变化）。 |
| `scheduler.turn_token_budget_by_chain` | `map[string]int64` | TurnTokenBudgetByChain 按链覆盖单轮 token 预算（键=链 slug，**精确匹配**； 值<=0 表示该项不生效、回落全局 TurnTokenBudget）。 |

## security

| 键 | 类型 | 说明 |
|---|---|---|
| `security.allow_example_secrets` | `bool` | AllowExampleSecrets 允许沿用仓库内的示例密钥（2026-10-23 安全评测）。 |
| `security.anon_ip_rate_per_min` | `*int` | AnonIPRatePerMin 匿名端点预鉴权 per-IP 限流（批次一百六十四；指针三态： nil=缺省 600 次/分，显式 0=关）。覆盖 auth（login/register/oidc）/hooks/ alerts webhook/shares resolve 四族——鉴权前就有 bcrypt/DB/验签成本的面。 未声明 trusted_proxies 的反代部署全站共享反代桶；正常机器流量远低于阈值。 |
| `security.metrics_token` | `string` | MetricsToken /metrics 抓取令牌（批次一百六十二攻击面收敛；缺省空=匿名可抓 现行不变）。设置后 Prometheus 侧配 bearer_token，匿名抓取一律 401——指标面 含模型名/调用量/成本/熔断态等运营情报，公网可达部署建议启用。 env BQ_METRICS_TOKEN。 |
| `security.pii_value_mask` | `*bool` | PIIValueMask 个人信息价值面脱敏（批次二百七十八，对标 octop-harness PIIMiddleware）：logredact 凭据类值模式之外，补大陆手机号/18 位居民 身份证的价值检测（四重校验防误伤），覆盖审计链、事件面（bq_event/SSE） 与工单/告警外发文案。三态：nil=缺省开；显式 false=关（启动 WARN 显性化 ——关闭仅豁免 PII 价值面，logredact 凭据模式与审计键名脱敏不受影响）。 env BQ_PII_VALUE_MASK。 |
| `security.trusted_proxies` | `[]string` | TrustedProxies 可信反代地址（CIDR 或单 IP）。仅当 TCP 对端落在清单内时才 采信 X-Forwarded-For（取最右一跳为真实客户端）；缺省空=一律不信任 XFF—— 直连场景伪造 XFF 可重置匿名 IP 配额。反代部署（如 openresty 前置）须把 反代出口地址列入（并确保反代设置 X-Forwarded-For）。 |

## server

| 键 | 类型 | 说明 |
|---|---|---|
| `server.host` | `string` |  |
| `server.port` | `int` |  |

## skills

| 键 | 类型 | 说明 |
|---|---|---|
| `skills.content_cap_bytes` | `int` | use_skill 全文上限（缺省 100000） |
| `skills.list_budget_bytes` | `int` | on_demand 清单注入预算（缺省 20000） |

## storage

| 键 | 类型 | 说明 |
|---|---|---|
| `storage.mode` | `string` | sqlite \| postgres |
| `storage.pool.conn_max_lifetime` | `Duration` | ConnMaxLifetime 连接最长存活时长。nil=未配置→缺省 30m（避开 PG 服务端 idle timeout 掐断客户端连接）。 |
| `storage.pool.max_idle_conns` | `*int` | MaxIdleConns 空闲连接数。nil=未配置→缺省 5（须 < MaxOpenConns ，否则空闲连接白占 PG 槽位）。 |
| `storage.pool.max_open_conns` | `*int` | MaxOpenConns 连接池上限。nil=未配置→缺省 10；**显式 0 拒载** （0=不限，生产禁用）。分摊公式：副本数 × 本值 ≤ PG max_connections 的 80%（8 副本 × 10 = 80 ≤ 100 的 80%）。 |
| `storage.postgres.dsn` | `string` |  |
| `storage.sqlite.path` | `string` |  |

## teams

| 键 | 类型 | 说明 |
|---|---|---|
| `teams.daily_session_quota` | `int` |  |

## verdict_judge

| 键 | 类型 | 说明 |
|---|---|---|
| `verdict_judge.enabled` | `*bool` |  |
| `verdict_judge.flows` | `[]string` | nil=缺省全开；显式 []=全关 |
| `verdict_judge.max_artifacts` | `int` | 0=缺省 8 |

## websearch

| 键 | 类型 | 说明 |
|---|---|---|
| `websearch.base_url` | `string` | SearXNG 实例（如 http://127.0.0.1:8888；实例需开启 format=json） |
| `websearch.timeout` | `Duration` | 单次检索超时（默认 10s） |
| `websearch.top_k` | `int` | 每次检索条数（默认 5） |

