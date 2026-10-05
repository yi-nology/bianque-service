# OpenOcta（八爪鱼）调研与对标

> 调研时间：2026-09-12～13。方法：GitHub 仓库浅克隆（openocta/openocta @ v1.0.x，Apache-2.0）+ 五个子系统源码级深读（调用编排/插件/Skill/MCP/数字员工，共约 300 次文件检索），并与扁鹊同期代码现状逐项对照。本文是调研结论与本批次落地的沉淀，供汇报与后续决策引用。
>
> **2026-10-05 二次复核**：重新浅克隆 master HEAD `0c7dac2`（2026-09-16，此后上游仅此一提交，changelog 最新 1.2.0@2026-07-08）。§2 十条源码结论逐条再核实**全部成立**，复核增量与扁鹊后端实现深度对比见 §7；§1–§6 保留 9-12 原文作历史记录。

## 1. 项目速览

| 项目 | 情况 |
|---|---|
| 定位 | 开源 IT 运维智能体（AIOps Agent），端侧桌面安装（Windows/macOS），管全栈资产；与扁鹊同赛道 |
| 仓库 | 2026-02-26 创建，3.1k stars / 382 forks（6 个半月）；Apache-2.0 |
| 代码构成 | TypeScript 2.6MB（Lit+Vite 控制台）> Go 1.9MB（后端运行时），约 127MB |
| 发版 | 5 个月约 10 个版本（v1.0.9 @ 2026-09-09），hotfix 式节奏（两次同日双发） |
| 架构 | Go 单二进制 + `go:embed` 内嵌控制台；Gateway 默认 127.0.0.1:18900；与 OpenClaw Gateway 的 WebSocket 协议兼容（自研重写而非 fork） |
| 商业化 | 技能/MCP/数字员工市场（resource.openocta.com）+ 企业版 OpenOcta Server（amc.openocta.com） |

**一句话画像**：端侧个人桌面的运维数字员工——「双击安装 30 秒 + Go 单二进制零依赖 + 四大本土 IM 通道」是它的核心卖点；治理与编排深度有限，README 叙事大幅领先代码现状（下文逐条核实）。

## 2. 五个子系统源码级结论

### 2.1 调用编排——真实现，押注 eino ADK

- 编排内核**不是手写 loop**：CloudWeGo Eino ADK（`adk/prebuilt/deep` DeepAgent + `adk.TurnLoop`），MaxIteration=50、单轮 10 分钟预算、工具调用后安全点抢占。
- 模型抽象只有两种线协议（OpenAI-compatible + Anthropic Messages），26 家预设供应商（国产覆盖密集：moonshot/zai/qianfan/xunfei/volces_ark/deepseek 等）；另有内嵌 llama.cpp（`/api/embedded-models/v1` 代理）与讯飞图片自研协议。
- 多轮靠 **transcript JSONL 每轮重水合**（非 ADK checkpoint），并配 `normalizeToolTurnMessageOrder` 中间件修复 toolResult 先于 assistant 落盘的乱序——真实踩坑后的补丁。
- 记忆三层：Knowledge Vault（Bleve 全文 + 可选向量混合检索 0.55/0.45，`memory_search` 工具）是真实现；会话内压缩用 eino 中间件（45% 截断清理 / 65% 模型摘要）；**「L4 Evolution 自主进化」只有读路径**（几个 md 注入 system prompt），`Store.Add/Replace/Remove` 全仓零调用——写路径空壳。
- 审批 = eino interrupt/resume 中间件，但**只拦 `execute` 一个工具**。
- 工程细节有亮点：Runtime 按「workspace+agent+model+MCP+skills 指纹」池化复用；模型流量强制绕过本地代理（修 Clash/V2Ray 的 TLS EOF）。

### 2.2 插件系统——没有插件系统

- `plugin-sdk` 是基于 Go 原生 `.so` 的动态加载器，**全仓零引用**（死代码）；配置 schema 里完整的 `PluginsConfig`（npm/archive/path 安装、allow/deny）是从 OpenClaw TS 上游镜像来的「配置化石」，后端零消费。
- 实际在用的只有 IM 通道 `ChannelPlugin` 接口（最小接口 + 可选能力接口 type-assertion 分层，设计尚可），注册靠改 `builtin/register.go` 硬编码，热更新 = StopAll 全量重建。
- 无 api_version、无兼容性门、无运行时发现。skills loader 里留有 `// TODO: Add plugin skill directories when plugin support is available`。

