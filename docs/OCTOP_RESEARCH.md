# Octop（腾讯云）调研与对标

> 调研时间：2026-09-29~30。方法：GitHub 仓库家族浅克隆（主仓 TencentCloud/Octop @ v1.0.2b5，MIT；拆分包 octop-harness / octop-gateway / octop-memory，均 2026-09-24 从主仓拆出）+ 五路子代理源码级深读（主仓应用层 / Agent 运行时 / 记忆系统 / IM 通道 / 前端与文档），合计约 285 次文件检索，并与扁鹊现状逐项对照。本文为调研结论沉淀，供汇报与后续决策引用。

## 1. 项目速览

| 项目 | 情况 |
|---|---|
| 定位 | 开源、自托管的多用户多 Agent AI 助手平台（家庭 / 小团队 / 个人数字生命体），前身腾讯云内部项目 LightClaw ACE，2026-09-14 正式开源。与扁鹊不构成正面竞品（通用助手 vs 运维诊断平台），但**平台机制高度同构** |
| 仓库 | 2026-07-08 建仓；5744 stars / 714 forks / 589 open issues（09-30 时点）；46 位贡献者（Top2 实为同一人双账号 170+169 commits） |
| 架构 | 主仓 = 薄应用层（Python 3.12 + FastAPI，src 637 个 py 文件）+ 控制台（React18 + TS + Vite + antd，17.8 万行）；引擎拆四个独立 PyPI 包：octop-harness（LangGraph/deepagents 运行时）、octop-gateway（10 通道桥）、octop-memory（分层记忆）、octop-browser（CDP 浏览器） |
| 发版 | 两周 8 版（v0.9.35 → v1.0.2b5，09-13~09-29），日级 hotfix 节奏；拆包（09-24）后四仓独立推进 |
| 测试 | 仓库家族合计约 13 万行测试：主仓 474 文件 8.4 万行（unit/integration/live 三层）、harness 1063 个 test 函数 2 万行、memory 1261 个 2.3 万行、gateway 480 个 9.8k 行；mypy strict 全量 + ruff + Windows CI + i18n key 中英一致性测试 |
| 分发 | 一键安装脚本（COS 分发，uv 自建 Python 3.12 venv，免装 Python）、Docker、桌面端（**Wails v3 Go 壳**非 Electron）、飞牛 NAS fpk 双包、portable 绿色 zip 六平台矩阵 |

**一句话画像**：平台机制完成度远超 OpenOcta 的「正经大厂开源」——多用户、IM 通道、分层记忆、HITL 审批四个面都是真实现且工程密度高；核心短板在运维纵深（几乎没有）与安全对抗（shell guard 可平凡绕过）。**它 09-24 把引擎从主仓拆成四个独立包的动作，与扁鹊「通用件沉淀 agentkit」的路线互为印证。**

## 2. 五路子系统源码级结论

### 2.1 主仓应用层——薄壳 + 组合根 + 单进程重建

