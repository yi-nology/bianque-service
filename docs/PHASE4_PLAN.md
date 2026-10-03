# PHASE4_PLAN — 能力补全路线（批次九十~一百）

> **执行方式**：每批次启动时按 `docs/superpowers/plans/` 惯例出各自的细节实施计划
> （逐任务 TDD），再按 superpowers:subagent-driven-development 或 executing-plans 执行。
> 本文件是批次分解与设计定向，编号撞车顺延（先例：批次八十八；2026-10-02 实况：原规划
批次九十三（团队/工作区作用域）被 IM 通道 DB 化占用，团队作用域随 OIDC 顺延重排）。

**Goal**：补齐 `docs/OPEN_SOURCE_GAP_20261002.md` 全部差距（除 RAG 深度 G13——2026-10-02
用户拍板「再等下」），让扁鹊从「纯诊断 Agent」补全为「带底盘、可交付企业的运维平台」。

**依据**：差距报告 G1~G15。P0=G1 遥测/G2 组织面/G3 修复闭环；P1=G4~G8；P2=G9~G12。

## 全局约束（每批次隐含，出处 AGENTS.md）

- 一切 go build/test 带 `CGO_ENABLED=0`；e2e 用安全端口 8933/8939/8943+（A60–A76 写死 8934–8942）。
- 新模块/新依赖方向**先改 docs/architecture-policy.yaml 再写代码**，提交前过 `make architecture-check`。
- 涉前端批次 `make console-build` 与 go build **成对**；e2e 脚本改动必 `bash -n` + 全量跑，
  shell 变量一律 `${VAR}`（bash 3.2 多字节炸弹）；非 TTY 安静模式已就位。
- 提交 `git add <具体路径>` 禁 `-A`；中文批量 Edit 后 grep U+FFFD；动手前看 git log/status。
- **内容资产单源**：新增/修改技能（如 loki-triage）编辑点=hub 仓 → `bq-markettool seed-sync
  --apply` → pack-lint → go build；禁直改 experts/ 与 seed 快照。
- 治理铁律沿用：MCP 面**缺省硬关**（装包≠开洞）、审批 deny-by-default（G3 不得引入旁路）、
  密钥永不进 LLM 上下文、出网过 netguard。
- 平台代码不上 GitHub；并行会话协作：Edit 撞 modified since read 必须重读叠加。

---

## 批次九十 · 遥测查询面补齐（G1a）

**目标**：把 datasources 从「Prometheus/Alertmanager/Nightingale 三只读」扩成五源，日志与
ES 查询成为诊断链一等工具。

**落点**：
- Modify：`internal/credentials/render_datasources.go`（source 增 `loki`/`elastic` 两类，
  凭证字段 `loki_url/loki_token/es_url/es_token` 渲染进 datasources MCP server 配置）
- Modify：`tools/servers/datasources/`（新增 loki_query_range/loki_labels/es_search 工具，
  按 askops 守卫风格：URL 白名单+netguard+超时部分输出）；`tools/catalog/catalog.go` Spec 不变
  （server 已登记），补 SelfChecks 自检项
- 内容资产：hub 仓 obs-ops 包新增 `loki-triage` 技能、更新 prometheus-triage（→ seed-sync）

**验收**：e2e 新段起本地假 Prometheus/Loki/ES（静态 JSON 上游）验证查询工具经 MCP 可调、
netguard 拒内网元数据地址；obs-ops 技能被命中。

**依赖**：无。**体量**：1 会话。

## 批次九十一 · 告警关联降噪 + 事件→记忆沉淀（G1b+G14）

**目标**：告警进链前先关联（时间窗+拓扑键），风暴不再逐条淹链；webhook/告警事件自动沉淀事实卡。

**落点**：
- Modify：`internal/service/alert_svc.go`（fingerprint 幂等与风暴合并保留，其上加 correlation
  group：时间窗×host/cluster 拓扑键聚组，组内共享链路由去重派发；组字段落库供 UI 展示）
- Modify：`internal/service/memory_svc.go`（新增 `CreateFromEvent`：机器身份、subject=host/cluster、
  走既有 Resolve 审批态而非直接生效，jaccardBigram 去重复用）
- Modify：`internal/service/webhook_svc.go`（事件源管道加 sink=memory 出口，过滤模板四段不变）
- 变更关联：部署类事件（cicd/告警 source 标记）与告警在窗内 join，链输入附「最近变更」上下文
  （robusta 先例）