### 2.3 Skill 系统——渐进披露是真的，治理是空壳

- 本质：**SKILL.md 纯 Markdown 行为手册 + 按需注入**。system prompt 只放「名称+描述」清单，模型按需调 `skill` 工具（eino `adk/middlewares/skill`）把正文拉进上下文（渐进式披露）；extra/bundled/managed/workspace 四级目录合并覆盖。
- 治理空壳：frontmatter 手写逐行解析（非 YAML），`requires/os/bins` 检查字段定义了但元数据解析是 TODO 桩；市场版本号不参与安装判断，无升级逻辑；`skills.install` 是明示 stub。
- 数量核实：**「766+ Skills」是云端市场商品数，仓库内实际 8 个内置技能**（其中 self-improving 系列还是改自第三方仓库）。文档三处口径互不一致。
- 产品化亮点：`chat.extractSkill`（把成功会话提炼成 SKILL.md 草稿）、AI 辅助生成（skills.compose/analyze）、在线编辑器（保存前备份 + 失败回滚）——知识沉淀闭环是它最聪明的一块。

### 2.4 MCP——纯 client，能用但薄

- 官方 `modelcontextprotocol/go-sdk v1.1.0`；stdio + streamable-http + SSE 回退（URL 以 `/sse` 结尾启发式 + 失败回退）。无 server 端。
- 工具桥接干净：MCP 工具与内置工具实现同一 `tool.Tool` 接口进同一循环，`toolPrefix` 前缀解决多 server 同名冲突。
- 企业级配套基本缺失：**调用无超时**（配置里 timeoutSeconds 全仓零引用）、URL 连接无鉴权 header、无重连/健康检查、schema 有损转换（丢 enum/items）、结果只取纯文本、审批体系不覆盖 MCP 工具、全局 MCP 初始化被注释（每个 chat runtime 各起一套子进程连接，不跨会话复用）。
- `service: prometheus` 预设（docker→npx→PATH 三级探测）是不错的「一键接监控」产品化思路。

### 2.5 数字员工——会话模板 + 静态路由，Swarm/A2A 是标签

- 扒开看：**员工 = manifest{Prompt + SkillIDs 白名单 + 专属 MCP 子集} + 会话 key 命名约定**（`agent:main:employee:<id>`）。无进程隔离、无独立凭证、无员工级模型/预算。
- IM 路由是**静态配置绑定**（渠道配 `digitalEmployeeId`，一对一分流），无内容理解路由。
- 真价值在「跨入口统一会话身份」：Web 控制台、IM、cron、OpenAPI key 四入口收敛同一员工会话（跨入口持续记忆）；cron 绑定员工 + 投递渠道（SHA1 去重、企微群聊类型推断）。
- Swarm：房间/成员/配额/拓扑图是真代码，但无 planner、无结果自动回传汇总、防乒乓配置是死字段。**「A2A 协作底座」只引了 Google a2a-go 的类型库** + 默认关闭的 agent.json 卡片端点，无协议互通。
- docs 宣称的 7 个内置员工在仓库中不存在；「一键 Zabbix SRE / MySQL DBA」内容资产闭源在官网服务端。
- cron 投递失败静默吞掉（webhook 错误 `_ =` 丢弃）——与其「IM 值守」可靠性宣称有差距。

### 2.6 仓库卫生与叙事纪律（反面教训）

- `embedding_model.txt`：41KB 误提交的调试 dump，内容是打往本地网关的完整 curl 请求，**含真实用户对话数据**。
- 系统性模式：「README 领先代码」贯穿全程（L4 进化空壳、766 技能、内置员工不存在、A2A 贴标签、配置化石）——**参考竞品功能清单必须以代码为准**。

## 3. 与扁鹊逐项对照（调研时点结论）