- **模块地图**：`src/octop` 四件套 config/launch/api/cli + `infra/` 21 个域包（agents/connectors/cron/db/gateway/knowledge/users/bridge…）。根 AGENTS.md 30KB 与扁鹊同体裁：依赖单向 `dashboard→api→infra→utils`，infra 禁 import api/cli，路由必须薄，全仓 async 禁阻塞 I/O。
- **单进程三入口收敛**：`octop run` → `OctopServer.start()`（infra/server.py:283）启动扫描专家库 → 播种内置插件 → 延迟绑定控制面 DB → `_boot_runtime` 起 Gateway/Cron/备份/恢复未完成索引任务。Web UI（WebSocket）、CLI、IM 通道全部实现为 gateway 包 `ChannelManager` 下的 channel，统一进 **`GlobalProcessor.__call__`**（infra/gateway/process/processor.py:605，README 写的 "HarnessProcessor" 这个类名不存在）。重启状态全部从控制面 DB 重建：非 stopped 的 agent 全部拉起（manager.py:464）、通道重连、cron 重排、知识索引续跑。
- **多用户隔离**：JWT HS256（secret 首启 os.urandom 生成）+ 滑动续期（剩 1/3 寿命时响应头下发新 token）；角色 = `user_role` 模板表（v018），约 25 个权限 key 的 `PERMISSIONS` 目录 + `require_permission()` 依赖工厂；邀请码一次性 11 位、1-90 天、IP 限流 20 次/60s、**可携带角色模板**。每用户隔离覆盖 agent/会话/通道/cron/凭证/知识库（均有 `user_id` 列 + `assert_agent_owner` 归属校验）；**IM 侧例外**：外部 IM 会话一律归属 agent owner，IM 成员之间不隔离（message_keys.py:79-105 自认）。
- **专家体系**：专家 = 磁盘模板（library/<id>/manifest.json + 种子文件，内置 18 个，含 cvm-ai-doctor 这类云诊断向模板），创建时整目录种子进 agent 工作区；**市场/共享池是复制语义**——发布 = 快照导出（排除 memory/凭证/会话），安装 = 拷贝种子新 agent，无引用无回写。16 种 MBTI 是纯数据 `MBTIProfile`（persona/mbti_profiles.py），渲染成 SOUL.md 并直接覆盖 system_prompt。
- **工作区后端**：主仓只做规格解析与探测（backend/adapter.py 映射 cos/oss/s3/filesystem/postgres/docker/opensandbox 九种），真实 I/O 在 harness 的 `BackendWorkspace`；Docker 沙箱按 agent/user/fixed 三种 scope 隔离。主仓明令不得按后端类型分支（AGENTS.md:209）。
- **cron**：APScheduler 单例 + 三种触发语法（cron/interval/date）；「自然语言配 cron」不是解析 NL，而是给 agent 注入 6 个 cron CRUD 工具、描述里带 few-shot，让 LLM 自行抽参（cron/tools.py:97-264）；agent 型任务结果投回**原会话渠道**。
- **知识 RAG：朴素**——固定 800/120 字符切块、ONNX 本地或 OpenAI 兼容远程嵌入、**每知识库一个 SQLite sidecar，全表扫描手写余弦**（knowledge/index.py:100-134），无 ANN 无重排；共享 = 布尔 shared 标志（早期成员表在 schema 重建时被 DROP）。
- **插件**：`plugins/` 目录只是 6 个示例位；真内置市场在 `infra/agents/plugins/bundled/` 共 26 个全 `kind: tool`（weather/hot-topics/tetris…）；形态 = plugin.yaml + main.py `setup(ctx)` 注册工具 + 可选 ui 卡片；per-agent 工具开关 + denylist 热同步。第三方插件 CLI 安装支持本地目录与 http ZIP。
- **API 面**：49 个路由组全覆盖；主聊天 WS、HITL 恢复 SSE、轨迹回放 EventSource、TTS chunked 流、internal MCP（把自家连接器以 MCP server 形态暴露）。

### 2.2 octop-harness——LangGraph/deepagents 之上的「20 中间件生产化外壳」