**验收**：e2e 断言：N 条同 host 告警→1 组 1 链；事件→bq_memory_atom 待审批行落库；部署事件
关联字段出现在链输入。

**依赖**：九十（日志查询用于组内深挖，可后补）。**体量**：1 会话。

## 批次九十二 · OIDC 登录（G2a）

**目标**：企业 IdP 对接，本地账号可 link。

**落点**：
- Create：`internal/auth/oidc.go`（authorization code + PKCE、discovery、JWKS 验签、
  claim→bq_user upsert、sub↔本地用户绑定表列）；conf `auth.oidc{issuer,client_id,client_secret,
  scopes,claim_map}`，未配置时零行为（现网形态不变）
- Modify：`internal/auth/auth.go`（登录入口分流：本地口令/OIDC 回调二态）；IDL auth 域 + handler
- 前端：登录页加「SSO 登录」入口（console-build 成对纪律）

**验收**：单测 JWKS 验签/账号 link 幂等（内嵌测试 issuer）；e2e 段起 Go 假 IdP
（`tools/devtools/fakeoidc`，沿 e2e 去 python 化惯例）全链过；auth.enabled 关闭时形态不变。

**依赖**：无（九十三的软前置——身份源，但本地用户也能进团队，可并行）。
**体量**：1 会话。

## 批次九十四 · 团队/工作区作用域（G2b）

> 编号注：原排批次九十三；IM 通道 DB 化（并行会话）先占九十三，本批顺延九十四。

**目标**：org 面最小可用：团队表+资源作用域+凭证三档，多团队互不可见。

**落点**：
- Modify：`internal/model/models.go`（bq_team/bq_team_member；session/knowledge/credential/
  包可见性加 team_id，NULL=全局向后兼容）；迁移走 repo.Migrate 既有退避先例
- Modify：中间件注入团队过滤（沿用「权限面三态收口」红线：LoggedIn&&!Admin 才收紧，保 e2e
  匿名形态）；凭证作用域 global/team/user 三档（对齐 CubePlex）
- 前端：团队管理页（adminOnly）+资源列表按团队过滤
- 越权面：逐端点属主校验（IDOR 审计先例批次五十四方法照走）

**验收**：e2e：A 用户建团队+成员，B 团队不可见其会话/知识/凭证；匿名形态全量回归不破。

**依赖**：九十二软依赖。**体量**：1~2 会话（表+中间件+前端+越权审计）。

## 批次九十五 · 受审执行通道（G3 一阶段，并行会话落地）

> 编号注：受审执行通道=九十五（用户裁决）；G3 二阶段（post-verify/回写/自动执行面）挂账见该批记忆。

> 编号注：原排九十四，顺延九十五（A92/A93/A94 段号已占）。