| 维度 | OpenOcta | 扁鹊（调研时点） | 结论 |
|---|---|---|---|
| 编排内核 | eino ADK DeepAgent/TurnLoop | 同构建在 eino（agentkit） | 同栈；eino 中间件可直接评估采纳 |
| 技能注入 | eino skill 中间件渐进披露 | **已具备**：`runner.assemble` static/on_demand 双模式 + `use_skill` 按需工具 | 扁鹊自研已覆盖，无需引入 |
| 技能治理 | frontmatter 手写解析、无版本安装逻辑 | SkillRef 契约 + pack 清单 + lint/semver + 血缘 + 弃用窗口 | **扁鹊领先一个世代** |
| 插件机制 | `.so` 死代码 + 硬编码注册 | 领域包：LoadExperts + api_version 门 + 四闸门启停 + reload 热替换 | **扁鹊领先** |
| 专家路由 | 渠道→员工静态绑定 | 决策树 + 三层匹配 + clarify 有状态化 | **扁鹊领先** |
| MCP | 官方 SDK，超时/鉴权/复用/审批缺 | Pool 长连接复用 + 请求级 120s 超时 + 凭证注入；OnError 未接线、无远程面 | 各有缺口，本批次互补 |
| 自动化 | cron 60s 粒度、投递失败静默 | 链式续约 + 扫描兜底 + 锚点防双跑 + FR-11/12 通知 | **扁鹊领先** |
| IM 渠道 | 四通道原生 + 告警 Webhook 唤醒 | 仅出站 webhook 机器人（notifier） | **OpenOcta 领先**，待立项 |
| 知识沉淀 | extractSkill + AI 生成 + 在线编辑 | K1 飞轮只归档原始报告 | **OpenOcta 领先**，本批次补齐闭环 |
| 部署形态 | 桌面双击安装、30MB 单二进制 | 服务端平台化（embedded console 同打法） | 定位不同，各有所长 |

## 4. 本批次的借鉴决策与落地

**决策原则**：以代码为准、只借真价值、不引入治理倒退。计划文档见 `docs/superpowers/plans/2026-09-12-mcp-governance-and-runbook-distill.md`。

### 4.1 已落地（分支 feat/mcp-governance-runbook，16 commits）

**Phase 1 · MCP 治理加固**（对照 OpenOcta 的缺口清单反向加固扁鹊）

| 项 | 落地 | OpenOcta 对照 |
|---|---|---|
| 池失败可观测 | `EmitSystemEvent` 统一出口 + 接线 `pool.OnError` → `mcp_pool_error` 审计事件 | OpenOcta 的 MCP 失败同样静默，双方都补了 |
| 调用超时可配置 | `mcp.tool_timeout`（缺省 2m），经 Runner 贯通到调度器真执行路径（`ToolTimeout()`/`execTimeout()`） | OpenOcta 超时字段全仓零引用 |
| 远程接入面 | conf `url/headers`（$ENV 展开、头值不落日志）+ `BuildServerConfig` 纯函数收口（stdio/url 互斥 fail-fast、CWD shell 转义、url 模式拒凭证注入） | OpenOcta 同样支持三传输，但无鉴权 header |
| 降级显式化 | Pool 为 nil 时已批准方案降级 DryRun → `execution_degraded` warn 事件 + A30 用例 | OpenOcta 无对应机制 |

**Phase 2 · 会话提炼 Runbook 闭环**（对标 `chat.extractSkill`，结合扁鹊技能治理做强）

- `RunbookSvc.Distill`：素材组装（输入/环节报告/终报告，截断预算 6000/1500/12/5/500）→ LLM 提炼（prompt 硬性要求 + `<session_material>` 定界符 + 逃逸转义）→ **加载器同款 `ParseRichFrontmatter`+`Validate` 预检**（OpenOcta 没有这道预检）→ mock 模式确定性兜底（e2e 可测）。
- `InventorySvc.CreateSkill`：slug/pack 双正则校验（防路径遍历）+ 快照/磁盘双 409 + 写盘自动 reload + `skill_updated(kind=create)` 审计 + description 重写（换行折叠防键注入，写盘前解析复检）。
- API：`POST /api/v1/sessions/:session_id/distill`（404/400 BizError 语义）、`POST /api/v1/skills`（409 防重）。
- 前端 `RunbookDrawer` 双入口：会话头「提炼 Runbook」（mock 草稿黄条提示）+ 技能页「新建技能」；入库即热生效。
- 与 K1 知识飞轮分工：飞轮归档原始报告作 RAG 案例语料（`knowledge/cases/`），提炼产物进技能库作专家 `use_skill` 引用面。