- **本质**：自身不实现 agent 循环，`deepagents.create_deep_agent()` 编译 LangGraph 图（agent.py:1721），39,184 行 src 的价值全在中间件链与工程化。中间件装配顺序：Bootstrap → ModelRouter → ModelSettings → SessionHeader → SkillFilter → ToolGuard → FilesystemGuard → MCPTool → ModelRetry → PII → MediaOffload → CheckpointTs → Memory → 用户中间件 → Peer → ConversationMode → ToolsFilter → ToolSearch → TaskToolLast → ContextUsage（agent.py:1409-1544）。
- **模型路由**：openai 兼容 / anthropic / bedrock 三协议 + 39 家 preset（国产覆盖密集：lkeap/DeepSeek/Kimi/智谱/DashScope/火山 Ark/SiliconFlow/MiniMax）；支持每 agent 独立供应商集合；路由优先级 = 请求级 > 钩子 > 多模态自动切换 > 默认。**只重试同一模型 2 次，无跨供应商 failover**——扁鹊的 failover 装饰器反而领先。国产兼容硬功夫成体系：`reasoning_content` 双向回传子类（否则 DeepSeek 思考模型下轮 400，factory.py:14-25）、text-only 模型剥 image 块、`max_input_tokens` 注入 profile 让 SummarizationMiddleware（85% 阈值）对国产模型生效。
- **工具与安全**：内置 web_fetch（SSRF 私网/环回/云 metadata 全查）、web search 五家、generate_image/video、ask_user_question；execute 走后端——Linux 非宿主根自动换 bwrap 沙箱、Docker 沙箱带超时与输出截断。**Shell guard = 20 条 YAML 正则直接匹配 command 字符串**（rule_guardian.py:160-209），无 argv 解析无白名单，`echo cm0gLXJm|base64 -d|sh` 即可绕过；block 模式只是把错误文本还给模型让它换姿势。文件系统守卫用 wcmatch glob 匹配逻辑路径+realpath，默认敏感路径 /etc /ssh .env。
- **HITL 审批**：默认关，默认审批工具 bash/execute/write_file/edit_file/delete；LangChain HumanInTheLoopMiddleware + LangGraph interrupt，`resume_hitl(thread_id, decisions)` 用 `Command(resume=...)` 续跑同一图。**亮点：为 FS 类 HITL 工具生成 `when` 谓词——路径已被 deny 规则拦截的不再弹审批卡**（security/models.py:257-293），避免「批了又失败」；bootstrap 未完成期整体禁 HITL 防 onboarding 被卡。ask_user_question 是独立于审批的协作通道。
- **PII 脱敏**：PIIMiddleware 默认开、mask 策略、input/output/tool_results 三面全覆盖，但 detector **只识别 API key 形态**（sk-/AKIA/AIza/hf_），手机号证件号是「future detectors」。
- **技能**：SKILL.md + frontmatter，渐进披露（deepagents skills 中间件只放名称+描述，正文按需读文件）；builtin 24 个（en/zh 双语）+ workspace + 额外目录三层覆盖；禁用技能时连文件工具参数里的 `skills/<slug>` 路径都拦（skill_filter.py:25-116）。自进化 = install-skill/skill-creator 提示词级能力，无自动提炼管线。
- **checkpoint**：LangGraph 官方 saver；**octop-memory 的 Memory 实例直接兼任 BaseCheckpointSaver**（记忆与检查点同库），进程级 Memory 复用仓 + 延迟 close 解决「热重建 agent 时在途回合写 checkpoint 炸 PoolClosed」（memory/store.py、agent.py:940-976）。
- **委派双轨**：subagent（task 工具，进程内嵌套图，编译期剥 MCP/藏 ask_user）与 peer agent（`agent_list`/`ask_agent` 工具 + inbox 内存队列：每 callee 串行、跨 callee 并行、全局并发 8）；@提及才注入专家名单保 prompt 前缀缓存（peer.py:36-41）。**inbox 与 HITL pending 均纯进程内存**，重启丢在途委派与审批卡。
- **MCP**：仅 client（langchain-mcp-adapters），逐 server 独立加载一个挂不拖累其他，默认隐藏请求级开启；无 MCP server 端——对外暴露的是 **ACP server**。

### 2.3 octop-memory——L0→L4 证据链分层记忆（本仓库家族工程质量最高的包）

