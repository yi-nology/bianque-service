# bianque 待办清单

> 本文只保留**未完成**事项。已完成批次见 [`CHANGELOG.md`](CHANGELOG.md)。
> 架构全库走读（分层/调用链/不变式/张力点）：[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md)。
> 红线（不回退即通过）：执行单点边、token 一次性、超时 deny by default、巡检/注入零执行、L4 双确认。

## 门禁速查

```bash
make check          # gofmt + vet + race + cover-gate
make e2e            # A 用例一键验收（mock）；必设 BQ_E2E_PORT=89xx 隔离端口
BQ_E2E_PORT=8950 make e2e
make build-console
make release-standalone
BQ_PG_DSN=postgres://... go test ./internal/repo ./internal/cluster -count=1  # PG 方言 + lease
```

## 开放项（按优先级，2026-10-30 批次四百六十后刷新）

### P0 · 生产闭环（对外前必收）

| 项 | 现状 | 验收 |
|---|---|---|
| 真机交付验收记录 | ⏳ **2026-10-30 批次四百六十一推进**：容器化 Linux 跑法已就位（`scripts/e2e-linux-container.sh`，linux/arm64 容器内跑全量 e2e + RSS 探针），并在容器里**实跑出了 A1/A12/A16 记录与 RSS 数字**（台账 §8.105）。**残余**：容器 ≠ 客户**裸机** Linux（无容器封装、真实 systemd、真实网络），裸机面仍未验 | 目标裸机跑一遍 e2e 并贴记录（systemd + DEPLOY.md 已备） |
| ~~四工具实弹绑定~~ | ✅ **2026-10-11 定案（批309）**：诉求分化吸收——变更安全面已被受审变更通道（run_approved_command+编目分级+审批+凭据）以更强形态承接，绑定给专家面=受审通道外开第二执行出口触「执行单点边」红线不做；结构化管理操作面价值真实但依赖计划步骤结构化（现 steps=字符串序列路由无从谈起）。残余=计划结构化立项时一并评估（定案档 docs/decisions/2026-10-11-four-tools-binding-verdict.md） | 触发条件见左 |
| 双副本审批**进程级**实弹 | ✅ 2026-09-16 完成（docker PG+Redis 双副本：x7 编排建单→y7 跨副本决策→x7 核销→真执行全 succeeded） | 闭环；真实部署复跑一次即可 |
| 真实 IM 联调 | 卡片形状已验（本地接收器实收企微 markdown 卡+console 深链）；缺真实企微/钉钉/飞书收卡。2026-09-19 增手工会话终态报告卡（`notify.session_reports` 缺省开，failed/succeeded/needs_review 推、cancelled 静默，单测钉住） | 各渠道一次真实收卡（含终态报告卡） |
| 诊断质量金标准评测 | ✅ **r2 基线已归档（2026-09-24**，`scripts/eval-golden/score.md` + `out/baseline-20260924/`）**：终态 19/20 succeeded、路由 38/40（95%）**（mimo-v2.5-pro 真实 LLM；意图驱动创建+SlotProbe 落地后首轮全量）。唯一失败=docker-restart 执行超时（非路由错）；改进线 cert-expiry 已补安全域证书词面（32d5106）待下轮验证。历史：r1 100/120、丢输入 P1 已修关账（2026-09-19） | 后续轮次对照 r2 基线回归（关注 cert-expiry 转绿） |
| ~~宽故障词劫持 oo 员工直派~~ | ✅ **2026-09-19 撤销误判关账**：复核词表，「排查」根本不在故障词表（fault-diagnosis 词=故障/告警/排障/oom/异常…）；r1 的 4 条「未命中」实为——mem-oom/zabbix-trigger 命中 P1 词（oom/告警）、nginx-502/systemd-crash 由 LLM 语义判故障（探活失败/反复 restart），每条都进了语义合理链路。**拍板：报障语境进故障链是平台主设计**（多专家+合议为主路径，员工=域咨询兜底；LLM 语义面已自然消歧——es-yellow/kafka-lag 无强故障词即直派员工）；cases.tsv hint 与 grade.py EXPECT 已按此校准 | 后续轮次按校准口径回归；若产品要「员工接告警」再立项（需翻多专家主路径设计） |