### 4.2 前端对标批次（2026-09-13，spec 2026-09-13-console-overview-approvals）

OpenOcta 控制台（Lit+Vite）逐页对照后落地两块扁鹊缺失的产品面，其余明确不借：

| OpenOcta 页面 | 决策 | 落地 |
|---|---|---|
| overview 总览 + usage widgets | **借** | `GET /api/v1/overview` 现表聚合（会话分布/7 日用量与逐日趋势/资产健康/待审批/最近审计）+ 总览页：统计卡、7 日双趋势图、资产健康栅格（点击跳资产页）、审计事件；资产面单面失败降级计 0 + `degraded` 留痕，页面不 500 |
| approvals 审批中心 | **借** | `GET /api/v1/approvals?status=&limit=&offset=`（bq_approval 状态索引直查）+ 审批中心页：状态 Tab 分组、行展开复用既有审批卡（L4 双确认/倒计时/方案详情零重复实现）、会话列跳时间线；顶栏「待审批」徽标直达 |
| skill-library 技能在线编辑 | 已有 | 扁鹊 SkillsView 正文抽屉 + 热重载此前已覆盖 |
| knowledge-vault（含图谱） | 不借 | 扁鹊 K1 飞轮语料是机器消费面，会话列表+distill 已覆盖人读场景；图谱无对应数据语义 |
| model-plaza / channels(IM) / swarm 拓扑 | 不借 | IM 入站维持独立 spec 路线；其余无后端语义支撑 |

e2e 增 A33（总览聚合字段完整+今日桶联动+degraded 必空）/A34（审批列表 pending→decide→approved 收敛+总览待审批归零）。

### 4.3 明确不借（及理由）

| 项 | 理由 |
|---|---|
| eino `adk/middlewares/skill` 中间件 | 调研核实扁鹊 `assemble` 双模式 + `use_skill` 已等价覆盖，引入是重复建设 |
| Swarm / A2A / `.so` 插件 | OpenOcta 侧半成品/死代码，无借鉴价值 |
| 「L4 自进化」记忆叙事 | 写路径空壳，营销概念 |
| summarize/reduction 中间件 | 扁鹊多轮历史已有截断策略；收益存疑，留评估项 |

## 5. 落地质量门禁

- e2e 验收 **PASS=168 FAIL=0**（含 A30 降级留痕 2 断言 + A31 提炼闭环 8 断言）；`go test ./...` 全绿；build/vet 干净；pack-lint 0 警告。
- 流程：subagent-driven-development——每任务独立实现子代理 + 独立评审（2 个任务触发修复轮各 1 轮收敛）+ 全分支终审（3 Important + 2 fix-now 修复波复审 5/5 ADDRESSED）+ 5 项 follow-up 全清。
- 过程中评审网捕获并修复的计划样例代码缺陷：无 CWD stdio 经 `sh -c` 重解析的转义缺口（改直 exec）、CreateSkill pack 路径遍历（加 `packNameRe` 校验）、llmDraft 围栏口径不一致（返回前 stripFence）、产品级凭证主密钥写盘无 MkdirAll（fresh clone 启动必踩）。

## 6. 遗留路线

1. **IM 渠道入站**（唯一未启动的大项，原定独立 spec）：企微/钉钉/飞书回调接入 → 决策树路由进专家（复用扁鹊已有路由，不做 OpenOcta 式静态绑定）→ notifier 四通道回程。需独立安全设计（回调验签、防重放、租户边界）与产品拍板。
2. 低价值留档项：含 `": "` 的多行描述会被复检 400 拒（可做转义友好化）；A28「8s 内 2 拍」计时断言在高载下偶发失配（复跑即绿，已拆其 fail 文案里的变量名字节炸弹 `$RUNS≠`——C locale 下高位字节并入 bash 变量名扫描，`set -u` 致命）。

## 7. 2026-10-05 复核与后端实现深度对比

> 复核方法：重新浅克隆 master（HEAD `0c7dac2`）+ 两路并行源码勘探（OpenOcta 全量再核对 / 扁鹊当前工作树 13 维盘点）。本节为增量记录，OpenOcta 路径均相对 `src/`。

### 7.1 上游动态与复核基准