- **分层**（全部在 db 内）：L0 RawEvent 原始对话（append-only，FTS 索引）→ L1 Candidate（LLM 抽取，**必须带 ≤200 字 verbatim_quote 溯源**，anti-dilution：importance=high 时断言须逐字等于原话）→ L2 AtomCard 规范事实卡（append-only，更新 = 新卡 + 旧卡 superseded_by）→ L2.5 Episode/Digest 日记层（第一人称+情绪+强度，日/周/月摘要）→ L3 Entity（窄锚点）+ EntityPage（LLM 生成的长文 markdown 摘要）→ L4 Journal 决策审计（不参与召回）。组织树 leaf 不存正文，靠 atom_id 投影，无第二份拷贝。
- **写入管线**：每轮 agent_end hook 先 capture（L0 批量写）再 extract（同轮完成 L0→L3 晋升，**用户说「记住这个」下一轮就可召回**）；过滤链完整——角色白名单 → 剥 `<think>` 块（含流式截断三形态）→ **反回声**（含 `## Memory Recall` 注入标记的事件丢弃，防自己的注入再进记忆）→ 显式记忆意图正则（中英日「请记住/remember this」短消息也收）→ 密钥脱敏。晋升 5-check 是**纯规则 demotion-only**（默认全成 atom；low+low 丢弃、重复合并、矛盾进 needs_review），灰区才花每候选至多 1 次 LLM。
- **检索**：SQLite FTS5 + **自研中文逐字切分**（每汉字独立 token，索引/查询双侧，版本号触发旧库重建）；查询解析成 token 逐个 OR 再合并（注释点名旧 phrase 模式对自然语言查询 "effectively useless"）；**向量检索代码在但 README 明示「仅 fake/mock 测试过、默认不启用」**。11 阶段召回管线：cache → parse（实体/时间/共指，靠 thread 活跃实体栈解「那个项目」）→ 多源 gather（带超时钳制预算）→ **5 因子重排**（bm25 0.40/importance 0.20/confidence 0.15/recency 30 天半衰 0.15/layer_prior 0.10）→ 多样化 → Jaccard 近重抑制 → **1500 token 分桶预算**（atom/raw 70%、quote 20%、headline 10%）。注入双轨：system prompt 自动注入 + `memory_search`/`memory_get` 按需工具（虚拟路径 `atom/<id>.md`）。
- **生命周期**：GC 分级 30/90/180/14 天（决策 journal 永不过期）；consolidation 语义去重（Jaccard 预筛 → LLM 确认 → union-find 聚类 → supersede）；**用户手动编辑口子全**——replace_atom 人工更正只追加 successor、EntityPage 重生成必须原样保留 `## My Notes` 用户手写区，LLM 丢笔记则拒绝新版本。
- **诚实度**：README 主动声明向量未正式支持；KNOWN_RISKS.md 自曝 **PG 后端 GC/lifecycle 未实现、PG 测试无 CI service 时静默 skip**——「SQLite 全功能、PG 半成品」是代码与文档一致的如实状态。
- **测试**：81 文件 / 22,814 行 / 1261 个 test 函数，含 backend parity、FTS CJK、架构边界（pipeline/storage 禁依赖 adapters）测试。

### 2.4 octop-gateway——出站连接型 IM 通道（免公网回调工程）

