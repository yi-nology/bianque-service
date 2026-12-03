# COMPETENCE_UPLIFT_SPEC — 能力对标迭代规划（批次八十三起）

> 2026-10-01。对标对象 [CubePlex](https://github.com/cubeplexai/cubeplex)（团队工作区
> 智能体平台，源码深读克隆在 `~/my_project/_research/cubeplex`）。本文只收「我们不具备、
> 对方做得好」的能力的迭代规划：路线图总表 + 各批次设计要点 + 批次八十三详细设计。
> 对标公平面（我们不虚对方的）见 §9。

## §0 路线图总表

| 批次 | 主题 | 对标能力 | 量级 |
|---|---|---|---|
| 八十三 | 会话附件面 | 聊天文件/图片上传+LLM 注入（本批，详细设计见 §2） | 中 |
| 八十四 | 通用 Webhook 事件触发器 | triggers 管道（§3） | 中 |
| 八十五 | IM 群聊平面 | 多平台桥+participants/Topic（§4） | 中大 |
| 八十六 | Artifacts 产物面 | 版本化交付物（§5） | 中 |
| 八十七 | 模型访问策略+配额成本 | RBAC 模型授权+cost 面板（§6） | 中 |
| 八十八 | Helm/K8s 部署资产 | chart+测试+StorageClass（§7） | 小中 |
| 远期 | 沙箱/团队化/SSO/技能注册表 | 见 §8，需产品拍板 | 大 |

排序原则：用户可感知且低耦合的先做（附件），平台面的按依赖序（webhook 触发器是
「告警接入」的泛化，群聊依赖 IM 通道底座），产品方向级的（团队化/沙箱）留拍板。

## §1 对标结论摘要（为什么是这几批）

CubePlex 做得好而扁鹊缺失的，按证据强度：

1. **持久化沙箱**——每 workspace/user 隔离执行环境，文件/包/工作树重启存活
   （OpenSandbox+PVC 按 workspace/user 作用域命名、pause/resume）。扁鹊执行面是
   MCP 工具+SSH 到目标机，Agent 自身没有「一台电脑」。
2. **组织/工作区治理**——org→workspace→成员三层实体+双层角色，模型访问策略，
   凭证 org/workspace/user 三档作用域。扁鹊只有 bq_user+admin 角色色+会话归属。
3. **Artifacts**——artifact+artifact_version+presented_file 三表，版本化交付物
   在会话内呈现且可回投 IM。
4. **通用 webhook 触发器**——signature/rate_limit/filter/template/worker 五段管道，
   任意外部事件源触发运行。扁鹊只有告警专用 webhook（有幂等/风暴合并，不虚）。
5. **IM 群聊**——6 平台桥、群聊 Topic、共享会话 vs 按成员会话（conversation_resolver）、
   IM 入站附件。扁鹊飞书 WS 是 1:1。
6. **聊天附件+文档解析**——objectstore+多模型对话附件+docling。扁鹊 Session 无附件字段。
7. **技能远程注册表**——GitHub/skills.sh 在线装+skills-lock.json computedHash 钉版。
   扁鹊是 hub 仓 seed-sync 离线单源。
8. **SSO+成本治理（ee/）**——SAML/OIDC+属性映射、成本面板。扁鹊简易登录+匿名限额。
9. **Helm chart**——含 chart 测试。扁鹊 deploy/ 只有 compose/systemd/launchd。
10. **出网治理**——K8s mutating webhook 密钥请求时注入+出网 TLS 指纹处理。
11. **浏览器操控**——沙箱内 Playwright 自主驱动。扁鹊只有 SearXNG 搜索。

## §2 批次八十三：会话附件面（本批）

### 2.1 范围与裁定

- **文本类附件内容注入 LLM**（日志/配置/JSON/CSV 等，运维场景主载荷）；图片与
  二进制**存盘+可下载+LLM 得知其名**，图片走视觉通道（eino MultiContent 管道）另批
  ——当前 expert 链消息是纯 `Content` 字符串，视觉面牵 agentkit 装配链，不混入本批。
- 附件**不污染路由**：附件块只拼进 `flowInput`（LLM 面），`input`（确定性词表/
  硬规则/消歧）保持干净——与跨轮历史的隔离纪律同源（scheduler.go 路由注释）。
- 上传先于会话存在（file_id 预上传→创建/注入时绑定），匿名身份同会话语义
  （anon:<client-id-ip>，创建校验归属）。

### 2.2 数据模型

`Attachment`（表 bq_attachment，repo/open.go 注册 AutoMigrate）：

| 列 | 说明 |
|---|---|
| file_id | 公开 ID（32 hex 随机），唯一索引 |
| session_id | 绑定会话（空=未绑定；索引） |
| creator | 上传者身份（operator sub / anon:*），归属校验依据 |
| filename / mime / size | 元数据；filename 落盘前过 sanitize（去路径分隔+控制符） |
| kind | text / image / binary（扩展名+mime 判定，单源在 service） |
| consumed | 已注入 LLM 轮（false=待本轮消费） |
| path | 磁盘相对路径（data/attachments/<file_id>__<filename>） |

未绑定文件 24h 启动清扫（防孤儿堆积）；删除会话级联删附件（硬删入口已有级联惯例）。

### 2.3 端点（IDL file.thrift + bianque.thrift 两方法，hz update 增量）

- `POST /api/v1/files`——multipart（字段 file），返回 {file_id, filename, size, mime, kind}。
  限额：单文件 conf `attachments.max_file_mb`（缺省 10），单消息条数
  `max_files_per_message`（缺省 5，绑定校验）。上传不占 anon_quota（配额只计问）。
- `GET /api/v1/files/:file_id`——鉴权后裸流返回（Content-Disposition attachment，
  不走 JSON 信封）；归属=creator 本人或 admin，否则 404（不泄露存在性）。
- `CreateSessionReq` / `InjectInputReq` 增 `file_ids list<string>`（hz regen 透传）。

### 2.4 LLM 注入（scheduler.HandleTask）

队列消费拿到本轮 input 后：`consumeAttachments(ctx, db, sess)` 取
`session_id=X AND consumed=false` 渲染附件块并标 consumed：

```
【用户附件】共 N 个：
─ 附件 app.log（text/plain，12.3KB）：
```（内容，超 inject_max_kb 截断并标注）
─ 附件 screenshot.png（image/png，340KB，二进制不内联，可从平台下载）
```

- 块拼在 `flowInput` 尾部（历史+本轮输入之后），`input` 原样进路由。
- `PublishUserInput` payload 增 `attachments: [{file_id,filename,size,mime}]`——
  时间线气泡渲染芯片+下载入口；下一轮 `dialogueHistory` 渲染历史时附注
  「（附件：a.log、b.png）」，多轮上下文不丢附件事实。
- 图片视觉面（83b，另批）：runner/agentkit 消息装配支持 MultiContent，图片附件
  base64 进 UserMessage；本批仅为管线预留 kind=image 语义。

### 2.5 conf

```yaml
attachments:
  enabled: true          # 总闸（false 时上传 403，存量语义零变化）
  max_file_mb: 10
  max_files_per_message: 5
  inject_max_kb: 48      # 单附件注入 LLM 的文本上限（超出截断标注）
  dir: data/attachments  # 落盘根（e2e 沙盘天然隔离：数据目录按端口派生）
```

### 2.6 前端

- `api/files.ts`：uploadFile（FormData，client 加 postForm 助手）、downloadFile
  （fetch→blob→objectURL，鉴权头由 client 统一带，`<a>` 直链带不了 Bearer）。
- `Composer.tsx`：Sender 旁 Upload 按钮（beforeUpload 拦截自传）+待发附件芯片
  （可移除）；onSubmit 签名扩 `(text, fileIds)`，成功即清、失败保留（与文本同纪律）。
- `UserMessage.tsx`：payload.attachments 渲染 PaperClip 芯片（名+体积，点即下载）。
- CreateSessionModal/Welcome 快捷发起本批不带附件（主输入路径覆盖 95% 场景，后续补）。

### 2.7 e2e（新段 ATT-*，置于 P11 接管段之前——接管段必须保持套件末位）

上传文本附件建会话→断言 user_input 事件带 attachments→终态报告不崩→下载回读
内容一致→越权下载 404→超限拒绝→未绑定清扫不阻碍主流程。注入生效以 mock 轨迹
（工具面/报告引用附件名）弱断言，文本内联注入由单测钉死（scheduler 单测直构）。

### 2.8 验收

- 单测：kind 判定/sanitize/注入渲染/归属校验/绑定与消费状态机。
- `make architecture-check`（service 不依赖 biz 等红线）；`go build` + `console-build`
  成对；vitest 过；e2e 目标段+全量绿。

## §3 批次八十四：通用 Webhook 事件触发器（已实现，2026-10-01）

把告警 webhook（alert_svc：token 幂等+风暴合并+治理链零旁路）泛化为**事件源平面**：

- `bq_webhook_source` 表：name（slug）/secret/entry（incident|patrol|query|chain）/
  expert_slug（专家或链绑定）/host/cluster/filters（JSON `[{path,op,value}]`，
  op ∈ eq|ne|contains|exists|regex）/template（`{{path}}` 占位 + `_raw`/`_source`）/
  signature_required/rate_per_min/enabled。
- 管道：鉴权（Bearer/X-Webhook-Token 恒时比较；signature_required 强制 HMAC-SHA256
  `X-Webhook-Signature: sha256=<hex>` 不收裸 token；批次五百七十六起 canonical 头名随
  eventsrc 单源，旧头 `X-Bianque-Signature` 继续兼容）→ 限频（每源 1min 滑动窗口，
  超窗 429；内存态，cluster 按副本计）→ 过滤（全部命中才触发；不命中=送达但动作
  200+accepted:false）→ 模板（确定性占位替换，空模板回退载荷原文）→ 建会话
  （机器身份 `webhook:<name>`，creator=零目标反问/不受审批分离钳制；链入口与
  chains/run 同机制 entry=chain+expert_slug=链 slug）。**每步落痕 bq_webhook_event**
  （管理面「最近触发」+rejected 原因溯源），7 天启动清扫。
- **告警接入并存不迁移**（裁定）：alert_svc 的幂等/风暴合并/链路由是领域语义，
  泛化平面不重复实现；A2 段守门不变。
- 管理面：控制台「事件源」页（platform 组 adminOnly）：CRUD+过滤器行编辑+密钥
  仅创建/重置一次性弹窗展示+重置即旧密钥失效+触发留痕抽屉。
- e2e WH-*：正路径（模板渲染+机器 creator+终态）/过滤不命中/坏 token/停用/限频 429/
  HMAC 验签正负/重置密钥旧失效/CRUD 守卫。

## §3a 已废弃的备选设计（记录防重挖）

- 「告警收敛为预置事件源」：否——迁移会动 A2 全链语义（幂等占坑/风暴合并/链路由表），
  收益仅为概念统一，风险不成比例。若未来告警面重写再议。
- 异步 worker 队列：v1 同步建会话（Create 本就立即返回、dispatcher 异步认领），
  响应可回带 session_id 供集成方调试；限频已挡洪水，异步化无增量价值。

## §4 批次八十五：IM 群聊平面（已实现，2026-10-01）

底座：飞书 WS 通道（批次八十二）+ 回环自证通道。实现裁定与要点：

- **绑定模型**：ImBinding 增 `chat_id`/`sender_id`/`routing_mode`（""=p2p、shared、
  member）三列。群绑定键脱离旧 `<channel>:<chat_id>:group` 形态——shared=
  `<channel>:group:<chat_id>`、member=`<channel>:group:<chat_id>:<sender>`（sender
  空退 shared）；旧群键自然失联重建（功能发布仅数日，无迁移价值）。p2p 键不动。
- **二态路由**：通道级配置（批次九十三 DB 化后=IM 页通道表单的「群聊路由」；历史
  形态为 `im.channels[].group_routing: shared|member`，缺省 shared）+ 内置回环第二
  实例 `im.loopback_member / BQ_IM_LOOPBACK_MEMBER=1`（通道
  loopback-m，member 档）供 e2e 双态同实例验证。回投统一到群 chat_id（member 档的
  会话彼此独立，但回复都落群里——控制台按 creator=im:<kind> 与绑定表区分归属）。
- **@门**：飞书平台投递语义即门——群聊仅 @机器人 的消息触发 receive 事件（单聊
  全量投递），解析层不加身份比对；若平台行为变更在此补显式 mention 匹配（lark.go
  注释在案）。
- **群附件入站**：InboundMessage 增 `Files []InboundFile`（Name/Mime/惰性 Open 闭包
  ——飞书按 message_id+file_key 现拉 image/file 资源）；Manager drain 合并连发附件
  （总量钳 5，超量留名弃体）；SessionAPI 增 WithFiles 两方法，服务侧适配器走批次
  八十三「先存后绑」管线（Save→file_ids→Create/Inject），user_input 事件带附件元
  数据（控制台芯片+下载）。纯附件消息合成正文「（发来 N 个附件：…）」。
- **管理面**：绑定列表/控制台 IM 页透出 chat_id/sender/routing；回环注入 API 增
  chat_type/chat_id/sender/attachment_names（向后兼容：缺省 p2p）。
- **e2e IG-\***：双通道同实例——shared 群两成员同会话、member 群两成员两会话、
  群附件入站（事件含附件元数据+模板正文）、回投 chat_type=group；A84 1:1 段回归。
- 出站回投群卡片（报告富文本/产物回投）留批次八十六 Artifacts 接线，不在本批。

## §5 批次八十六：Artifacts 产物面（已实现，2026-10-01）

- **两表**：bq_artifact（artifact_id 公开 ID/session/case/kind/title/latest_seq/
  created_by）+ bq_artifact_version（artifact_id+seq 唯一/mime/size/content 内联
  256KB 上限/reason/creator），版本追加式对齐 Event 纪律。同 (session, kind,
  title) 即同一产物，重复登记 seq+1。
- **kind 白名单**：script|report|data|file；mime 客户端声明限文本族，缺省按种类
  （report→text/markdown、script→text/x-script）。二进制产物不在此面（走附件输入
  通道）；超 256KB 拒绝（登记端明确 400，不静默剪）。
- **端点**：POST /sessions/:id/artifacts（manageGuard 写语义：报告导出按钮与
  webhook/链集成同口）+ GET /sessions/:id/artifacts（sessGuard 聚合列表，版本最新
  在前）+ GET /artifacts/:artifact_id?version=N（体直写下载，归属随会话 CanView，
  文件名 title.vN）。
- **事件化**：登记即发布 artifact_registered（payload: artifact_id/kind/title/
  seq/mime/size/reason）——时间线产物卡（kind 色标+标题+版本+体积+下载）与 SSE
  实时刷新同一事件源；⌘F 可检索产物名。
- **产出路径 v1**：报告卡「导出为产物」按钮（FinalReport Markdown → report 产物，
  重复导出=新版本）+ 显式登记 API（webhook/自动化/链集成方把工具产物登记进会话）。
  报告 markdown 猜测式自动提取（脚本块等）留 v2——不做猜测式解析。
- **IM 群回投接线**留后续（IM 出站目前纯文本；产物以链接/卡片回投需富文本消息体）。
- e2e AR-*：版本链（seq 1→2）/聚合列表/默认最新+指定版本下载/非法 kind/超限 400/
  未知 404/事件落痕；归属守卫 403 由 handler+ISO 段语义覆盖（主实例隔离关不重复验）。

## §6 批次八十七：模型访问策略+配额成本（已实现，2026-10-01）

- 角色模型授权：`bq_model_policy`（role→允许的模型档案/角色档 fast|deep|judge），
  设置页换装时按策略过滤可选集；越权档案分配在 SetChatModel 入口拒绝。
- 用户级配额：anon_quota 推广为按角色/用户的日问数+日 token 预算（quotaGate 已是
  注入点，扩维度即可）。
- 成本面板：overview usage 按 creator 聚合已有（overview_svc SumSessionUsage），
  补按模型/按日时序+用户排行（admin 视角），数据源 bq_event llm_usage 零新表。
- 验收：越权换装拒绝/配额耗尽 429/面板数字对账单测。

## §7 批次八十八：Helm/K8s 部署资产（已实现，2026-10-01）

- `deploy/kubernetes/helm/bianque/`：chart（Deployment+Service+Ingress+PVC
  [data/attachments、sqlite 可选 pg 切换]+ConfigMap[etc/config 渲染]+Secret[jwt]）。
  对标 cubeplex 的 values 分层+README+INSTALL，chart 测试至少模板渲染 golden。
- 镜像：Dockerfile 多阶段（console-build+go build 成对进镜像，deploy/compose 已有
  基础）；k8s 段 e2e 不强求（无集群 CI），以 215 compose 实弹+kind 本机冒烟为验收。

## §8 远期/待拍板（不排期）

- **沙箱**：投入等价「给每个 Agent 一台电脑」。扁鹊定位运维诊断，执行本就在目标机；
  若要「数据分析/代码执行」场景（对方 demo 强项），先做**单机容器沙箱驱动接口**
  （对标其 driver-agnostic SandboxError 翻译层设计），OpenSandbox/本地 docker 双后端。
  前置：产品拍板场景价值。
- **org/workspace 团队化**：产品方向级拍板；技术上是 bq_user 之上加两层实体+
  归属列全链改，牵会话隔离/凭证/审批全平面，值一个大版本不做小批。
- **SSO（OIDC 优先）**：企业客户出现时做；auth 面留 OIDC 回调位即可。
- **技能远程注册表**：与「内容单源在 hub 仓」纪律冲突（在线装=多源），若做只收
  「管理员显式添加的 HTTPS registry 源+lockfile 哈希钉版」（哈希钉版机制可先借给
  seed-sync 完整性校验，零风险）。
- **出网治理/egress**：强管控环境特性，随 K8s 化后评估。

## §9 对标公平面（我们不虚对方的，防误伤自研）

MCP 出站 OAuth（授权码+PKCE）；告警 webhook 幂等/风暴合并；自动化调度三态+锚点
防双跑；分层记忆（记忆原子/蒸馏/memory_search）；RAG+Milvus 知识面（对方文档无
检索面）；技能治理「装包≠开洞」（与其连接器策展同哲学）；SSE 观测/思维流/调用树/
token 双账本；e2e 600+ 断言与架构 policy 治理（对方无同位物）。