- **上游基本停滞**：距 v1.0.x 调研后 master 仅一个提交（Add LICENSE，2026-09-16）；changelog 最新版本 1.2.0@2026-07-08（changelog 版本号与 git tag 序列不完全对应，以 master HEAD 为准）。扁鹊同期推进约 100 个批次，**双方后端深度差距进一步拉大**。
- §2 十条源码结论逐条复核**全部仍成立**（判定表见 §7.2）；仓库卫生问题 `embedding_model.txt`（41KB 含真实用户对话的调试 dump）到 HEAD **仍在仓库根**。

### 7.2 十条结论复核判定

| # | 结论（§2） | HEAD 状态 | 关键证据（HEAD 重新核实） |
|---|---|---|---|
| 1 | 编排=eino ADK DeepAgent+TurnLoop，JSONL 每轮重水化 | 仍成立（有小补） | `agent/eino/engine.go:116`；`agent/runtime/runtime.go:136`（MaxIteration=50）；`session_turn_loop.go:241`（WithPreempt AfterToolCalls）。**新增：TurnLoop checkpoint 双写（file_checkpoint_store）+ preempt 发 `stop_reason:"preempted"` 事件（:402-408）** |
| 2 | 插件系统不存在 | 仍成立 | plugin-sdk 全仓零 import；`config/schema.go:428` PluginsConfig 零消费；`channels/builtin/register.go:18` 硬编码五通道注册 |
| 3 | Skill 渐进披露真、治理空壳 | 仍成立（机理确凿） | `skills/loader.go:373-380` parseMetadata 只读 skillKey → Metadata.OS/Requires 永空 → `skills/filter.go:50-72` 的 OS 检查是**永不触发的死代码**；skills.install stub（`handlers/skills.go:1239`）；市场安装请求无 version 字段（`site_install.go:26`） |
| 4 | MCP 纯 client 且脆弱 | 仍成立 | `acp/mcp/client.go:167-180` 超时配置零消费；:80-99 URL 无鉴权 header；`manager.go:19-46` 连接失败仅 log 不重试；:162-175 schema 丢 enum/items；`engine.go:100` 审批只拦 execute；`handlers/chat.go:2290` 每 runtime 各起连接 |
| 5 | 员工=manifest+静态路由 | 仍成立（一处细化） | `employees/store.go:14`；`inbound_sink.go:53-71`。**细化：OpenAPI 入口会话 key 带 `:run:<rec>:<conv>` 后缀（`open_api_chat.go:159`），与 Web/IM 非真同会话，仅共享员工指纹池——「四入口同一会话」修正为三入口+OpenAPI 同池** |
| 6 | Swarm 无 planner；A2A 贴标签 | 仍成立 | `swarm/orchestrator.go:152-204` 成员产出只广播不聚合回传主会话；a2a 端点默认 404（`gateway/http/a2a.go:26`） |
| 7 | 「L4 自进化」写路径零调用 | 仍成立 | `agent/evolution/store.go:147,180,216` Add/Replace/Remove 全仓零调用；唯一消费者 `runtime.go:168` 只读注入 |
| 8 | cron 投递失败静默 | 仍成立 | `cron_delivery.go:167` invoke 三哑赋值；:195-197 webhook 失败无日志直接 return |
| 9 | 审批只拦 execute | 仍成立+恶化 | `approval_middleware.go:25-46` 拦截集合仅 "execute"；**第二套 `pkg/security` ApprovalQueue 全仓无生产者（只有读侧），exec.approvals.* 全 stub（`handlers/exec_approvals.go`）；命令策略落盘 `DefaultMode:"bypassPermissions"`（runtime.go:409）**——详见 §7.3-⑥ |
| 10 | Runtime 指纹池化 | 仍成立 | `chat_runtime_pool.go:12-48` sha256 十因子指纹；池内 MCP 连接随 runtime 重建不跨会话（chat.go:2358 onEvict） |

### 7.3 复核增量八条（新发现）