- **10 通道全家出站连接**：飞书（lark-oapi WS）、钉钉（Stream SDK）、QQ 官方（Gateway WS）、企微（aibot WS，明确注明非 HTTP 回调）、微信 iLink（HTTP 长轮询 35s）、腾讯元宝（二进制 WS + COS）、华为小艺（A2A 主备双 WS）、Telegram（长轮询）、Discord（Gateway WS）、MQTT。**没有 Slack、没有微信公众号**。唯一 HTTP 回调是飞书预留字段未实装——从根上消灭了公网端点/HTTPS 证书/平台验签三类运维负担。
- **入站归一**：统一 `InboundMessage`（channel_id/tenant_id/subject/content parts/group_context）；媒体三字节源优先级 data > local_path > url；@提及各适配器写 `metadata.bot_mentioned`；每通道 LRU 去重（规范第 8 条强制）；**同 session 队列非阻塞抽干合并（上限 20 条）+ `channel_id:session_key` 串行锁**——同人连发自动合并成一轮。
- **出站投递**：`reply_*`/`push_*` 公开入口每条消息恰好扣一个限流槽，内部 `_send_*` 禁调公开入口（铁律入 AGENTS.md）；**流式三档降级**：默认缓冲合并（COMPLETED 一次发，FLUSH 把 thinking 与正文拆两条）→ 企微原生 `reply_stream` 逐帧更新同一条消息（首 token 超时先发占位泡）→ QQ C2C replace-stream（150ms 节流 + **stable_markdown_prefix 只替换到完整 Markdown 块边界**防表格被拼接毁掉）；长文本分片（Telegram 4096/小艺 4000）；媒体上传失败降级 `[Attachment: url]` 文本标记禁止静默丢。
- **会话绑定**：`tenant_id == agent ULID` 路由；`session_key = agent:channel_type:subject:chat_type` 唯一绑 thread；**「谁能跟哪个专家聊」没有 ACL——拿到 bot 入口即等于 owner 身份**。群聊策略引擎把 visibility（看得到什么）与 activation（是否回应）分离，未被 @ 的群消息进有限缓冲（10 条/300s）当下轮背景，能力不匹配强制降级并打 `capability_degraded`。
- **可靠性**：飞书 WS 看门狗线程（30s 探测、180s/3600s 判死硬重启）、QQ 指数退避 1s→60s、元宝 probe 只验签不建连防踢在线通道、回复超时 0.8×deadline 先发「思考中」占位语。
- **分工边界清晰**：gateway 包只管传输与协议零持久化；主仓管业务路由/会话持久化/HITL/cron——且 dashboard WS 与 CLI 也是 BaseChannel 虚拟通道，复用同一条入站流水线（架构上最漂亮的一点）。

### 2.5 控制台 / 文档 / ACP / 桌面端

- **控制台**：17.8 万行 TS/TSX、1145 文件，49 路由页；**无 zustand/redux**——React Context + 2885 行自研模块级 chatStore（useSyncExternalStore 订阅，流活在 React 之外）；WS 单行 JSON 帧 + HITL SSE-fetch + EventSource 回放三流并存；react-virtuoso 虚拟列表 + firstItemIndex prepend 翻页保滚动；断流 8 次内自动 re-subscribe 且只聚焦 tab 才重连（防后台风暴）；双语 i18n 各 6100 行（服务端动态 hydrate 工具/技能标签进 bundle）。
- **AgentTeams**：团队不是平行实体，是 `agents.kind=team` 的主持人专家；真群聊——成员气泡直接上时间线、用户消息一律先到主持人、成员结束回叫主持人总结判收工、一轮可并行 dispatch 多人；主持人不挂 cron/knowledge/MCP/插件，工具只剩 agent_list + 异步 ask_agent；Beta 边界自认：无团队分享/嵌套团队/共享工作区，**inbox 重启丢在途派工**，停止不取消已排队成员任务。
- **ACP 双向**：入站 `octop acp --agent main` 起 stdio JSON-RPC server（harness 包实现）供 Zed/OpenCode 使用；出站 acp_runner 工具六动作内置 7 个 runner（opencode/codebuddy/claude_code/codex/kimi_code/cursor_cli/pi），外部 agent 的权限请求以 `[permission_required]` 回到聊天流。另有 Octop↔Octop 实例桥（Bridge WS + HTTP 隧道 + turn 流多路复用）。
- **桌面端**：Wails v3（Go 壳 + WebView）拉起子进程 + 托盘 + 开机自启 + 防休眠；portable zip 用 python-build-standalone 免装 Python；FnOS 双包（Docker 版 8KB 拉镜像 / Native 版 560MB 自带运行时），密码「双保险」送达。
- **文档**：18 个 md 共 3962 行，architecture.md/api.md（每路由标注鉴权级别）/cli.md/configuration.md 是真工程文档；ADR 仅 2 条但质量好（单进程无外部队列 / SQLite|PG 双后端）；octop-introduction.html 与 user-guide.html 是营销/帮助页。

## 3. 叙事 vs 代码差距（诚实清单）