### P1 · 架构与工程（2026-09-19 批次二十五后全部收账）

| 项 | 现状 | 备注 |
|---|---|---|
| ~~bianque-tools 版本化发布~~ | ✅ **由 monorepo 合并取代（关账）**：tools 整树并入主仓 `tools/`（同模块，无 replace/第二仓），fresh clone 即完整可构建；`make tools-dist` 构建工具面，`tools-test` 随主门禁；对拍基线真相源子集随仓（tools/aiops-tools）。原 lacus/bianque-tools 仓保留作历史存档（37 文件未提交改动已吸收进 tools/，勿再在旧仓演进） | 后续若需独立发布再从 tools/ 拆分 |
| ~~身份守卫/OTel 实弹收尾~~ | ✅ **2026-09-19 关账**：守卫违规负路径全链触发已钉（identity_chain_test.go——真技能库+真 use_skill+真 gate+真 agentrun ReAct，name_mismatch/checksum_mismatch/正路径三用例）；OTLP 导出已验（otelcol 22 spans，2026-09-15），接后端长期观测归生产运维（随部署） | 无 |
| ~~k8sgpt sidecar 常驻化~~ | ✅ **2026-09-19 关账**：deploy/launchd/aiops.k8sgpt.mcp.plist（plutil 校验过）+ deploy/systemd/k8sgpt-mcp.service 入仓，指引见 docs/examples/k8s-pack/README.md §1 | 多实例换端口（serve 基座必绑 api/metrics 端口） |
| ~~scriptvalidate 绕过面~~ | ✅ **定性收账（风险接受）**：正则黑名单可被旗标换序/引号/变量间接绕过——主防线在 tools terminalx server 端 safety gate（分级+确认令牌，已实弹），scriptvalidate 为第二层纵深；白名单化改造成本高、收益边际，威胁模型在此记录 | 若未来开放脚本执行面给不可信输入再立项白名单化 |
| ~~SSE 跨副本 1s 延迟窗~~ | ✅ **维持暂接受（定性关账）**：进程内总线只覆盖本副本，跨副本靠 PG 轮询补——审批等待无感；实时观感有损仅存在于多副本形态。真实多副本部署出现观感投诉再做 NATS 事件转发 | 触发条件：多副本生产部署+实时性投诉 |
| ~~知识检索 API + 控制台知识页~~ | ✅ **2026-09-19 实施（K2 关账）**：GET /api/v1/knowledge/search（idl/knowledge.thrift 域，rag.Local 同源）+ 控制台「知识」页（检索/命中列表/未启用降级）+ e2e K2 用例（飞轮归档→Rescan→探针命中） | 无 |
| ~~Milvus 可插拔~~ | ✅ 维持暂缓（定性关账）：rag.KnowledgeService 接口已预留 MilvusStore 形态；案例量 >500 或语义检索需求出现再启 | 触发条件见左 |

### P2 · 平台扩展（2026-09-19 批次二十五后全部收账/定性）

| 项 | 现状 | 备注 |
|---|---|---|
| ~~P6 专家按需落地（14 域）~~ | ✅ 维持按需（定性关账）：路由表+注册流程就绪（docs/ROUTING_DESIGN.md 三步），无真实场景不做空内容——专家质量优先于数量（r1 教训：26 员工无工具面=空壳） | 触发条件：真实场景出现对应域诉求 |
| ~~真双进程跨副本 running 恢复实弹~~ | ✅ **2026-09-19 实测关账**：恢复阈值配置化（cluster.recover_stall/recover_dead_owner，0=缺省 10m/30m）；双进程杀主实测（docker PG+Redis，阈值 45s）：owner=kill-a 的 running 会话在 kill -9 后由 kill-b 于 26s 内收敛 failed，恢复路径留痕 | 实测配置即时清理，复跑步骤在本条目 |
| ~~HandleTask 阻塞模型演进~~ | ✅ 维持现状（定性关账）：每会话 goroutine + AwaitDecision 阻塞，千级并发内无压力证据；「状态机暂停+事件驱动续跑」等规模信号再立项 | 触发条件：单副本在管会话千级/内存 RSS 告警 |
| ~~双副本并发首启 migrate 竞态~~ | ✅ **2026-09-19 修复**：repo.Migrate 首败短退避（800ms，尊重 ctx 取消）重试一次——AutoMigrate 幂等，重试即落在对端已建好的表上；重试仍失败按真实错误启动失败不吞。重试语义四用例钉住（repo/migrate_retry_test.go：首败重试成/重试仍败返真实错误/退避中取消/首成零重试）；lease 表本就 IF NOT EXISTS 不动 | PG 并发实弹复验随部署侧双副本首启带上（触发有概率性，语义已由单测钉住） |