1. **本地推理是 1.2.0 唯一的真材料**：`pkg/embeddedmodels` 43 文件 5323 行——hybridgroup/yzma **进程内 llama.cpp（purego 绑定，非子进程）**+ 模型广场（内嵌 77 条目目录/下载/内存适配推荐）+ OpenAI 兼容代理（`/api/embedded-models/v1` chat/completions 含流式与 tool-calls 解析、`/v1/embeddings`）；三平台运行时坑全处理（macOS `macffi` 预置签名 libffi 绕 AMFI、Windows VC runtime/DLL path 特判），带 14 个测试文件。
2. **应用自更新真代码**：`pkg/appupdate`——deb/rpm（systemd stop→dpkg→enable→start 自退进程）/dmg（hdiutil+ditto）/exe 全平台，桌面与服务端共用版本检查 API。
3. **cozeloop trace 默认外发（事故级默认值）**：eino-ext callbacks/cozeloop 挂全局回调导出模型/工具 span，config schema **硬编码默认 workspace/token**，未配置时 enabled=true 即默认向外部端点上发调用链数据。
4. **go-rod 浏览器自动化=唯一联网执行面**：有头 Chromium 单例多 tab CDP 管理+浏览器自动安装（`pkg/browser`）；web_search/web_fetch 普通网页工具被硬编码禁用（runtime.go:362-365）。
5. **网关 HTTP 鉴权硬编码禁用**：`gateway/http/auth.go:16` `const gatewayHTTPAuthDisabled = true`——全部 `/api/*` 的 token 校验直通（注释自述「恢复校验时改为 false」）；WS 未配置 token 即匿名可用。
6. **审批安全三实锤**（承接 §7.2-⑨）：拦截面仅 execute 一工具；ApprovalQueue 无生产者=第二套审批只有读侧空转；命令策略落盘 bypassPermissions。服务端形态部署即接近裸奔。
7. 工程质量信号：75 个 _test.go 集中在 eino/embeddedmodels/a2ui，`src/test/` 仅 1 个端到端协议测试；非测试代码 68 处 TODO/stub；`_ =` 静默丢弃密集（webhook 失败无日志）；chat.go 3200+ 行巨石。
8. token 统计进 transcript 但 **Go 侧无价格表不算钱**（usage.go 以 MissingCostEntries 计缺失）；成本口径依赖上游写入的 cost 字段。

### 7.4 与扁鹊后端实现深度对比（2026-10-05 口径）

**总评**：同一技术栈（Go + CloudWeGo eino）长出的两个物种——OpenOcta=桌面单进程+文件存储+会话内循环的个人数字员工；扁鹊=服务端多副本+PG 状态机+平台治理的编排平台。治理/可靠性/编排/安全四轴扁鹊全面领先；OpenOcta 独有优势收敛在三个**产品面**（本地 GGUF 推理/IM 通道广度/浏览器自动化），而非后端深度。

基本盘：

| | OpenOcta | 扁鹊（2026-10-05 工作树） |
|---|---|---|
| 宿主/并发 | 桌面 Wails/systemd 网关/CLI 三宿主单进程；每 sessionKey 池化 Runtime，无队列无调度器（唯一调度器=cron） | 服务端单二进制多副本；创建/执行分离——bq_session 入队→leader 租约 dispatcher 认领→在飞限幅（缺省 8） |
| 存储 | 全文件（JSON/JSONL/Bleve），sessions.json 全量读写，无数据库无事务 | PostgreSQL 20+ 张 bq_* 表，输入队列/取消控制/恢复全表驱动 |
| 多租户 | 无（渠道发信人白名单是唯一入站防线） | team_id 贯穿会话/凭证/链/工单/自动化，三档可见性 |
| 工程规模 | 431 go 文件≈6.2 万行（不含测试）/75 测试文件/集成测试近空白 | 236 个 _test.go；e2e 3778 行≈839 断言；architecture-check 门禁+BATCHES.md 领号制 |
| 巨石信号 | chat.go 3200+ 行；68 处 TODO/stub；`_ =` 静默丢弃密集 | runApp 484 行组合根为已知最厚点（后端重构批四轮拆分后） |

**编排内核（同栈不同哲学）**：OpenOcta 直接消费 eino ADK 预制件（deep DeepAgent+TurnLoop+JSONL 每轮重水化），质量是全仓最高但天花板=单进程内存态；扁鹊自建 agentkit+自研调度平面——created→running 条件迁移认领（零行退出=双跑守卫）、共享墙钟 deadline、跨副本取消控制事件、实例心跳租约孤儿恢复（RecoverInterrupted）、panic 防线、链级 checkpoint 逐节点存报告+输入哈希防漂移。复杂度显著更高，换来的正是多副本水平扩展与崩溃可恢复——桌面工具与服务平台的一道分水岭。一个对偶：OpenOcta 的 Runtime 指纹池化（sha256 十因子）设计干净，但池内 MCP 连接随 runtime 重建、不跨会话；扁鹊是进程级 MCP Pool 跨会话长连接复用。