1. README 宣称的 "HarnessProcessor" 类名不存在，实际是 `GlobalProcessor`——命名漂移，功能属实。
2. 「内置插件随安装注入」降级为 **upgrade-only**：seed.py:59-99 只在目标已存在时升级，新内置插件须手动从市场装（docstring 自己写明 "New plugins are **not** auto-copied"）。
3. 专家/技能「共享池」是快照复制而非引用，装完即分叉，无版本跟踪无回写。
4. IM 多用户无独立身份：外部 IM 会话一律归属 agent owner，隔离叙事只在 dashboard/CLI/API 面成立。
5. 知识 RAG 是 SQLite sidecar + 全表扫描余弦，PG 控制面下向量索引仍是本地文件；**扁鹊的 Milvus 方案在存储层领先**。
6. shell guard 纯正则可平凡绕过；PII 只盖密钥类；无跨供应商 failover。
7. HITL pending（30 分钟 TTL）与 inbox 委派队列纯进程内存，重启失联——与「可重启恢复的单进程」叙事有缺口。
8. `--workers N>1` 非 TLS 模式无 guard，多 worker 会重复调度（APScheduler/注册表均为进程内单例）。
9. AGENTS.md 自身 schema 版本断言过期（写 v==7 实为 19）——文档滞后与扁鹊同病。

## 4. 与扁鹊逐项对照（调研时点结论）

| 维度 | Octop | 扁鹊（现时点） | 结论 |
|---|---|---|---|
| 编排内核 | LangGraph + deepagents + 20 中间件 | eino/agentkit 自研 Runner | 异构同层；其中间件分层与国产模型兼容补丁值得评估 |
| 多用户/权限 | 角色模板 + 25 权限 key 目录 + 邀请码带角色 + JWT 滑动续期 | 已有登录/隔离/匿名限额/邀请码（批次三十九+安全五十四+权限面三态收口） | **大体持平**；角色模板化与权限目录形态可参考 |
| IM 通道 | 10 通道出站连接型 + 群聊策略引擎 + 流式三档 | 仅出站 webhook 通知机器人 | **Octop 全面领先**，入站立项时选型结论现成 |
| 记忆 | L0→L4 证据链 + FTS CJK + 反回声 + token 预算 | K1 飞轮只归档原始报告，无跨会话记忆 | **Octop 全面领先**，且设计可移植性高（规则优先、SQLite 单机即可起步） |
| 知识 RAG | SQLite sidecar + 手写余弦 | Milvus 向量库（刚上线） | **扁鹊领先**（存储层）；其引用回填/预算控制可抄 |
| 技能治理 | frontmatter + 渐进披露 + 禁用连路径都拦 | SkillRef 契约 + pack 清单 + lint/semver + 血缘 | **扁鹊领先一个世代**；「禁用技能拦文件工具路径」小技巧可抄 |
| 插件 | 26 bundled 全 kind:tool + CLI 安装 + denylist 热同步 | 插件容器 + 诊断码协议 + api_version 门 + MCP definition 治理 | **扁鹊治理领先**；其「per-agent 工具开关 + denylist 热同步」交互面可参考 |
| 审批/HITL | LangGraph interrupt + 审批卡三档放行 + deny-已拦不弹卡 + when 谓词 | 决策树 + 四模式权限门 + DecideSystem 代批 + 审批分离 | 各有侧重；**三档放行与 when 谓词是扁鹊缺的体验细节** |
| 模型面 | 39 preset + reasoning_content 回传等国产补丁；无 failover | failover 装饰器 + 熔断 + 多档案角色分配 | **扁鹊在 failover 领先**；其国产兼容补丁清单可对照自查 |
| 自动化 | cron + NL 经工具面配置 + 投回原渠道；结果不落 IM 兜底 | 链式续约 + 扫描兜底 + 锚点防双跑 | **扁鹊可靠性领先**；「自然语言配 cron 用工具面而非解析」思路一致 |
| 委派/团队 | subagent + peer inbox（内存）+ AgentTeams 真群聊 | 诊断链 DAG + 方案 B 出域改派 + 合议层 | 各成体系；扁鹊链是运维向 DAG，Octop 是对话向群聊 |
| 控制台 | 17.8 万行、ContextWindowRing、HITL 卡、消息排队、虚拟列表 | 12 万行级、时间线/树形折叠/打字机/⌘K | 各有亮点；**可抄清单见 §5** |
| 部署 | 一键脚本 + Docker + Wails 桌面 + NAS 包 + portable | Docker 双 Dockerfile + compose + 脚本化部署 215 | 各按受众；其 install.sh 的 uv 免 Python 思路可留意 |
| 测试工程 | 约 13 万行测试 + mypy strict + i18n 一致性测试 | e2e 546 断言 + vitest 211 + architecture-check | Octop 单元层密度显著更高，扁鹊 e2e 断言面更宽 |