### 新增挂账（2026-09-24 刷新，批次五十三~五十五/调度/评测）

| 项 | 现状 | 备注 |
|---|---|---|
| Supervisor-lite 灰度转正 | 已实施，conf `scheduler.supervisor_enabled` 门控**缺省关**；待灰度观察低置信派发复审的误拦率后再定缺省开 | 专家调度设计（已归档 git 历史） |
| A2A 流式/推送 | 出向适配器仅非流式最小闭环（card + message/send）；流式与推送通道按真实需求出现再立 | 设计文档远期段 |
| curation skillIds 精细化 + os-basics 扩域 | e524dd5 两档兜底已缓解映射缺口；精细级 curation 与 os-basics 扩域量大另批 | 批次五十三挂账 |
| 金标准 cert-expiry 改进线 | 安全域证书词面已补（32d5106），待下轮 eval 验证转绿 | 对照 r2 基线（19/20、路由 38/40）；与 golden 打分复跑同轮 |

### 新增挂账（2026-10-07 刷新，批次一百四十四~一百九十九/路线图 R 系列）

> 路线图码面（docs/AGENT_OSS_GAP_ROADMAP_20261006.md 实施状态表）已全清或注记在案；
> 本节收各批遗下的**数据动作/实弹验收**类挂账——多数压在「215 下一次发版」一件事上。

| 项 | 现状 | 备注 |
|---|---|---|
| ~~215 发版欠账~~ | ✅ **2026-10-30 批次四百六十~四百六十二已清偿**：经跳板 `root@100.64.0.6` 连续发版三次（460 浮动能力栏+轨迹抽屉+keep-alive 修复 / 461 每 tab 宽度+浮窗态 / 462 OTel metrics 停发开关+分包双向环修复），现役 `072bfa69`（容器 healthy，版本核对一致）。发版纪律见台账 §8.103（**先提交、再从干净 worktree 发版**；ssh 参数走 env 不改脚本——改脚本会污染版本戳致 `-dirty` 被闸拦下） | 闭环 |
| R10 hybrid 检索质量对拍 | **批315 数据面交付**：mode 三路开关落地+215 真 Milvus+TEI 对拍（8 问句×3 路）——向量∩hybrid Top3 重合 **10/24（42%）**/词料∩hybrid 10/24，RRF 融合实质改写结果序 | 余=hit@k 真值质量（bq-ragbench 带标注语料）；TEI reranker 部署挂运维 |
| R8 OAuth2 真 IdP 实弹 | **批317 主体完成**：断点实锤+修复（cred 回调豁免缺口=真 IdP 流最后一步 401 断流根因）+215 实证 200/state 校验语义+GitLab 真 IdP 端点三面验证（authorize/token/API） | 残余两步需 IdP 凭据：GitLab 注册 OAuth 应用（PAT）+consent 会话 |
| R1 memory_search 命中质量 | 代码落地（一百九十五）；min_sim 0.45 保守起步 | 215 真 TEI 下观测，生产回灌校准 |
| R6 Langfuse 对接验证 | OTLP http 通道就绪（一百八十八），只验到惰性不炸 | 需真实 Langfuse 实例；runbook docs/OBSERVABILITY_EXIT_20261006.md |
| R4/B2 勘探质量实弹 | dispatch_explore 沙盘实弹过（一百九十二） | 真 LLM 下 generalist 实际调用的多路勘探质量；二期 spawn 通用化排队 |
| R3 路由校准数据动作 | 双校准码面全备（可配阈值+bq-routecheck+golden 门禁）+收割管道通（一百九十四） | 等 golden 案例量：收割→人工确认→导入 |
| R5 二步 链级回边 | 第一步跟进率卡已落（一百八十九） | 等 needs_followup 率数据积累；chain_eval.go WIP 清 |
| R12 PG 认领排序实弹 | sqlite 路径实测过（一百九十三）；PG 路径同模板未实弹 | 随 215 发版（PG 方言） |
| R13 注入词表回灌 | **批316 通道交付**：样采留痕（构式序号+片段→WARN 评审面）+对抗语料覆盖测试（回灌回归门）+高置信回灌七构式（词表 7→14） | 首批真实命中样本待生产流量/订阅续费（215 现零命中），通道已就绪 |
| R7 余项 | A/B1/C+dispatch_explore 已落 | 余=B2 通用顾问+nl-draft 草稿交接（双轨方案序） |
| R11 成本路由 | 审计结：前缀序已缓存友好+cached 指标就绪（一百八十八） | 成本感知路由需拍板（质量/成本权衡） |
| golden 打分复跑 | **定性升级（批314）**：非 key 401——token-plan **订阅到期**（AccessDenied.Unpurchased 双模型同拒、215 真实调用停在 10-10）；复跑管道已验证（23 例全跑+评分链），Milvus 起服挂死 bug 已修 | **行动项在用户**：阿里云 MaaS 续订后 `go run ./cmd/evalgolden` 一条命令出基线 |