**进度（2026-10-02 一阶段已落地）**：受审变更执行通道三仓一体——ask-ops
run_approved_command(_s) + 执行凭据（approve-what-you-execute）+ 执行器分流 +
remediation_executed 事件 + hub 编目变更块（changes/*.yaml + provides_changes +
validator 第 6 层）+ approval.curated_only 站点收紧门（设计稿
docs/superpowers/specs/2026-10-02-approved-change-channel-design.md，e2e A89 在套）。
原规划子项裁撤/挂账说明：技能 frontmatter `remediation: true` 标记由 `provides_changes`
编目体系取代（更强：参数化+模板固化）；decide `auto_execute` 语义未引入（现行语义本就是
批准即执行，PHASE4 草案的 checkbox 是另一语义，若做属「批准不执行」分支，二阶段另议）。
**二阶段已落地（2026-10-03，挂账清零）**：post-verify 恢复确认（告警解除 am_alerts 溯源+
编目 verify_readonly 自动执行，未通过→验证低置信→既有 needs_review 判据自动接手）、告警
callback remediation 回执回推、审批卡编目标记（web PlanReportView+IM 卡）——修复闭环
「告警→诊断→受审执行→恢复确认→回推」全链贯通。

**目标**：审批通过→受限自动执行→事后验证→回写，全程零审批旁路。

**落点**：
- Modify：`internal/service/approval_svc.go`（decide 时可选 `auto_execute` 语义：通过即触发
  预案执行，仍走既有 executor 三重门；L4 双确认动作**不开放**此选项）
- Modify：技能 frontmatter 增 `remediation: true` 标记 + 校验（pack-lint）；仅标记技能可进
  自动执行白名单
- Modify：`internal/engine/scheduler/`（执行后 post-verify 步骤：调九十的 Prometheus/datasources
  查询确认指标恢复，失败→needs_review 终态，先例语义复用）
- 回写：`alert_svc.go` C1 callback 已有——执行结果 JSON 扩展 remediation 字段回推
- 前端：审批卡「通过并自动执行」checkbox（仅 remediation 技能可见）

**验收**：e2e：BQ_MOCK_FORCE_APPROVAL 先例扩展——审批通过→mock 执行→verify 过→终态 succeeded
+callback 含 remediation；verify 失败→needs_review；L4 动作无自动执行入口（负断言）。

**依赖**：九十（验证数据源）。**体量**：1~2 会话。

## 批次九十五 · 上下文预算工程化（G4）

**目标**：接真实日志后上下文不爆炸：per-tool 预算配置化、大结果落盘、日志先统计后采样。

**落点**：
- Modify：`internal/engine/runner/`（per-tool 输出预算按 tool class 配置化，超限截断+落
  Artifacts 版本化产物（批次八十六复用），SSE 附 artifact 引用）
- Modify：`tools/servers/datasources/` loki 工具内置采样策略：先 stats/直方图后定向 query_range
  采样（incidentfox 先例），预算常量进 manifest
- Modify：`internal/repo/repo_usage*.go` 报表加 per-tool 维度（批次八十七台账复用）

**验收**：e2e：超大 mock 日志→采样后进上下文有界、artifact 可下载、用量报表出现工具维度。

**依赖**：九十。**体量**：1 会话。

## 批次九十六 · 评测在线化（G5）

**目标**：golden 评测（scripts/eval-golden 20 工单）升为平台能力：案例集回放、模型 A/B、
成本-质量曲线。

**落点**：
- Create：IDL eval 域 + `internal/service/eval_svc.go`（评测案例集/运行/评分表；复用金标准
  runner 语义与 admin 身份铁律——anon_quota 5 问/天限制）
- Modify：`scripts/eval-golden/` 与平台评测共享案例集格式（JSON 单源）
- 前端：评测页（运行矩阵/两模型对比/成本曲线——usage ledger 复用）；CI 门禁可选（exit code
  语义已有）

**验收**：e2e：创建案例集→mock 模型跑两档→对比页出分差与成本差。

**依赖**：无。**体量**：1~2 会话。

## 批次九十七 · MCP Server 形态（G6）

**目标**：把扁鹊诊断能力暴露为 MCP server，可被 IDE/IM/外部平台编排。

**落点**：
- Create：`internal/mcpserver/`（stdio+HTTP 双 transport；tools=create_session/append_message/
  run_status/get_report/search_memory/run_chain；**缺省硬关** `conf.mcp_server.enabled=false`，
  token 认证+工具白名单——MaxKB CVE-2026-77518 教训+「装包≠开洞」纪律）
- Modify：`docs/architecture-policy.yaml` 先登记新模块依赖方向（mcpserver → service 单向）
- A2A 互操作不排批（kagent 对接择机，登记 policy exceptions）

**验收**：e2e：关=端口不监听；开=Go MCP 客户端（复用 mcpclient 协议面）列工具/建会话/取报告
全链；未带 token 401。

**依赖**：无。**体量**：1 会话。

## 批次九十八 · K8s 声明式深化 + 会话 fork（G7）

**目标**：GitOps 友好 + 会话可分叉；CRD/Operator 不做（YAGNI，登记 policy 例外说明）。

**落点**：
- Modify：`deploy/kubernetes/helm/bianque/`（专家包/技能目录经 ConfigMap/挂载渲染为 seed 源，
  沿 experts ro 宿主侧先例；values 显式开关）
- Modify：`internal/model/models.go` + scheduler（session 加 `parent_session_id`，fork 复制
  上下文与断点续跑锚点（chain_resume 锚点复用语义照走）；前端会话菜单「分叉」）
- seed 完整性：seed-sync 落 `skills-lock.json`（computedHash 哈希钉版，CubePlex 借鉴）+
  pack-lint 校验

**验收**：e2e：fork 会话续跑命中父会话锚点不重跑只读节点；Helm 渲染 lint 过。

**依赖**：无。**体量**：1 会话。

## 批次九十九 · 双向工单 + wecom/dingtalk 入站（G8+G10）

> 落地注记（2026-10-03）：钉钉 Stream 入站通道 + 工单回写适配器（Jira/PagerDuty）已落地
>（CHANGELOG 2026-10-03 批次九十九条目）；wecom 入站与工单创建/状态流转已随批次一百零一
>（企微回调通道）/992312d（Jira 创建/流转/搜索三原语）补齐；**双向取单已随批次一百零二落地**
>（TicketSource 源行+定时轮询取单建会话+终态结论评论回写+凭证 defs/jira+管理面五端点，
> 单测三腿+e2e TS 段）。

**目标**：告警/诊断结论回写工单系统；IM 通道补企微/钉钉入站（绑诊断闭环，不做纯转发——
botkube 教训）。

**落点**：
- Create：`internal/service/ticket_svc.go`（Jira REST/PagerDuty Events API 适配器：取单→
  触发链→结论回写；凭证走 credentials 平面；netguard 出网）
- Modify：`internal/im/`（wecom/dingtalk 入站通道，`config.go:286` Phase④ 预留位兑现；
  群聊二态与附件入站复用批次八十五形态；绑定模型 agent:channel:subject 照飞书先例）

**验收**：e2e：假 Jira 上游全链（webhook 进→链跑→回写 comment）；wecom 假回调入站建会话出
审批卡。

**依赖**：九十四（回写语义）。**体量**：1~2 会话。

## 批次一百 · 远程技能注册表（G11）

> **已收官（2026-10-03，45c12bb）**：install 远端流程接 skills-lock computedHash 校验
> （一致/篡改/无锁三态单测）；在线安装源本身早已支持（resolveBundle git 浅克隆）。
> skills-lock 钉版在批次九十八先行落地。**PHASE4 计划批次全部收官。**
> skills.sh 评估结论（2026-10-03）：无开放注册表 API，条目=GitHub 仓引用——已由
> `install -url <git>` 覆盖，无需独立适配器。

**目标**：hub 注册表在线安装+哈希钉版，离线单源纪律保持（hub 仍唯一编辑点）。

**落点**：
- Modify：`cmd/bq-markettool/`（seed-sync 增 `--remote <registry-url>`：在线 harvest→本地
  convert 管线不变；skills-lock.json 锁定版本+computedHash，安装时校验）
- Modify：pack-lint 增 lock 一致性门禁

**验收**：单测：哈希不符拒绝安装；e2e：本地文件注册表模拟远程全链。

**依赖**：无。**体量**：1 会话。

---

## 挂起与不做（登记，勿当遗漏）

- **G13 RAG 深度 + 文档解析（docling 级）**：2026-10-02 用户拍板「再等下再弄，现在不着急」。
  现状缺省 local TF-IDF 够用；启动时与知识编译→SKILL.md 飞轮合并成一批。
- **G12 沙箱/浏览器**：扁鹊执行面=目标机，本地沙箱需求弱；浏览器自动化经 conf `mcp.servers`
  挂外部 playwright MCP server 即可（零代码，配置登记）。专用沙箱批次视用户需求另立。
- **G15 FinOps**：不做（定位外）。
- **G9 集成广度**：不排批，按客户需求逐个挂 datasources/MCP 工具（架构已承载）。

## 依赖图与顺序

```
九十(遥测) ─┬─→ 九十一(降噪+沉淀) ─→ 九十四(修复闭环) ─→ 九十九(工单回写)
            └─→ 九十五(预算采样)
九十二(OIDC) ─→ 九十三(团队作用域)
九十六(评测) / 九十七(MCP Server) / 九十八(GitOps+fork) / 一百(注册表)：独立，任意插排
```

P0 三条=九十~九十四（前五批）与 P1 首批（九十五~九十八）**全部落地**；P2=九十九（钉钉入站+工单回写已落地，wecom/v2 挂账）与一百（待做，skills-lock 已先行）。
实际编号映射（2026-10-03 对齐）：九十遥测/九十一告警关联/九十二 OIDC/九十三 IM 通道
DB 化/九十四 团队作用域/九十五受审执行通道（G3 一阶段，二阶段挂账）——以上全数落地；
九十六=MCP Server 形态（已落地）；九十七=评测在线化（已落地；A96 判分断言已随 e453148
收口——eval 等终态放宽 waiting_approval+A95 段首 pkill 连坐修复，8951 隔离轮全量
757/0 定案）；九十八=K8s 声明式+会话 fork（已落地 f3725ab）。
**剩余待做：批次九十五（G4 上下文预算工程化）、九十九（双向工单+入站 IM 扩面）、
一百（远程技能注册表）。**