## 5. 可借鉴清单（按优先级，均待拍板）

**P1（直接补齐扁鹊挂账/短板）**

1. **IM 入站选型即答案**（挂账项）：照 gateway 简报 §2.4 抄「出站连接型」选型——飞书 WS/钉钉 Stream/企微 aibot WS/微信 iLink 长轮询四通道全免公网回调；绑定模型 `expert_id:channel:subject:chat_type` + 会话串行锁 + 连发合并；流式先做缓冲合并档。
2. **K1 飞轮升级为分层记忆**：报告归档当 L0（append-only + 溯源），加 Candidate→AtomCard 规范层（纯规则 5-check 先落地，不依赖 LLM）；防自回声、CJK FTS 切分、1500 token 分桶预算三个工程件有带测试的参考实现。用户画像套 EntityPage 形态（可再生成摘要 + `## My Notes` 保护区）。
3. **HITL 体验两件**：审批三档放行（每次问 / 本会话放行该工具 / 全放行，对应 HitlApprovalCard.tsx:96-155 与 HitlPolicyPicker）；「路径已被 deny 拦的不再弹审批」的 when 谓词语义。
4. **控制台可抄五件**：上下文窗口七段环形图（ContextWindowRing.tsx，扁鹊有 token 账本无可视化）；流式中消息排队取回（ChatQueuedMessages）；禁用技能/工具时连参数里的路径引用都拦；断流 8 次聚焦节流恢复（wsResumeGate）；虚拟列表 prepend 翻页保滚动。

**P2（评估后立项）**

5. **ACP 入站**：`bianque acp --expert xxx` stdio server 形态把专家暴露给 IDE/终端 AI——与扁鹊的 MCP 出向互补，工程量可控（harness 的 acp/server.py 是现成参照）。
6. **角色模板化**：把扁鹊的 admin/user 收敛为可配置角色模板 + 权限目录（对齐 Octop 的 PERMISSIONS 形态），邀请码带默认角色。
7. **cron 工具面化**：扁鹊自动化已有 CLI/控制台入口，可参照把 cron CRUD 做成专家工具（描述内嵌 few-shot）让诊断中顺口建定时任务。

**P3（反面教训，防患）**

8. 引擎热重建时的在途 checkpoint/连接池竞争（Octop 用进程级复用仓 + 延迟 close 解）——扁鹊 reload 热替换路径可对照自查。
9. IM 侧无独立用户身份的合规边界要在立项时明示；多 worker 无 guard 的坑在扁鹊的 compose 部署形态同样存在（单副本纪律已有）。
10. 大厂文档也会滞后（HarnessProcessor 名、schema 版本、seed 行为三处漂移）——扁鹊 AGENTS.md 纪律「以代码为准」持续有效。

## 6. 调研产物与现场

- 克隆现场：`~/my_project/_research/`（Octop 主仓 + octop-harness/gateway/memory 四目录，留存备查）；主仓 74MB。
- 五路勘探子代理简报全文已并入本文各节；关键 file:line 均可回溯。
- 关联文档：docs/OPENOCTA_RESEARCH.md（同赛道上一轮调研，OpenOcta 与 Octop 恰好都押 LangGraph/deepagents 与 eino 两大生态各一）。