### 已明确不做/暂缓（避免重复评估）

- 收尾竞态守卫下沉 agentkit：单一实现不满足复制判据（批次十七复评，继续暂缓）。
- 诊断码协议下沉 agentkit：**复判据定案=维持不下沉**（批三百零八，2026-10-11）——
  协议唯一实现唯一消费链（internal/agents/loadoutcome.go→service/engine 单仓），
  agentkit pack/skill/mcp 侧零结构化诊断面（裸 error），无复制可归一；重启条件=agentkit
  出现独立打包装载面且需结构化加载诊断。定案档 docs/decisions/2026-10-11-
  diagnostic-code-sink-verdict.md。
- MCP HTTP 化：`mcpclient.BuildServerConfig` 已支持 url + headers（$ENV 展开），项已闭。
- FR-12 推送带根因 / 总线丢弃计数接 metrics / 通知兜底（outcome + identity 双向）：
  批次十八/十九已修。
- A5/A7 立项：批次十九已实施（含真实模式实弹），见 CHANGELOG。

### 挂账（2026-10-11，deepseek-harness 对标·方案B）

> 挂账清偿轮（2026-10-11 批301~305，用户令「全部挂账做完」）：控制台 spill 取回面+
> 轮次括号显形+按龄清理（批 301）/压力计按模型分档窗口（批 302，决策档拆除条件落地）/
> PTC P1 试点（批 305，用户令=R 排期触发器点火）三件已清偿。

- **PTC P2 余项**（批 305 转入）：变更类工具进程序（逐笔审批闸语义验证：程序内审批
  挂起时 VM 取舍=倾向终止+已执行步骤留痕）；golden「多指标归并」同题对拍（PTC vs
  逐调 llm_usage token 账——eval case 随 golden 复跑轮补，真 LLM 面）；
  script_validate 联动（程序静态检查复用 validate.py 面）；控制台程序卡（P3）。

### 挂账（2026-10-11 追加，dsh 差距审计余项）

> 已清偿五件：前端「加载更早」补拉（批 293 追一 e193b27）/web 性能基准+ParseReport/
> ValidateStructured fuzz（批 298 2ffded6）/快捷键统一注册中心（批 299 212ab72+追一
> 5c92c0a）/会话标题自动生成（批 297 c50c06f）/fuzz 并发压测余项（批 303 6370f66：
> schema fuzz 扩种+SSE 限额并发压测+schemaCache 并发）。