九面对照：

| 面 | OpenOcta | 扁鹊 | 定性 |
|---|---|---|---|
| 意图路由 | 渠道→员工静态配置一对一日绑定，无内容理解 | 七层决策链（硬规则→消歧→P0→概念守卫→LLM 0.6 门槛→关键词→症状兜底）+词表外置包 YAML+粘性/澄清四态+路由 golden 门禁 | 碾压 |
| 多智能体编排 | DeepAgent 单体循环；Swarm 有房间配额但无 planner 无结果回传；A2A 仅类型引用 | 链 DAG 校验+并行 FanIn+条件边+结论合议层（多报告裁决+证据档位）+终报结构化（final_report_json 双写/severity 聚合/覆写尾迹） | 碾压 |
| MCP | 纯 client：无超时/无鉴权 header/无重连/schema 丢 enum/审批不覆盖/连接不跨会话 | 池长连接复用+可配超时贯通真执行路径+policy 审计闸+凭证声明式注入+OAuth2 PKCE+outputSchema 注册表+包声明缺省硬关+反向 MCP server | 碾压 |
| 插件/技能 | .so 死代码+配置化石+frontmatter 解析桩致 requires/os 死代码+install stub | 插件容器（缺省硬关/保留名/原子回滚）+pack-lint semver 门+血缘+hub 索引面+安装 provenance+zip 直传 | 领先一个世代 |
| 审批/安全 | HTTP 鉴权硬编码禁用+审批只拦 execute+队列无生产者+bypassPermissions | 四模式权限+受审执行通道（HMAC approvaltoken）+JWT/OIDC+匿名配额+行为审计+netguard SSRF 守卫 | 碾压（其服务端部署≈裸奔） |
| 记忆/知识 | Knowledge Vault 真实现（Bleve+向量 0.55/0.45 混检，无 key 退化关键词）；L4 写路径零调用 | bq_memory_atom 三级锚点+签名去重+RAG 双态（Milvus/TF-IDF 兜底）+K1 飞轮+Runbook 提炼+患者画像 | 领先（其 vault 检索实现本身干净） |
| 可观测 | token 进 transcript 但无价格表不算钱；cozeloop 默认外发 | 事件面约 40 种+按模型计价+OTel GenAI span+决策树逐层 trace+watchdog 不变量+事件保留策略 | 领先 |
| 自动化/可靠性 | cron 投递失败至今静默丢弃，无重试无死信 | 自动化链 anchor 认领防双跑+续约+扫期；告警路由 DB 化+告警直起诊断链；webhook HMAC 强制档 | 碾压 |
| 会话/状态 | transcript JSONL 单一事实源（优雅但有全量读写天花板） | bq_session+bq_event 双核心，事件保留策略+历史压缩+SSE 先订阅再回放补窗口 | 领先 |

### 7.5 行动含义

1. 9-12 借鉴批次（MCP 治理+Runbook 提炼）之后，剩余可借面收敛为三个产品向：**①本地推理**（需先拍板要不要桌面/离线形态；扁鹊 embedding 走外置 TEI，无零依赖本地推理对应物）、**②IM 通道补广度**（勘误：钉钉 stream 扁鹊批次九十九已有，真缺口=QQ 开放平台机器人——已随批次一百四十三落地；wecom-aibot 智能机器人——已随批次一百四十六落地，官方 SDK race 实证弃用转手写；iLink 个人微信中继明确不借=第三方合规风险）、**③go-rod 浏览器自动化工具面**。均属产品面，非后端深度问题。
2. §3 对照表无需改写：十条结论全部维持；OpenOcta 上游停滞期间本节随批低频复核即可——建议触发点为其 changelog 出现大于 1.2.0 的版本再全量复核。
3. OpenOcta 安全三实锤（§7.3-⑤⑥）可作反向检查清单：扁鹊对照项均已有闸（authn 中间件/受审执行通道/策略模式缺省非 bypass），无对应缺口。