- **agentkit 内部 LLM 调用级重试留痕**（attempt_retried 只覆盖协议级重试）：实现在
  agentkit 侧，随 agentkit 版本节奏（跨仓，本仓不可做）。

### 挂账（2026-10-30，批次四百六十一新增）

- ⭐ **215 的网络路径单点**：215（10.44.129.215）只能经 tailnet **子网路由器**
  `bridge-work`（100.64.0.6）到达 ⇒ 该节点 offline 时 **215 完全不可达**
  （2026-10-30 实测：`Connection timed out during banner exchange`；跳板本身
  `Operation timed out`；`tailscale status` 显示 `bridge-work … offline, last seen 2h ago`）。
  ⇒ **单点**：一个离线节点断掉整条 215 通路（发版/排障都做不了）。
  处置方向（待用户定）：① 把 215 的可达性做**双路径**（第二个子网路由器宣告 10.44 段）；
  ② 或给 215 一个 tailnet 内网地址（不走 10.44 段）；③ 至少加**路径健康探针**
  （发版前先探跳板，断了就别等 40s 超时才发现）。
  ⚠️ 注意：主机上 215 **本身在跑**（容器 healthy）——断的是**我的通路**，不是 215。

### 挂账（2026-11-25，批681 定时任务优化）

- **编辑页机械拆分延后**：`AutomationScheduleBuilder` / `useAutomationDraft` 从
  `AutomationEditView`（现约 1180 行）抽出——批681 只提取了 `AutomationRunHistory`
  （编辑页/Drawer 共用）；builder 拆分与当日在途的同族文件改写冲突风险高且零行为收益。
  触发条件=下一次编辑页功能批次顺带做。
- **idl-gen 手写路由守卫**：`make idl-gen`（hz update）会删 `biz/router` 里的手写 SSE 路由
  `/overview/activity`——批421/610/644/648/**681** 五次实弹。建议加生成后守卫：检查
  `TestHandWrittenRoutesRegistered` 例外清单里的路由仍在，缺则自动补回或直接 fail。
  触发条件=下一次动 IDL。

### 挂账（2026-11-25，批691 工具调用账本）

- ~~**持久副作用闸（kernel `sideeffect.Store`）**~~ **已清偿（批694/695）**：批694 落地
  `bq_effect_action`/`bq_effect_resource` 两表 + GORM 单实现（`sidetest` 33 条契约全绿）
  并接入 loop 工具管线；批695 接上 `adjudicate` 周期裁决（只读/幂等动作的未知态按未生效
  放行，变更类不猜）+ 中断自动续跑开关。**残余**：账本 `executing` 条目的恢复语义依赖
  持久闸已有的意图判据（过期⇒转未知态先对账），但**字节级环节重放**（同 StepID 续跑）
  仍未立项——现在的续跑是轮级（新环节重新规划），见下一条。
- **字节级环节续跑（未立项）**：`cluster.resume_interrupted`（批695）实现的是**轮级**续跑：
  running→created + 注入续跑说明，本轮悬挂环节按失败收账，新一轮重新规划。要做到
  「同 StepID 从断点续跑」（真正的步骤级恢复），需要环节级 checkpoint（runtime
  `checkpoint.StoreCAS` 持久化）+ 流程重入（flow 支持从中断环节继续）——账本/副作用闸
  两件基础设施已就位，触发条件=产品确认「中断后应原地续跑而非重开一轮」。
- **runtime 伪版本切 tag**：本批 runtime 钉在 `v0.6.5-0.20261124183511-803521ecc47e`
  （origin/main，含 v0.6.4 未发布的执行完整性 P0 七项 + 账本接线）。上游发 v0.6.5 后
  改钉 tag（`go get github.com/yi-nology/goagent-runtime@v0.6.5` + `go mod tidy`），
  并把 `go.mod` 里的伪版本注释替换掉。

## 归档说明

2026-09-08～09-16 各批次明细见 `CHANGELOG.md` 对应条目；本文不再重复已勾选项。
