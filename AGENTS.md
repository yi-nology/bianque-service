# AGENTS.md — AI 编码代理工作纪律（扁鹊）

面向在 bianque 仓库工作的 AI 编码代理（ZCode 等）与新人。人读版工程约定散见
docs/ 各 spec；本文件只收「代理容易踩」的硬纪律。

## 架构治理

- 提交前跑 `make architecture-check`——规则源=docs/architecture-policy.yaml
  （模块清单/依赖方向/禁入规则，对标 ZCode architecture-policy）。
- 依赖方向红线：model 零内部导入；repo 不得上溯 service/engine；engine 不得依赖
  service（测试豁免）；llm 不得依赖 engine/service/repo；service 不得依赖 biz。
  新依赖方向先改 policy 再写代码；例外在 policy `exceptions` 显式登记+写拆除条件。
- **批646 拆仓后控制台 HTTP 纪律随前端仓走**：HTTP 只经 `src/api` 客户端（SSE 流式是
  **唯一**豁免面，登记 **2 个**文件：`hooks/useSessionEvents.ts` 与
  `hooks/useOverviewActivity.ts`；旧 policy `web-fetch-client-only` 规则与 `console-web`
  模块登记已随 web/ 迁出而退役——判据面在前端仓，fetch 纪律门禁随迁=**前端仓欠账**）。
- 前端 wire 类型是 IDL 生成件（批次一百六十五）：`web/src/types/api/`（除
  envelope.ts）由 `make ts-gen` 从 `idl/*.thrift` 生成，**禁手编**；改 IDL 必须
  `make idl-gen && make ts-gen` 成对跑，漂移由 biz/handler/bianque 的 TS 契约
  测试拦截（改 IDL 忘跑 ts-gen 会在 go test 直接红）。
- **注册了路由 ≠ 能打开**（批次五百五十六 C 实弹，verifier 判 Critical）：新增
  **设置组**资产页时，`web/src/App.tsx` 的 `VIEW_PANES` **不是**真实渲染面——它只为
  Record 穷尽性（漏补编译报错 TS2741）；设置组键由 `web/src/store/assetNavStore.ts`
  统一翻译成 `#/settings?tab=<key>`、view 变 `'settings'`，真实渲染面是
  `web/src/components/settings/SettingsView.tsx` 的 `ASSET_PANES`（**非穷尽**
  Record，漏补**不报错** ⇒ 内容区整片空白）。
  ⇒ 两处**一起改**（前例：诊断包 471 批 `e065dfe4`）；判定面=「深链能不能渲染出
  条目」，不是「菜单里有没有该项」。本批反馈页首版只注册了路由（`routes.ts` +
  `App.tsx`）⇒ 菜单有、点进去是空页——「后端已实现但界面零出口」的洞没真堵上。
- 插件容器（批次五十三，契约细节见 docs/PACK_GUIDE.md §4.2.x）：包声明 MCP
  definition 缺省硬关（激活=conf 覆盖，装包≠开洞）；`server: platform` 是内置
  工具保留授予名（非 MCP server）；平台治理/执行链 slug 单源在
  `internal/agents`（scheduler 等消费方禁自持字面量副本）。
- 共享锁裁定教训：跨服务互斥与「持本锁调注入回调（reload/Resync）」组合会
  自锁死锁（实弹在案）——新增写路径先盘点锁内回调。
- 新功能「配置齐即激活」须显性化：独立显式开关或激活时启动 WARN——
  rag.embedding 段存在即激活意图语义层，曾对调试假服务乱接管 golden 路由
  （2026-10-04 实弹 23 红，409315d 修复）；配置段双主人（rag.embedding 同时喂
  RAG 索引与意图语义）须在 schema 注释互指。
- 批次号以仓库 `BATCHES.md` 领用为准：多会话并行共用 master，开新批次先领号
  再提交（2026-10-04 一天五连撞在案）。

## 上游能力映射与升级节奏（批716 起，2026-11-29）

**发展纪律：上游长出来的能力优先收编，不在仓里养第二份。** 手写面只留
「宿主语义」（环节锚点/专家闸/协议校验），形状转换/装配生命周期/存储判据
这类平台件跟上游走。

### 当前映射（实测核过，改这里前先跑对应验证）

| 上游能力 | 本仓面 | 状态 |
|---|---|---|
| `bridge/einotool.Adapt`（eino→pipeline 工具桥） | `runtimeface.PipelineTools` 内部 | ✅ 已收编（批716）；本仓只留 InvokableTool 断言+点名错误 |
| `runtime` trace 八问 | `loopEventMapper`→traceC→extapi `/v1/runs/{id}/trace` | ✅ 已收编（批713） |
| `Config.Journal` + `SessionOptions.Reconcile` | Engine 装配透传（批714 上抛的两缝） | ✅ 已收编（368e329） |
| `runtime.NewSession/Status/Approve` + `preset.Longrunning` | `runtimeface.Engine` 417 行手写 | ⛔ **被驱动边挡住**：runtime 包顶层 import sqlitestore(modernc) 与主库 glebarez 双注册 init 必炸（批714 实锤，`go list -deps` 判据=`grep -c '^modernc.org/sqlite$'`=0 才算干净）；解锁钥匙=上游把 NewStandalone/sqlitestore 拆出 runtime 主包（已提 #59） |
| `bridge/llmchat`（llm.Generator→chat.Model） | `runtimeface.EinoModel` 277 行 | ⚠️ **形状不匹配不硬换**：本仓模型链是 `eino BaseChatModel` 形状（`ModelRouter.Resolve` 返回），非 `llm.Generator`；且 EinoModel 的 per-call ModelOptions（thinking 档 extra_body 透传）llmchat 没有等价面。内部 `toEinoMessages/toToolInfos` 与 llmchat 高度重复——**转换函数共享已提上游 #60** |
| `agentiface` 三入口窄接口 | 无（直接用 agentloop） | ⏸ 暂无消费需求，出现「多入口按窄接口分发」需求时再收 |
| `containerbackend`（Docker/K8sJob/OpenSandbox 执行后端） | 无容器执行面（runprogram=goja 进程内） | ⏸ 未来新能力面（安全沙箱执行用户代码时）；纪律=**抄参考实现不 import**（ADR-0006，Experimental 不在兼容承诺内） |
| `preset` 五形态标准装配 | 被驱动边挡住（依赖 runtime 包） | ⛔ 同 Session 面；解锁后 Simple/Longrunning 可替 Engine 装配壳 |

### 升级节奏

1. **追平点**：`goagent-runtime` 钉 `origin/main` 的完整 SHA（`go get
   github.com/yi-nology/goagent-runtime@<sha>`），不追 tag——本仓吃的是
   main 上持续长的能力（v0.9.0 后 4 提交全是 containerbackend/docs）。
   bridge 是**嵌套模块独立发版**：`go get .../bridge@vX.Y.Z`（tag 形如
   `bridge/v0.2.0`，go get 版本串去前缀）。
2. **升级前对三面**：① eino/oagentkit-llm 版本与 bridge/go.mod 要求逐版本
   对齐（当前 eino v0.9.23 / llm v0.27.0 对齐）；② `go build ./...` +
   `go list -deps ./cmd/bianque | grep -c '^modernc.org/sqlite$'` 必须 =0
   （驱动边不许被上游带回来）；③ 全量测试（预存红基线见 BATCHES）。
3. **收编判据**：替换前先核**形状兼容**（入参类型/错误语义/per-call 能力
   三件），形状不匹配就等上游补面或提议题，不硬换（llmchat 教训在案）。
4. **上游两议题（2026-11-29 已提，升级时顺手查关没关）**：
   - [#59 驱动边纯化](https://github.com/yi-nology/goagent-runtime/issues/59)：
     `runtime` 主包拆 `NewStandalone`/sqlitestore 到子包，让
     `runtime.NewSession/preset` 可被 glebarez 宿主 import（解锁上表 ⛔ 两行）；
     证据=批714 双注册 panic + `go list -deps` 判据。
   - [#60 eino↔chat 转换函数共享](https://github.com/yi-nology/goagent-runtime/issues/60)：
     `toEinoMessages/toToolInfos` 在 EinoModel 与
     llmchat 两份，提炼进 bridge 供两侧复用。

## 本机环境（实弹在案）

- macOS 新 SDK（27.0）与 CLT linker 不兼容 + Xcode 许可未接受：**一切 go build/test
  带 `CGO_ENABLED=0`**；根治 = 接受许可 + 升级 CLT（用户侧操作）。
- e2e 用冷门端口（BQ_E2E_PORT=89xx）：多会话并行时 8900/8933 会互踩（pkill+rm
  数据目录互删，实弹多次在案）。**段内写死端口已扩张（2026-10-04 再实测）：沙箱
  A60–A76 写死 8934–8942，A79=8943、A81=8962、A84=8964、A85=8965、A87=8966、
  A92=8970、A93=8971、A94=8972、A95=8973+MCP 口 8976、A98=8975、A104=8967，夹具/假 IdP
  18940/18944/18949**——外层 BQ_E2E_PORT 选 **8977+**（「8972+」建议已致撞车实弹：
  外层 8973 被 A95 段 kill_port 杀掉主实例，其后全线空错误串假红）；脚本启动已带
  保留段守卫，撞上即 FATAL 退出；
  动手前 `ls -lt /tmp/bianque-e2e-*-assert.log` 辨认并行会话在用端口，遗留泄漏
  实例不 pkill。两个 e2e 同外层端口的症状特征：段头重复出现+失败断言带他段标签
  （日志双写互踩，整轮作废）；夹具固定端口 18940/18944（A64/A86 段）并行互踩
  绑定失败被吞→空错误串假红，隔离 worktree 也躲不开。
- 金标准评测（scripts/eval-golden）：runner 须用 admin 身份——auth.anon_quota 缺省
  5 问/天，第 6 条起用例全被拒（实弹在案）；单例预算 1800s（诊断段 85 次 LLM 调用
  约 18 分钟，900s 会在审批出现前耗尽）；`etc/config-eval.yaml` 是 e2e A76 生成器
  自产文件勿手编，config-local 手加 anon_quota 会撞生成器重复键。
- `experts/` 是 gitignore 运行时目录（启动自 seed 落盘+reload 重扫）——专家/技能/
  包定义的提交源在 `internal/agents/seed/`，直接改 experts/ 的改动会被冲掉。
- **批六四六拆仓**：前端=独立仓 **bianque-frontend**（兄弟目录约定，`FRONTEND_DIR ?=
  ../bianque-frontend`）——`web/` 不在本仓。本仓默认构建=回退单文件页（console_stub.go）；
  **内嵌兜底**=`make console-build`（从前端仓 dist 注入 cmd/bianque/web/dist）+ `build-console`
  （-tags embedded_console）——此时仍须成对（注入后不重编=跑旧产物）。IDL→TS 类型：
  `make ts-gen` 出口=前端兄弟仓 `src/types/api/`（生成件在前端仓提交，其契约测试拦漂移）。
  前端全量门禁（lint/test/build/投影单源/URL 单源/api-body-types）都在前端仓 CI。
- **别在脚本运行期间编辑它**（2026-11-12 实弹：215 发版脚本被带崩）：bash 是按**字节
  偏移增量读取**脚本的——脚本跑到一半时改动文件，后续字节整体移位 ⇒ bash 从错误偏移
  继续读 ⇒ 解析出乱码命令（实弹：`command not found` + exit 127，崩在健康闸前，
  幸而部署本体已完成、现役 healthy）。⇒ **要么等它跑完再改，要么改副本再跑**；
  ⇒ 长任务期间要改同一脚本，先 `cp` 一份改副本。
- **前端全量测试（批六四六迁 bianque-frontend 仓）**：在彼仓走 `pnpm test`（vite.config
  内建 worker 上限与 15s 裕度；**教训全部随迁**：① 后台任务输出别过管道——`| tail` 把
  缓冲吞掉，超时=零线索（批次五百五十六实弹：900s 超时零诊断，机器被并发榨干而非套件
  慢——load1≈11 时 113s 全绿）；② 超预算看门狗落文件诊断，**刻意不做 load 闸**（macOS
  load 被 I/O 等待放大，分不清常驻负载与构建风暴——误报闸比没闸更坏）。②条对**任何**
  仓的后台任务都成立。
- **内容资产单源纪律（2026-10-01 立批六四三修订）**：**分域双单源**——
  ①**基础运维域九包**（os-basics/db-ops/docker-ops/mw-ops/nginx-ops/obs-ops/
  k8s-ops/cicd-ops/web-ops）2026-11-21 批643 起移入本仓 `internal/agents/seed/`
  **随二进制内置分发，编辑点=本仓 seed**（hub 侧已删，原「等位可接管」语义退役）；
  ②**生态/站点对接包**（gitlab-ops/n8n-ops/oo-devops/kylin-insight）+贡献模板
  chain-starter 仍在 hub（GitHub main），编辑点=hub，改动走「hub → `bq-markettool
  seed-sync --hub <hub> --apply` → pack-lint（无 experts/ 的 cwd 才走内嵌源）+
  go build」。⚠ seed-sync 只吃 hub 仍在的包——对九基础包跑 seed-sync 会报
  「hub 包缺 pack.yaml」，属预期（它们已不归 hub 管）。直接改 seed 的**生态包**
  会在下次同步被覆盖；直接改 seed 的**基础包**是正路。平台代码**不上 GitHub 任何
  形态**（主仓 origin=Forgejo git.enjoye.top/enjoydream/bianque，git push 直达；
  hub 仓 main 仅限内容资产）。
- **OSS 出口例外（批次五百五十一）**：开源出口单源=github.com/tuxbuddy/bianque，**仅经
  oss-sync 同步器导出**（策略单源=仓根 oss-sync-policy.yaml + internal/tooling/ossync；
  只 commit 不 push），**禁直推 GitHub 任何形态**——直推绕过禁词门禁与管辖面。公开侧自有件
  源单=deploy/oss/（策略排除，永不导出）；公仓 CI 用同一 policy 跑 verify-only 复验；
  公开仓创建与 push=用户显式外向动作。此例外只适用于 tuxbuddy/bianque。
- **hub 5 包 vs 内嵌 seed 13 包（批643 后构成；2026-11-23 批661 obs-insight 退役后按
  pack.yaml 实数——原记「15」把 os-basics 在「6 原有」与「九基础包」里数了两遍）**：hub 只剩
  chain-starter（贡献模板）/gitlab-ops/n8n-ops/oo-devops（生态参考库）/kylin-insight
  （站点对接）——oo-devops 是刻意不进缺省分发的参考库（A 案 hub 单源）。内嵌
  seed=13 包（5 原有 + 批643 基础九包，各计一次），skills-lock 全 seed 锁（SKILL.md/pack.yaml/
  agent.yaml 三类全量）。**手改 seed 基础包后必须刷锁**：走一次任意在册包的
  seed-sync（如 --packs chain-starter，无操作也会整锁刷新），否则 pack-lint 以
  「skills-lock 漂移」红。slug 数钉子在 `internal/agents/packs_test.go`（33→47→46，
  测试注释按批留史）。路由 golden/工具卡注册表/prompt 基线都是 seed 面的联动钉子
  （批643 实弹：nginx 502 golden 改判、prompt 基线 -update、均在内）。
- **删内嵌 seed 包的联动面（2026-11-23 批661 obs-insight 退役实弹，六钉）**：
  ①`git rm` 包目录；②`skills-lock.json` 摘该包条目——锁=seed 下全部
  pack.yaml/SKILL.md/agent.yaml 的 sha256 清单（`writeSkillsLock` 确定性生成），手摘与
  重生成等价，但**须独立重算逐字节核**；别为刷锁去跑 seed-sync（会把 hub 在途改动
  一并同步进来）；③`packs_test.go` slug 数钉子减位，「已登记」断言翻转为「不得回潮」。
  ④`docs/prompt-budget.tsv` 摘该包专家行（`prompt-surface-check` 兜）。
  ⑤钉了被删专家的**真实 seed 夹具**：未登记 slug 被视为启用 ⇒ **用例照绿但走的是
  退化路径**（路由表里没有该条目），grep slug 逐个换成在册的同构专家
  （`followup_test.go` 的 `pinnedFixture` 已带装配期在册校验，退役即红）。
  ⑥**已部署实例不会自动摘除**：seed 落盘只补缺不删（main.go init），各实例的
  `experts/<包>` 目录须另行处置——**目录才是活开关**（目录在⇒运行时装配读目录⇒
  包仍活，与 seed 无关）。core 包在界面没有卸载入口（卸载菜单仅 market 包、
  启停开关对 core 禁用）⇒ 删 core 包只能走 seed。**批666 起 `bq_plugin` 登记行
  不用再手工 SQL**：实例删目录后，boot 对账或插件页「重载」（POST /experts/reload）
  自动清行（退役判据=内嵌 seed 不再分发该包，见 plugin/reconcile.go 第四分支）。
- **e2e 已全沙盘化（2026-10-01）**：experts/knowledge/RAG 三隔离件
  （BQ_EXPERTS_DIR/BQ_KNOWLEDGE_DIR/BQ_RAG_BACKEND=local）+ 沙盘空目录起步由内嵌
  seed 首启落盘——e2e 不再读写本机 `experts/`、`knowledge/` 与共享 Milvus；
  改 e2e 脚本后必须 `bash -n` + 全量跑（批量路径改写曾打进单引号 JSON 体，实弹在案）。
  跑套件省 token：非 TTY（代理/CI 管道）缺省安静模式——段头+失败全文，逐条 ✅ 折叠进
  `/tmp/bianque-e2e-<port>-assert.log`；人肉终端保持逐条形态，`BQ_E2E_QUIET=0/1` 可强制
  （2026-10-02）。查断言细节 grep 该留痕文件，勿重跑全量。
- 知识库残留治理：`go run ./cmd/tool kbclean`（缺省 dry-run 清点 e2e/mock 归档残留；
  `--apply [--milvus-addr 127.0.0.1:19530]` 才动手，Milvus 按 file 字段定点删不重建）。
- **e2e 清理的标准顺序（2026-10-19 实弹，顺序错即漏判）**：先跑
  `bq-kbclean --apply --milvus-addr 127.0.0.1:19530`，**再**删 `data-e2e-*/` 沙箱。
  反过来会漏判：kbclean 的「e2e 起源」判据源是 `data-e2e-*/bianque.db` 的
  `bq_session.case_id`，沙箱先被删 → 采集到 0 个 case_id → 判据静默失效
  （本次实测：沙箱在位时采集 238 个 ID，删后 0 个）。
  实弹「e2e 起源 0」是**真干净**不是漏判——沙盘化（2026-10-01）后 e2e 归档不再进
  本机 `knowledge/cases`，交叉验证：沙箱 case_id 落在 1013/1017/1018/1019，
  本机 10 月归档在 1002~1012，逐名零命中。
- **`bq-kbclean` 健壮性缺口（2026-10-20 已修）**：`collectE2ECaseIDs` 原先遇单个坏库
  （缺 `bq_session` 表，e2e 跑批中断留下的空 `bianque.db`）直接 `return err`，
  **一个坏库让整轮清点失败**（实测 5 个坏库 → 直接 exit 1，报错还不提真正原因）。
  它只对 `gorm.Open` 失败容错，不对「表不存在」容错。
  **已修**：单库 `Raw` 失败打印「跳过表不可用的库」并 `continue`，与「跳过不可读库」同款语义；
  配套 `internal/tooling/kbclean/main_test.go` 两个用例钉住（好库+坏库混合、全坏库），
  并做过反向验证（回退修复→用例变红→还原复绿）。
- **e2e 残留的完整对应关系**（清理时按此逐项核，缺一项就漏）：
  `bin/bianque-e2e-<port>`（每份 130 MB，28 份 ≈ 3.6 GB）+ `bin/bianque-a95-mcp`
  （A95 段 MCP 口，**不被 `/bin/bianque-e2e*` 这条 gitignore 覆盖**，易漏）+
  `data-e2e-<port>/`（含 `experts/`+`knowledge/` 沙盘与 `bianque.db`）+
  `/tmp/bianque-e2e-<port>.log` + `-assert.log`/`-run.log`/`-sse.txt` +
  `/tmp/bianque-fakeoidc.log`。**进程侧**：跑完不退的实例会空转轮询 SQL
  （本次实测 4 个泄漏实例空转 2 天，各写 220~445 MB 日志）——查
  `ps -o ppid`（父进程是 launchd=1 即脚本已退、属泄漏）。
- **清单漏项（2026-10-20 实弹补）**：e2e 残留还有**裸二进制**形态——`/tmp/bq-e2e-build-check`、
  `/tmp/bq-probe`（各 136 MB，**是文件不是目录**，`du` 只看大小会误判成目录）。
  另有一批**冷缓存验证用的临时缓存**（GOCACHE/GOMODCACHE 结构，一次性）：
  `/tmp/hc3` `/tmp/hc4` `/tmp/fresh-gocache` `/tmp/probe-cache` `/tmp/mc-verify`
  `/tmp/ak*-fresh` `/tmp/ak-fresh-modcache` `/tmp/verify-modcache`
  `/tmp/am-gocache-base` `/tmp/tg-fresh` `/tmp/fix-fresh`（实测合计 5.5 GB+）。
  判据：**名字含 fresh/probe/verify/hc 的 GOCACHE 哈希目录（00/01/02…）与
  GOMODCACHE 模块目录（github.com/…）= 一次性验证产物**，用完即弃；
  清前 `lsof +D <dir>` 确认 0 句柄（mtime 新的可能是刚跑完的编译残留）。
- **机器级大头另算（2026-10-20 实弹）**：本仓清干净后，全机占用的大头是
  `~/Library/Caches/go-build`（**56 GB**，`go clean -cache` 84 秒清空）、
  Docker build cache（22 GB，`docker builder prune` 回收 11.5 GB 未使用部分，
  运行中容器与镜像不受影响）、`/tmp` 下的验证缓存。**别用 `rm` 清 Go 缓存**——
  走 `go clean -cache`。
  仓内 `.gocache-mavis`(13 GB)/`.gomodcache-mavis`(2 GB) 是 agent-harness 约定的
  **离线可复现工作区缓存**（`GOPROXY=off` 依赖它，见 `.gomodcache-mavis` 内
  agent-harness 的 SPLIT_PLAN.md）：`.gocache-mavis` 是纯编译缓存可删，**`.gomodcache-mavis` 是
  离线构建的依赖底座，删了 `GOPROXY=off` 构建会失效**——只删前者。
  判据：`go env GOCACHE/GOMODCACHE` 指向哪，默认路径（`~/Library/Caches/go-build`、
  `~/go/pkg/mod`）才是日常在用的；仓内带 `-mavis` 后缀的是特定离线流程专用。
- **别把非 e2e 的东西一起清**：`bin/release/`（跨平台发布包）、`bin/bianque`（本机用户实例）、
  `etc/config-real.yaml`、`etc/config-cluster-*.yaml`（手写环境配置）、
  `data/`、`data-eval/`（金标准评测库）、`experts/`、`knowledge/`（本机运行时数据）都不是
  e2e 产物。但 `scripts/eval-golden/out/` 里**混着 git 已跟踪的基线文件**
  （`baseline-20260924/summary.csv` 等，.gitignore 拦不住已跟踪文件）——
  删目录会弄脏仓库，删前先 `git ls-files` 查。

## 错误文本判定：裸数字匹配是系统性技术债（2026-10-18 批次三百四十七实弹）

全仓有 **13 处**「拿错误文本做判定」，其中 5 处驱动真实行为决策。共同病根是
**用裸 `strings.Contains` 匹配 HTTP 状态码**——而本仓错误串会拼进任意文本：
`runner.go` 把工具原始输出片段（`%.600s`）与模型自由文本包进错误消息，字节数、
token 数、行号、PID、端口里出现 3 位数字是常态。

已收紧（本批）：`scheduler/dispatch.go` 的 `dispatchErrorClass`（决定是否跨域
兜底改派）、`llm/retry_model.go` 的 `isThrottled`、`run.go` 的
`isTransientEmbedErr`（413 是否决项，误命中=放弃自愈重试）。**三处最终实现完全
一致：只用 `\b` 词边界，不叠加任何上下文词要求**（独立复核逐调用点核对后确认）。
下面第 2 条记录的是「为什么不能再加上下文限制」——那正是本批先后在三处犯过的错。

**三条易踩的推论**：
1. **误命中方向决定代价**。判成「瞬态」只是白等重试（`isThrottled` 误判一次 =
   2+4+8+16+32≈**62s** 串行卡死会话，此前头注释判为「语义无害」是错的）；
   判成「永久」= **直接放弃自愈**。所以收紧一律偏保守。
2. **词边界是全部，别再叠加别的**。`\b` 只解决「数字是更长数字的一部分」
   （4032 字节 / 1429 tokens / 4290），**独立成词的 429/413 一律当真**。
   本批在三个地方各踩一次同一个坑，**都已回退**：
   - `isThrottled` 加「必须邻接 http/status/code」→ 裸 `"429"`（批次二百二十九
     552 次生产实弹的限流形态，既有 `TestRetryModelOnRetryAttempt` 钉着）与
     `"429 Throttling"` 全漏判，被测试打红。
   - `isThrottled` 另加 `\bthrottl` / `rate_limit` 词族 → 纯属多余（`\b429\b`
     本就命中 "429 Throttling"），净效果是把误判源从「数字」换成「单词」：
     runner 会把工具输出片段（%.600s）与模型自由文本拼进错误消息，这些词并不罕见，
     而误判代价正是要消灭的 ≈62s 串行卡死。
   - `isTransientEmbedErr` 的 413 加同样限制 → 网关/nginx 标准写法
     `413 Request Entity Too Large` 无上下文词 → 否决项漏判 → 永久失败被当瞬态重试。
   **精度提升是假的，漏判是真的**。计数类误伤（"共 429 项"）属已知取舍，不钉断言。
3. **「让业务失败冒泡好接 toolfail」是错的方向，别做**。业务失败（`isError:true`）   被 `oagentkit/mcpkit` 的 `errorAsObservation`（`mcp/observe.go`，**不在本仓**，
   本仓只在 `tools_plane.go` 注释里引用）降级成文本观察回喂 LLM，是 2026-09-21
   k8s 106 审计的 **P1 修复**：不让冒泡，LLM 才有机会看到错误并自行改参数——实弹是
   k8sgpt 猜错 pod 名导致专家整步 degraded。改成 `*toolfail.Failure` 冒泡等于把这个
   bug 原样引回来。传输层错误（连接死亡/超时）本就走 error 路径，那部分才是
   toolfail 的合法落点。

未动的 1 处与已定案的 3 条（批次三百四十八逐条核实，勿重复评估）：
- `service/overview_insight.go` 的 `classifyFailure`：看板归因分桶，注释已自认启发式。
- **意图两个 LLM 选路面不合并**（`classifyFollowupFace` vs `intent_layers` 语义层）：
  表面同构但生命周期相反——前者**每次调用**按活的 `en` 过滤器重建路由，后者用
  atomic 里的**预建快照**。合并会改变路由重建时机，是行为面变更而非去重。
- **`toolfail` 只该落在传输层错误面**，业务失败面**刻意不落**（见上推论 3：
  冒泡会让 LLM 失去自纠机会，是 k8s 106 审计 P1 修掉的 bug）。
- `Scheduler` god object 拆分与函数级精简**正交**，是独立的大批次（**已于批次三百五十一
  推进，见下节**；166 → 100，剩余 finalize/plan/dispatch 三簇未动）。

## 错误文本判定：第二个病根是「生产者没给类型」（2026-10-18 批次三百五十一实弹）

上一节的三条推论讲的是「判定式怎么写」。本轮实弹发现**更靠前的一层病根**——不是判定式
写得糙，是**生产侧压根没给出可判的类型**，消费方被迫退回文本匹配。已按「先改生产者」
（批次三百四十六已定案的顺序）收口 4 处：

1. **同名不同值的哨兵**（最隐蔽）：`sshx` 里 `ErrExecTimeout` 与 `ErrBatchTimeout`
   **都是 `errors.New("timed out")`**，值不同、文本相同。消费方 `errors.Is` 两个都判不出来，
   只能 `strings.Contains(err.Error(), "timed out")`——本仓因此有**五处**同款判定
   （askops readonly×2 / approved×2 + bianque approved_exec×1）。
   **修复：`ErrBatchTimeout = ErrExecTimeout`（同一哨兵两个名字，名字只为判读点自解释）**。
   教训：给同一类事实发两个哨兵，等于强迫每个消费方写两次字符串匹配。
2. **本地超时分支自己 new 错误**：askops `execSingleCore` / `execMultiCore` 的本地路径
   `errors.New("timed out")` 造了个**第三个值**，与两个哨兵都判不出来。已改回哨兵。
3. **上游没给哨兵**：golang.org/x/crypto/ssh 只导出 `ErrNoAuth`，客户端握手认证彻底失败
   的 `unable to authenticate` **没有哨兵**，于是 terminalx `CodeFor` 写的是裸
   `strings.Contains(lower(err.Error()), "auth")`——任何含 "auth" 子串的错误（命令输出
   片段 / 主机名 / 路径）都被误判 AUTH_FAILED，并直接污染审计归类。
   **修复：`sshx.ErrAuthFailed` 哨兵 + `authError` 包装（错误文本逐字不变，只把判定面
   从文本换成 error 链）+ 导出 `sshx.WrapAuth` 供包外构造**。
4. **跨进程契约缺码**：askops 裸错误 `{"error":"..."}`（包内约定，数十处调用点）没带码，
   bianque 的审计门只能判 `"catastrophic"` / `"timed out"` 两个魔数——文案一改就静默误归类。
   **修复：`result.BareErrorCode(code, msg)` 旁挂 `error_code` 键**（不改 `error` 的类型面，
   零破坏面），askops 受审路径经 `approvedReject` 落码，消费侧按码读；旧包无 `error_code`
   时回落 INVALID_TOKEN（保守侧）。

**留给下轮的判定纪律**：出现新的错误文本判定点时，**先问「生产者能不能给类型/码」**，
再问「判定式怎么写」。生产者侧补一个哨兵的成本远低于在每个消费方各写一次匹配。

**两处曾刻意保留的文本判定：均已收口（2026-11-16 批次五百八十四复核，勿再按旧结论处理）**

- `repo.isBusyErr` → `gormx.IsBusyErr`（**类型化优先**：modernc `*sqlite.Error.Code()`
  == SQLITE_BUSY/LOCKED，局部接口断言、根包零驱动链接；mattn 文本仅兜底）。旧「无法在
  本仓验证等价」的待办已由上游「两连接、A 持 IMMEDIATE 锁 B 立撞 BUSY」的集成用例闭合
  （`repo_session_input.go:54` 头注）。**迁移还顺带修了一个漏判**：modernc 的文案是
  "The database file is locked (SQLITE_BUSY)"，不含旧判据的 "database is locked" 子串。
- UNIQUE 判定 → `internal/dialect.IsUniqueViolation`（批次三百八十 D1 + 批次五百五十九
  改用 `gormx.IsUniqueViolation` 兜底）：**类型面优先、命中类型但码不符即 false（文本
  不翻案）**，类型取不到才落大小写不敏感文本兜底。方言吸收落在 `internal/dialect`，
  消费方（`service/identity.IsDuplicateErr`、`credentials.Store`）只调谓词、不再各自
  import 驱动——正是原结论要的「单一谓词」，只是落点叫 dialect 而不是 repo。

## 错误链优先：判定面先读链、再读文本（2026-10-19 批次三百五十四实弹）

`dispatchErrorClass`（`internal/engine/scheduler/dispatch.go`）此前签名是
`dispatchErrorClass(errMsg string)`——**只认文本**。而它的输入是 runner 层用 `%w`
逐层包裹过来的错误，**链是完整的**。链在，判定却把它拍平了——这就是上一节
「病根二」的消费侧症状。

现改为两级，**顺序不可调换**：

1. **error 链**：`toolfail.Classify(err)`（harness 包，**零文本匹配**——只走
   `errors.As` 链上已有的 `*Failure` / 错误自报 `Retryable`，与 `errors.Is` 哨兵集）；
2. **文本兜底**：链上判不出类型时的旧逻辑，**逐字未动**。

**文本兜底必须留**——现阶段本仓的传输层错误大多还没有类型（生产者多在 mcpkit
等外仓，且 `errorAsObservation` 把业务失败降级成文本观察），只留链判定会让真实
瞬态全落 `ClassUnknown`，跨域兜底整体失效。生产者普遍给型之后才可收掉兜底。

**顺带修掉「改派噪声污染判定面」**：同域改派失败用
`fmt.Errorf("%w（已同域改派 %s 仍失败）", ...)` 把说明拼进错误消息，于是第二次
判定读到的文本里混着编排噪声——噪声含「权限/拒绝」会把瞬态误判 fatal（跨域兜底
被错误抑制），含「连接」会把 fatal 误判 transient（白烧一次跨域改派 = 额外 LLM
调用与配额）。**判定面只认首次失败的原始错误**，改派说明只进事件与最终消息。

## 文本往返传类型：同仓内也要发哨兵（2026-10-19 批次三百五十四实弹）

企微 aibot 的认证失败此前是「生产点拼文案 + 消费点 `strings.Contains` 反解」——
**同仓内用文本往返传类型**。更值一提的是：**两处生产点的文案不同**——握手那处
拼的是 `errcode=%d msg=%s`（**没有**「认证失败」前缀），消费侧判的却是
`"认证失败 errcode="`，于是它产出的认证失败**根本判不出来**。

**文本判定的漏判形态是静默的**：与它同名的另一处判得出来，于是表现成「有时认得
出有时认不出」，被当成偶发，没人去查。**两处生产点文案不一致 = 至少有一处漏判**，
这是文本判定的固有形态，与「裸数字误命中」是同一族的病。

修法：新增 `ErrAibotAuth` 哨兵 + `aibotAuthError(code, msg)`，生产点发哨兵
（errcode 仍留在消息里供人排障，**只是不再承担判定职责**），消费点改 `errors.Is`。
**对外错误文案一字未改**——判定面从文本换成 error 链，可见信息不变。

**推论**：本仓任何「生产点拼文案 / 消费点反解文案」的写法都该被当作技术债看，
即便只有一处生产点——**只有一处时它今日判得出，散文一改就静默失效**。

## 门禁的声明必须被执行体接上（2026-10-19 批次三百五十四实弹）

本仓 `docs/architecture-policy.yaml` 的 `modules` 段逐模块登记
`{id, roots, requires}`，`requires` 是「允许依赖哪些模块」的依赖拓扑声明。
**此前本仓 archcheck 只执行 `rules` 段**——`requires` 连内存都没进，那份拓扑表
是**死条文**。

死条文的失效形态与文本判定同族：**可以任意漂移而不报警**。实测漂移面：

- roots 指着 **6 个已迁走的包**（internal/netguard / spill / pii / eventbus /
  protocol / dispatch——能力已下沉 agent-harness）；
- requires 引用着早已归零的 **agentkit** 门面仓；
- engine 的 requires **漏了 6 个它实际依赖的模块**（repo / mcpclient / metrics /
  search / skills / executors）。

**「声明漂移无人知」正是这张表没被执行的可观测后果**——机制迁走了，声明留在原地
没人报错，下一个人照着它理解架构就会理解错。

现接上执行体（`internal/tooling/archcheck`，AST 判定；**批次三百五十六起判定执行体本身
已下沉到 `agent-harness/archcheck`，本仓只做「定位仓根 + 加载 policy + 渲染报告」**）：

- `requires` 列本仓模块 id，或 `ext:<前缀>` 形式的外部包声明；
- **矩阵四域**（oekit / oagentkit / yi-nology）**必须逐条声明**——这几域正是本仓
  模块边界的依据（engine 不得依赖 service、memstore 是 agent-memory 的唯一入口、
  llm 不得依赖 engine…）；标准库与普通第三方库默认放行；
- **声明自身不合法一律 policy 解析失败非零退出**（写错一个 id 会让「这条依赖是否
  被允许」变成永远为假的判定，静默降级会让洞重新变静默）；
- **反向验证已做**：8 个用例含 2 个「坏实现会红」，另在实仓注入探针实跑验证
  （注入 llm→service 违规被精准抓到，清理后复绿）。

**过程中的两个自测教训**（写下来防重复）：

- **前缀裸匹配会顺带放行别的域**：`github.com/oekit` 的声明若用裸
  `strings.HasPrefix`，会顺带放行 `github.com/oagentkit`。判据必须是 **org 段完全
  相等** + `p+"/"` 边界。**一条被静默放宽的声明等于没有声明**。
- **断言写反的用例照样绿**：`extAllowed` 返回 true = 放行，我第一版断言写成
  `if extAllowed(...) { t.Fatal("应放行") }`——把放行当成了失败条件。**反向验证
  本身也要盯**：断言方向错了，它会绿着给你假的安心感。

**推论（已落地，批次三百五十六）**：`harness#7` 已关闭——`agent-harness/archcheck` 自
v0.5.0 起是**可导入包**，本仓已于批次三百五十六把判定执行体整个切过去（宿主侧只剩
加载与渲染，`deps.go`/`unregistered.go` 等自造判定实现已删）。跨仓依赖的命名表达问题
也随之消解：`docs/architecture-policy.yaml` 已是 harness 的 schema，外部依赖一律
`ext:<前缀>` 登记。**判据面只剩一份**——此前宿主一份、上游一份，差异不会自己暴露
（实测过：一条正则尾部多一个引号，在宿主判据下成立、在上游判据下是永不报警的活规则）。

**同一笔账的第二轮（批次五百八十一发现，批次六百一十四清偿）**：`tenantcheck` 的 3 条
通用判据也是同一形态——上游 `archcheck/tenantgate.go` 头注原文「把 **bianque 的
tenantcheck 判据**下沉为通用执行体」，而本仓那份自造实现一直留着（两份判同一片
`internal/service`）。**教训是通用的**：「上游从我们这里下沉过某个判据」之后，宿主侧要
**逐包核对是否还留着自造实现**——下沉不会自己删宿主代码，而上游头注里那句「从 X 下沉」
正是最高价值的线索（grep 一遍上游 `docs/` 与包注释里的宿主名）。

**清偿实况（批次六百一十四，kernel v0.49.3）**：tenantcheck 全包（636 行）已删除。
其保留的 3 条「租户表 × RLS 注册表」判据由上游 tenant_gate 判据 4-6 承接（#177 收编），
但**收编面有个扫描根缺口**：上游登记面与读面共用 `TenantTypeRoots`，而本仓读面必须扫
model+service（6 处服务层 TeamID 结构体），登记面只需 model——直接开会把 7 个服务层
载体 DTO（Input/Row，无表语义）误报缺 TableName。⇒ 已给上游补 `tenant_table_type_roots`
（登记面专用推导根，缺省 = 旧口径）并发 v0.49.3。本仓现三段链：模型 AST ↔
`docs/tenant_tables.txt`（architecture-check 的 tenant_gate 判）+ 清单 ↔
tenantpolicy 注册表（`manifest_sync_test` 判）——等价于旧「模型 ↔ 注册表」直判，
反向验证过（摘清单一行：sync test 红点名表、archcheck 红点名 model 文件:行）。
**判据链分两段后每一段都要有牙齿**：只验「新门禁能红」不够，要验「哪一段红」。

**收编判据时最容易踩的一脚：形状参数必须逐字复刻旧实现的扫描面**。`tenant_gate` 的
`tenant_type_roots` 若只写 `internal/model`，本仓 6 处**服务层自有** TeamID 结构体
（webhook 源/凭证/告警路由/经验卡/工单源/IM 通道）就不再被认作租户域 ⇒ 判据面**静默缩小**
（少判的不是无关函数，是真正的读面），而门禁照样绿。同理 `auth_context_types` 要同时写
限定名与裸名才能与旧 `isViewerType` 的宽松匹配等价。**换执行体时，先把旧实现的判据面
枚举出来逐条对表**，别只看新配置「看起来对」。

## 门禁的「声明面」≠「执行面」：聚合目标与 CI 必须是同一份清单（2026-10-24 批次四百二十三实弹）

- **别看 Makefile 里有没有写门禁，要看 CI 实际跑了什么**。本仓实弹：CI 只跑
  手搓 6 步，仓内 **20 道门禁一道不进 CI**；而 `check`/`verify` 两份聚合清单
  **互为盲区**（check 无 architecture-check/web-test，verify 无 race/cover-gate/
  tenant-check/...）⇒「本地跑的那套」与「CI 跑的那套」从来不是同一套，且
  **无任何机制让二者对齐**。后果实测：`makefile-refs-check` **红了 37 个提交**
  无人知（本地只跑 architecture-check，CI 又不跑它）。
- **修法是收敛到一份清单**（`ci-verify`）让其余引用它，**不是「再抄一遍对齐」**
  ——抄 N 遍就漂 N 次。
- **门禁空转三形态**：① 静默跳过（`::warning::` + 跳过）；② 清单被掏空；
  ③ 脚本缺失走「存在才跑」分支。**豁免登记必须写退休条件**（退休检查的红是
  自愈提示，但前提是**有人看得见它**）。
- **变异必须打在判据真正读取的量上**：判据读「依赖集规模」时，改一行 ≠ 改规模
  （跨行续行里还有别的依赖）⇒ 变异会假绿、让你以为判据无牙。
- **变异脚本三条硬纪律**（2026-11-08 批次五百二十一实弹，同一个坑第二次）：
  ① **变异必须能编译**——`false != nil` / 去掉唯一引用变量这类写法跑出来的是
  `[build failed]`，看着像「红了」，其实什么都没验（判据是否生效完全未知）。
  失败判定必须显式排除 build failed，再要求输出里出现**预期测试名**。
  ② **每步 `try/finally` 立即还原**——一次锚点失配崩溃就把源码留在变异态，
  后续所有测试都跑在「半坏」的代码上（本轮已发生一次）。
  ③ **先核锚点命中数恰为 1**——0 是锚点漂移，>1 是改错位置；两者都不该继续跑。
- **静默放行也要有账**（同批实弹）：把「本地改动按设计保留」实现成**什么都不打印**，
  于是工具输出「seed 与 hub 一致」——两份内容其实不同，那句话在撒谎。
  ⇒ 「不报警」与「不留痕」是两件事：放行项要回报给调用方并打印，
  只是**不进计划、不拦同步**。与「豁免登记必须写退休条件」同族。

## 侦察报告的结论必须实测复核（2026-10-19 批次三百五十四实弹）

本轮派了两路只读侦察做「本仓 × 四外仓」的重复面盘点。**两路报告里各有一条结论
是错的**，差点据此改代码：

1. 「`run_program` 的程序内 `host.<tool>()` 绕过全部门禁」——**不成立**。本仓门禁
   在**工具装饰链**层（`wrapMCPTool` 里的 `WithAuditGate`），而 `ptcTableFrom` 的
   Run 闭包调的是**已包装**的 `it.InvokableRun`，审计门在内。harness 的
   `ptc.Options.Stages` 是 ptc **自身**的门禁机制，与本仓不在同一层——接它等于
   改装配形态，是行为面变更。
2. 「agent-memory 的 `storage/postgres` 引了未声明的 lib/pq，是上游缺陷」——
   **不成立**。go.mod 确有 `lib/pq v1.10.9`，是**沙箱离线缓存没预取**导致
   `go build` 报错。**联网重跑即绿**。

**教训**：只读侦察的产出是**线索**，不是**结论**。线索的价值在于指出「这里值得
看」，而「这里确实有问题」这一步必须由**实跑**给出——

- 读源码时**沿调用链一路读到装配点**（本例一路读到 `wrapMCPTool` 才看清门禁
  在链内）；
- 疑似上游缺陷先**在自己环境复现**（本例联网重跑就消解了）；
- **沙箱环境的失败不等于上游的缺陷**——离线、缺缓存、路径拦截都会造出假信号。

**推论**：派子代理做侦察可以省大量 context，但**结论要自己复核**。据未复核的
结论改代码，是把「代理的判断力」当成自己的——本轮两次都靠复核拦下。

## 依赖「外部前提」的方案 = 没有方案；「提交过」≠「修好了」（2026-10-20 实弹）

修 SSH 批处理的**定界符自观测碰撞**时，连踩两条死路，两次都是
「看起来对、实测不成立」。

**缺陷本体**（`tools/sshx/batch.go`）：批处理脚本经 `session.Run(script)` 作为
SSH exec 的**命令文本**执行 → argv 里含定界符 → 而采集面恰好有
`ps -eo ... cmd`（top_cpu_procs / top_mem_procs）→ **ps 把批处理脚本自身的
命令行**打进 stdout → 该 stdout 含定界符 → 切分判定「段数 > n+1」→
**整批结果丢弃**。失效形态极隐蔽：不是采集不到，而是**采集到别的**
（同批其他命令的正常结果被一起丢掉），只留一句 collision 错误。

| 方案 | 为什么看起来对 | 实测为什么不成立 |
|---|---|---|
| `$0` 传参 | 真实值不在脚本文本里 | 真实值**仍在 cmdline 里** → `ps` 照样看得到 |
| 环境变量 `session.Setenv` | `ps -eo cmd` 不打印环境变量 → 理论上看不到 | OpenSSH 默认 `AcceptEnv` 只有 `LANG LC_*`（Debian bookworm `sshd_config:112` 实测，`sshd -T` 展开确认）→ **任何默认配置的 sshd 都拒绝注入** → 恒走降级 → 碰撞照旧（实测仍然中） |
| **stdin**（采用） | SSH 协议自带通道 | ✅ 不依赖服务端任何配置，不进 argv |

**两条纪律**：

1. **选方案时问一句：它在「对方什么都没配」时成立吗？**
   需要对方改配置（sshd AcceptEnv / 客户端参数 / 环境变量 / 特定编译选项）
   的方案，**默认就是不成立的**——而目标机器往往是「什么都没配」的。
   前提不成立时方案**静默退化成旧行为**：不报错、不告警、看起来已修复。
2. **跨进程/跨机器的修复，单测证明不了**。本例 env 方案的**单测与变异验证
   都通过了**，仍漏——因为验证只覆盖「脚本形态」，没覆盖「服务端会不会接受
   env」这个**跨进程前提**。必须有一层**真实环境验证**（起真 sshd 容器 +
   `sshd -T` 看实际展开值 + 跑完整 `scripts/diag-docker/run-diag-docker.sh`）。
3. **修完必须重跑真实链路看症状是否消失**。本例 env 方案提交后跑 Docker
   实测 → 症状仍在 → 才挖到 AcceptEnv 这一层。**「提交过」不等于「修好了」**。

**变异验证要打在决策点上**：第一版用例测的是辅助函数（`buildBatchScriptWith`），
而形态选择这个**决策点**埋在 `BatchBudgetCap` 的分支里 → 变异「把 true 改成
false」照样全绿。修法是把决策抽成 `batchScriptFor(cmds, delim, stdinMode)`，
生产代码与测试走**同一个入口**，变异立刻变红。详见
`tools/sshx/batch_env_test.go`。

## 门禁的假红往往来自「门禁扫错地方 / 豁免写错」（2026-10-20 实弹）

两处，都不是代码问题：

- **`fmt-check` 用 `gofmt -l .` 扫全树** → 只排除了 `.superpowers/`，
  而仓内 `.gomodcache-mavis/`（离线模块缓存）里含**故意语法错误的测试数据**
  （golang.org/x/tools 的 packagestest testdata），gofmt 解析直接报
  `expected ';', found '.'` → **门禁恒红**。
  ⚠️ **gofmt 不认 .gitignore**（它只看文件系统）——离线缓存目录必须在扫描范围里排除。
  修法：改用 `git ls-files --cached --others --exclude-standard '*.go' | xargs gofmt -l`，
  只管本仓源码。已反向验证：注入未格式化文件仍会红。
- **`.golangci.yml` 的 errcheck 豁免正则多一个反引号**（`"\\.Close\\(\\)` is not checked"`
  vs 真实报文 `` `conn.Close` is not checked ``）→ 整条关闭族豁免**静默失效**。
  **豁免正则必须对着真实报文验一次**，「写了就以为生效」是门禁假红的经典形态。

**判据**：门禁恒红且与你的改动无关时，先问三件事——① 扫描范围是否含非本仓代码
（缓存/生成物/快照）？② 豁免正则**真的匹配得上**实际报文吗？③ 这条门禁的失败形态
是变红还是变绿？**假红是门禁的头号死法**——团队会开始用 nolint 绕它，
**绕过的门禁等于没有门禁**。修门禁比绕过门禁便宜。

## 新增一个 MCP 工具 = 六个钉子点，漏一个就红（2026-10-20 实弹）

在 ask-ops 加一个 `probe_credential` 工具，编译通过、局部测试绿，但**全量门禁
连炸三次**——因为「加一个工具」在本网的契约面是**多点联动**的：

| 钉子点 | 位置 | 漏了会怎样 |
|---|---|---|
| 工具注册 | `tools/servers/<srv>/<srv>.go` 的 `r.Add(...)` | 工具不存在 |
| **描述黄金指纹** | `tools/servers/<srv>/inventory_test.go` 的 `goldenDescFingerprints` | 描述漂移（sha256 逐字比对） |
| **manifest 工具数** | `tools/manifest/manifest_test.go` 的 want 表 | 数量对不上 |
| **selfcheck 工具数** | `tools/selfcheck/selfcheck_test.go` | 同上 |
| **出参 schema 注册表** | `tools/serverkit/registry.go` 的 `outputSchemas` | 声明与实现漂移（注册即 panic） |
| **契约文档** | `tools/docs/contracts/tool-envelope.md` | 文档落后（无门禁，靠自觉） |

**判据**：加工具前先把这张表抄下来逐项改；改完跑 `go test ./tools/...`
（那几个数量/指纹钉子都在 tools 包里，只跑自己那个包的测试会漏）。
描述指纹的正确算法 = `sha256(m.Desc)` 的 hex——**先跑一次测试让它把真值打出来**
（测试会打印「描述指纹漂移: <真值>」），再填进 golden 表，别自己猜。

## 「探活」不是一个概念：端口通 ≠ 凭证可用（2026-10-20 实弹）

凭证平面的「测试」按钮此前复用 `probe_host`（只做 TCP 探活）——于是
**坏私钥 / 错密码 / 错用户名全部报 ok**。运维据此认为机器可采集，真跑诊断才炸。

**假绿比没有这个功能更坏**：没有测试，运维知道「没测过」；假绿，运维知道
「测过了」。

两条纪律：

- **一个能力有多个语义面时，别用弱的那个顶替强的那个**。端口通、认证过、
  命令能跑，是三件事。`probe_host` 答第一问，`probe_credential` 答第二问，
  第三问是执行面。数据工具的预检要**快**（每次调用都跑），所以它必须留在
  弱面；凭证测试要**准**，必须走强面。
- **判据要能区分「我测的东西失败了」与「我没测成」**。`probe_credential` 返
  `staged=false`（凭证没注入本服务）vs `staged=true, authenticated=false`
  （凭证被拒）——前者是运维还没建凭证，后者是凭证坏了，**处置动作完全不同**。
  合成一个布尔值就退化成假绿。

**通用形态**：任何「测试 / 校验 / 探活」入口，若底层只有「连通」这一种判据，
它给出的 ok 必然覆盖不了失败面——**测试按钮的语义宽度必须 ≥ 它承诺的语义**。

## 配置面的「静默丢弃」比报错更贵；白名单要从结构体推导（2026-10-20 实弹）

配置里**拼错的键被静默丢弃**，平台照常启动、照常运行——但那一项根本没生效。
运维看到的是「我明明配了，怎么没用」，日志里一条线索都没有。

**通用判据**：任何「按名字取值」的地方，**取不到时的默认行为**决定了这个系统
是「可诊断」还是「会骗人」。静默兜底（用缺省/跳过/忽略）会把「配错」变成
「没配」，而且**两种状态在界面上长得一模一样**。要么报错，要么至少留一行
可观察的痕迹。

**白名单别手写**：手写白名单与结构体是两套事实源，必然漂移——而漂移方向恰恰
最坏（白名单漏一个键 = 平台起不来，所有配置拒载）。**结构体是唯一事实源，
合法键从它反射推导**，漏键在结构上不可能发生。

**严格模式上线当天就抓出两处历史漂移**（`mcp.k8sgpt` 误写在 mcp 顶层、
`alert.chain_routes` 是已退役功能的残留）——这说明「以为配了、其实没生效」
不是假想，是**存量事实**。因此：仓内全部真实配置文件跑一遍加载的**回归
测试是必须的**（兜住「结构体与真实配置已经漂移」：历史上删掉/改名的键还
留在配置里）。

**自指陷阱**：给顶层类型加 `UnmarshalYAML` 做严格校验时，通用递归里
「自带 Unmarshaler 的类型就跳过」这条规则会把**入口类型自己**跳掉——校验
永远进不去（表现为「测试怎么都拦不住」）。判定要显式排除入口类型。

**⚠️ config 严格模式上游收编的剩余差异（2026-11-06 批次四百九十五定案）**：
core#47（`WithStrict` 拒 `<<` merge key）已修并发 **v0.12.2**（`<<` 放行 +
merge 值按本层类型继续严格递归，比本仓自叉版的「merge 值整段跳过」更严丝合缝）。
**但收编仍不可整体回归**——上游 v0.12.2 仍**不跳过自带 `yaml.Unmarshaler` 的类型**，
而本仓刻意跳（保留 MCPServer/MCPAuth/Duration 的专门错误信息——通用校验先跑会把
「mcp.servers: 未知配置键」降级成通用文案，运维失去专门裁决文本）。差异消解路径：
上游加「跳过 Unmarshaler 类型」的 option（或本仓仍留 UnmarshalYAML 钩子只调上游核心）。
在此之前 `internal/conf/config_strict.go` 自叉版保留，**勿整体删除**。

**drain.Budget 负值（harness#24）已真修，main.go 的 `d < 0 → 0` 仍保留**
（2026-11-06 二次核实：查了 tag、CHANGELOG、上游源码与接线手册；前一次定案「裸关 /
无修复回执 / 无新 tag」与事实不符，已更正）**：**

修复**不是**改 `Budget`，而是新增 `drain.ShutdownBudget`（`d <= 0` 一律归缺省、
返回值恒正）。`Budget` 对负值透传是**刻意契约**（`<0` = 关闭轮排水），把它归一是
更坏的修法——「关闭排水」会被静默翻成「排水 60 秒」，方向由少做变多做。
修复 commit `63a4827` **已随 v0.16.0 发版**：`git tag --contains 63a4827` ⇒ `v0.16.0`，
CHANGELOG 有「修复(drain,ticket)」条目并 `Closes #24`，本仓 `go.mod` 已钉 v0.16.0。

当时真正缺的是**接线面**：上游 `docs/USAGE.md` §3.8.2 的范式只写 `Budget(0)`，
既没提负值语义也没提新函数，于是本仓手写了 `d < 0 → 0`。那段**保留**——
它与 `ShutdownBudget` 行为一致（都取缺省），冗余但无害，且不必依赖上游口径将来怎么变。

⇒ 本仓口径：解析走 `ShutdownBudget`；`Drain` / `DetachCtx` 的实参一律经 `Budget`
（v0.17.0 起 `Budget` 返回命名类型 `DrainBudget`，误喂 `WithTimeout` 是**编译错误**）。
harness#25（ticket 空 Binding）真修（新增 `IssueStrict` 校验三字段非空，本仓 terminal 已换用）。

## 库里的「opt-in 能力」不传 = 静默退化成缺省（2026-10-20 实弹）

`gormx.WithConnectionPool` 是 **opt-in** 的：不传它，库内部
`if cfg.configurePool` 不成立，**一句错都不报**，于是 `database/sql` 的缺省生效
——`MaxOpenConns=0`（不限）。PG 的 `max_connections` 默认 100，多副本下必然打满
→ 全站 `too many clients`（最可能的上线首日事故）。此前本仓调 `gormx.Open`
时**没传这个 option**，池真的一直无上限。

**判据**：接第三方库时，凡是「**不传就静默退化**」的选项，都要在装配点显式
传值，并留一条「**实际生效值**」的日志或断言。缺省值藏在库的深处 = 没人知道
它是什么、也就没人能发现它没生效。

> 侦察报告曾写「全仓 `SetMaxOpenConns` 只出现在 `internal/repo/*_test.go`」——
> 我差点据此判定「已由库兜住」，**实测才发现库内部有、只是本仓没用**。
> 这是「侦察报告的结论必须实测复核」的又一例（见下节）。

**配套**：第三方 API 的参数顺序与标准库相反时（gormx 是
`WithConnectionPool(maxIdle, maxOpen, lifetime)`——**idle 在前**，而
`database/sql` 是 `(maxOpen, maxIdle)`），传反了**不会报错**，只会静默把上限
设成 idle 值。故调用点用变量名写明，别按位置记。

## 拆包的真成本不是搬文件，是它把三件藏起来的东西逼出来（2026-10-20 实弹）

把一个 131 文件的单包拆成 21 个业务域子包（internal/service），机械迁移只占小头。
**真正的成本是拆包会一次性逼出三件单体包里一直藏着的东西**：

1. **循环依赖**：单体包里 A↔B 互相调用是「同一个包内的自由」，拆包后立刻变成
   Go 的 import cycle——编译器直接指出来。实弹暴露两处：`session ↔ approval`
   （事件发布出口 PublishEvent 留在 session 包，approval 反向引用）与
   `session → credential → chain → session`（凭证的 NL 草稿要用链包的纯文本
   工具 StripYAMLFence）。**打破手段是「把横切的东西下沉到公共层」，不是
   「把互相耦合的域合并」**。
2. **测试与实现的隐式耦合**：单体包时代，测试可以随意访问同包私有成员（私有
   字段直构造、私有 helper 跨文件用）——拆包后这些必须显式化。实弹：跨域契约
   锁（锁各域词表/注册表）要留**根包**（根包可 import 各子包）；测试夹具要提取
   到**只依赖 repo/model 的测试专用包**（它若 import 任何子包，子包测试 import
   它就成环）；私有字段直构造要改用导出构造器。
3. **「同一类型」被悄悄改成「两个类型」**：门面若用包装结构体而不是**类型别名**，
   跨包的类型断言会静默失效（方法集/可比较性/可赋值性都可能变）。门面一律用
   `type X = pkg.X`（编译期同一类型）。

**判据**：拆包前先点三笔账——(a) 有没有双向引用 (b) 测试是否直摸私有成员
(c) 有没有跨包消费的词表/注册表。三者都是拆包时要付利息的欠账，**先点出来
比拆完再撞更好**。

## 拆包的依赖方向纪律（2026-10-20 实弹）

- 子包**不得 import 根包**（根包是门面，import 根包 = 循环依赖）。
- 子包之间**直接 import 彼此**，不经门面绕行（门面只对外）。
- 门面只做**再导出**，不做任何逻辑——门面里写逻辑 = 「实现改了、门面没改」的
  静默偏差。
- 跨域公共件下沉到公共层（common 或专用子包），**不要**让 N 个域各自依赖某个
  业务域的私有符号。

## 簇间有类型级强连通分量时，用「契约包声明窄接口」破环（2026-10-20 实弹）

internal/engine/scheduler 拆包（24k 行单包 → 14 簇）撞上的真障碍不是「文件怎么分」，
而是**簇间存在类型级强连通分量**：flow↔dispatch↔plan↔verify↔clarify↔generalist↔adjudicate
互为类型引用。直接一簇一包 = Go import cycle，编译器直接拦死。

**解法（对齐 agent-harness/contract 的形态）**：
1. 跨簇**能力面**用窄接口在契约包声明（消费者侧声明，宿主适配器实现）；
2. 跨簇**数据类型**（Decision / Slots / StepCall / 挂起态词表 / 截断阈值）也住契约包；
3. 各簇**只依赖契约包**，不依赖彼此 → 包级依赖图成 DAG，环被打断在契约层。

三个要点：
- **契约包必须 leaf**（零兄弟子包依赖）——它一旦 import 某个簇，环就绕回来了；
  故要有门禁兜住（`scheduler-contract-leaf`）。
- **窄接口的「窄」是纪律不是形式**：contract.Publisher 只有 Pub / StepFinished /
  Publish / PublishOperationAudited / Gate 五个方法，簇看不到 publisher 的实现。
- **宿主适配器隔开命名空间**：宿主已有公开方法名与契约面同名不同签名时
  （`Deps() Deps` vs `Base.Deps() *Deps`），别改公开 API，写适配器。

**判据**：拆包前先算**簇间类型引用图**（谁在谁的 Core 接口里出现为具体类型），
有环就先建契约包，别急着搬文件——搬了才发现成环，代价是白搬一轮。

## 门禁的判据面写不对 = 规则静默假通过（2026-10-20 实弹补记）

archcheck 的 `include` 是**文件名**模式（`filepath.Match` 匹配 `name`，不是相对路径），
`scope` / `scope_exclude` 是**目录前缀**语义。三者都表达不了「在某目录下但不在该
目录本层」——本轮要给「scheduler 的**子目录**不得 import 根包」写规则时就撞上了：
根包目录下的**外部测试包**（`package scheduler_test`）import 根包是 Go 合法形态，
写成 archcheck 规则会误红 10 个合法外部测试（实测）。

**处置**：判据是「文件位于子目录里」→ 交给**路径感知的脚本**（archcheck 表达不了
的判据就别硬塞进 archcheck）。反之，能精确表达的（契约包 leaf）仍留在 archcheck。
**判据**：选门禁载体前先问「这条规则的判据面是哪一面」——import 路径 / 源码文本 /
**文件所在目录层级**；第三种只有脚本能判。

## 「静态分析报不可达」≠「没人调」：接口派发是盲区（2026-10-20 实弹）

用 `deadcode` 找导出但不可达的函数（31 项），逐项核实后只有 11 项真死代码；
**另外 20 项是接口实现**——agent-harness 契约适配器 4 个（`poolBinder.Tools`、
`mcpToolSet.Names/Invoke`）、agent-memory `store.Store` 7 个
（`FindAtomBySignature`/`SupersedeAtom`/`ListEntities`/`SaveAlias`…）、
repo 记忆层 3 个。这些方法由**上游接口**通过接口派发调用，静态可达性分析
（deadcode）与编译器都看不见——删了就是崩。

**判据**：删任何「不可达」的导出方法前，先问「**它是不是某个接口方法集的一环**」。
查法：去上游包（`store.Store` / `hcontract.Tools`）的方法集里搜这个方法名。
命中 → 必留；没命中 → 再看是不是本仓自己的接口实现（`grep -rn "type .* interface"`）。

**配套**：私有死代码用 `unused` linter 兜（golangci-lint 内置，**本仓此前未启用**——
私有死代码无人拦是老代码堆积的根因之一）；导出死代码无法自动判定，只能人工核实
后再把核实结论记进门禁豁免或删掉。

## 上游 Breaking 变更：读 CHANGELOG 的示例不够，要读真实签名（2026-10-20 实弹）

`oekit/timertask` v0.2.0 把 Redis 后端迁到独立子模块 `timertask/redis`，
其 CHANGELOG 的迁移示例写的是 `timertask.NewRedisBackend(timertask.RedisConfig{...})`
——**这个签名在 v0.1.10 根本不存在**（实际是
`NewRedisBackend(buzType string, client redis.UniversalClient, handler Handler, opts...)`）。
照示例改必然编译失败。

同一份 CHANGELOG 里还有第二处坑：迁移步骤写「import 路径替换即可」，但
`timertask/redis` 是**独立 module**（有自己的 go.mod 与 tag），只改 import 会报
`no required module provides package`；且 `go get ...@redis/v0.2.0` 会被 Go 判为
非法版本串（版本串里不能带 `/`）——正确写法是 `go get github.com/oekit/timertask/redis@v0.2.1`。

**判据**：升级前，对每个要动的模块做三步——
① 读它的 CHANGELOG 找 Breaking 段；② **去 module cache 读被改函数的真实签名**
（`grep -n "func X" <modcache>/<path>@<newver>/*.go`）；③ 确认新 API 的
**获取方式**（独立 module 要显式 require，tag 形式可能是 `subdir/vX.Y.Z`）。

## 升级红利要「按名下账」：我们提的 issue 关闭了，就得去收（2026-11-16 批次五百八十二实弹）

本轮升级 8 个模块（guardx/llm/concurrency/hertz/kitx/pkg/kernel/gopkg），**红利不是版本号，
而是我们此前提的 issue 被上游收掉后留下的接缝**。逐条对账才吃到 4 处：

| 上游已收的本仓提案 | 上游给的东西 | 本仓收编点 |
|---|---|---|
| `gopkg#29` OIDC flow state | `oidc.StateStore` 注入点（Save/Take） | `repo.OidcFlowStore`（DB）+ `WithOidcStateStore`，关掉「A 副本发起、回调落 B」的 Phase③ 缺口 |
| `pkg#515` 最小引用 | `shellx.IsSafeWord`/`QuoteMinimal` | `tools/sshx/ShellQuote` 删自造正则，一行转发 |
| `concurrency#351` 熔断转移 | `WithBreakerStateChangeHandler` | `bianque_llm_breaker_transitions_total{model,from,to}`，补上 half-open 两态 |
| `llm#210` 状态码通道 | 错误链 `HTTPStatusCode() int` | `isThrottled` 加结构化通道（**并集不改文本兜底**） |

**四条可复用判据**：

1. **升级前先查一遍自己提过的 issue 关没关**（memory/台账里都有）。「上游未修 → 挂账」的条目
   在下一次升级时必须重核——挂账不会自己提醒你，而接缝就在那里等着（本轮 4 处全部来自
   既往提案的关闭）。
2. **新通道一律做「并集」，不做「替换」**。`isThrottled` 加结构化状态码时，若写成「状态码非
   429 就否决文本」，等于让一批老形态（无类型错误）静默失去重试——**误判方向决定代价**
   （判瞬态=白等退避，判永久=放弃自愈）。同理 breaker 钩子是**加观测**，不动既有
   `OnModelBreakerOpen` 判定。
3. **上游 tag 也可能不编译**：kernel v0.39.0 的 tag 快照缺字段（上游 #253 自认），消费方
   只能钉 v0.40.0。⇒ 升版第一步永远是 `go build ./...` + `go test ./...`，别信「新版本号」。
4. **跨副本 seam 的接线不做「按副本数分叉」**。OIDC flow state 落 DB 后单机也走 DB——
   若写成「单副本用内存、多副本用 DB」，那条多副本路径永远只有上线当天第一次跑。

**指标标签：键靠禁区清单、值靠封闭词表**（批次五百八十三）。kernel 的
`metrics.SpecSet`（v0.39）能声明维度值域，但 `LabelDim.Values` 是**封闭枚举**（没有
open 域）⇒ 本仓 `model` / `from` / `to` 这类配置驱动的维度声明不了，**整体收编不可行**。
故分工：
- **键**：`internal/metrics/forbidden_labels_test.go` 扫本包源码的
  `NewXxxVec(..., []string{...})` 取键，逐键调上游 `metrics.CheckLabels`
  （kernel issue #178 **已清偿**（2026-11-19 升级时收编）：禁区判据与指标名登记表
  已拆开，宿主指标可复用同一执行体）——键是硬违例，机械可判，判语单源在 kernel；
- **值**：埋点侧用封闭词表收口（`background.go` 的 `intentTargetKind` 只吐
  `self|agent|none`，单测钉住）。

本轮实弹：`bianque_intents_total{target=<agent slug>}` → `{target_kind}`。
**逐专家明细归事件面**（`intent_routed`，控制台路由卡渲染决策树），指标面只留
「直答 vs 派专家」——slug 随专家目录增长，正是 kernel 判死的那类基数。
（值这一面仍无法用上游机制表达——`SpecSet.LabelDim.Values` 是封闭枚举、没有
open 域，`model`/`from`/`to` 这类配置驱动维度声明不了——只能靠宿主词表纪律。）

**门禁红的归属要先分清**：本轮 `make fmt-check` 仓级红 8 个文件，全部来自**并行会话刚提交**
的 `d66cff30..4c824e67`（插件面），与本批无关——本批只核自己改动文件的 gofmt。跨会话共享
工作树时，**先看 `git log` 有没有新提交**，再判断红是不是自己的。

## 从相关推因果：我把「缺失全在点目录下」当成「解压会跳过」，实测推翻（2026-10-20 实弹）

实弹（bianque，2026-10-20）：`go mod verify` 报 6 个模块「dir has been modified」。
我把被报模块与 proxy 官方 zip 逐文件比对，得到：

- **多出 0 个 / 内容不同 0 个**（源码与官方 zip **逐字节一致**）→ **非篡改**，这半句对；
- 缺失的**全部**在点目录下（`.idea/`、`.vscode/`、`.claude/`、`.github/`、`.gitmodules`）。

我从第二条推出「**Go 的 module 解压按 zip 规范跳过隐藏路径**」，并据此写了
「重下修不好（重下还是跳过）」，**结案为恒红**。

**并发会话独立复现，推翻了我的机制**（台账 §8.14.5）：全新缓存
（Go 1.27.1 + goproxy.cn）解出 **78 个文件、含 `.idea/` 与 `.vscode/`**，与 zip
逐文件完全一致 → **Go 不跳过点文件**；工作区缓存那 70 个是**当初 seeding 时就漏了**，
**重下/从 zip 补回即修好**（他们已把隔离缓存修到 `all modules verified`）。

**我的错在哪**：那条相关性与**两个**假设都相容——
(a) 解压跳过隐藏路径；(b) 缓存 seeding 不全。我**没测解压行为就选了 (a)**，
并把「重下修不好」这个**基于假设的结论**写成了结案。**判据面**:「源码逐字节 == 官方 zip」
是对的，**由此推不出「不可修」**——多走了一步。

**配套的精确边界**（他们与我合并后的结论）：

- `go mod verify` **对仓内隔离缓存**（`.gomodcache-mavis`）→ **真绿**，可当门禁用；
- 对**共享多项目缓存**（`/Users/zhangyi/go/pkg/mod`）→ **结构性红**：它扫的是
  **整个缓存**而非本仓依赖集，别仓的传递依赖（ziphash 元数据被裁剪）会报
  「missing ziphash / not a known dependency」——**与本仓无关**。
  故这道门禁**只在仓内隔离缓存下有意义**，别在默认缓存下挂它（否则恒红）。

**判据**：拿到一个「A 恰好都是 B」的现象，**先测 B 的行为本身**，再下机制结论；
两个假设都相容时，**测一下**比**想一下**便宜。结案前问「我这个结论依赖哪个未验证的前提」。

## 门控（leader/单例化）要落在**操作级**，不是循环级（2026-10-20 实弹）

实弹（bianque 控制面 leader 门）：台账把 6 个后台循环列为「该门控的对象」，
逐项核实后发现**清单本身有错**：

- `event-tail` **不该门控**——它不是「全局作业」而是**每副本的 SSE 补灌桥**
  （`eventbus.Hub` 是进程内内存结构，他副本事件靠本副本 tail DB 灌进本地 Hub）。
  门控后非 leader 副本的 SSE 客户端**永远收不到他副本的事件**——门控方向反了，
  是制造空洞不是省资源。
- `knowledge-flywheel` **只门一半**——事件半边消费**本副本** bus 的事件（每副本），
  兜底扫描半边扫全库（全局）。**同一个循环里两者都有**。

**判据**：给一批作业做「单例化/门控」前，先给每个作业分类「**全局 vs 每副本**」
（判据：作业作用的对象是不是**跨副本共享的状态**——全库表/全局游标/全局队列 =
全局；本进程的连接/本进程的事件 = 每副本）。分类错 → 门控方向就错。
**台账给的清单要核实**——台账本身也会把「看起来一样的循环」并列。

## 拆包时类型别名/包装层的归属看**谁消费它**（2026-10-20 实弹）

`Impact`（上游 `oagentkit/skillkit/lineage` 的类型别名）原本写在
`content/lineage.go`，而**消费它的是 expert 域**。留在 content → expert 被迫
依赖 content（而 content 又依赖 expert 的清单 → 成环）。挪到 expert 之后两边
都干净。

**判据**：别名/包装/适配层的归属看**谁消费它**，不看它被写在哪一行。写在哪，
只是当时谁顺手。

## 证据层与渲染层必须分开：截断不能只做在存储层（2026-10-20 实弹）
链 tool 节点此前只把采集原文**截断**（400/600 字符，截断点还常切在 JSON 中间）
后进报告，全文根本没进过库（bq_artifact 0 行）。后果是双重的：报告里的半截
JSON 判断不出哪一项异常；事后无法审计、无法二次分析、无法在专家复核时回看原貌。

- **证据层**（落库）：完整原文。超限要截断，但截断事实得**留痕**（写进
  reason），不能静默丢尾。
- **渲染层**（给人看的那份）：截断形态，形态不变——前端、报告模板、既有断言
  都不受影响。

**判据**：任何「把 X 存下来给人看」的地方，问一句「**原文还在吗**」——
在，就分层（存两份）；不在，你存的是摘要，摘要不能冒充证据。

## 发布物被 tag 移动过 → 校验和失效，且报错不提真正原因（2026-10-19 批次三百五十五实弹）

本仓升 `agent-memory` 时，`go get github.com/yi-nology/agent-memory@v0.2.0` 直接报：

```
go: verifying module: checksum mismatch
	downloaded: h1:xxnIRHol…
	sum.golang.org: h1:XRDUM0Vk…
SECURITY ERROR: This download does NOT match the one reported by the checksum server.
```

**这条报错的字面意思**是「下载到的内容与校验库记录的不一致，可能被篡改」——
指向安全事件。**实际根因是发布物被 tag 移动过**：

- Go 官方代理记录的 v0.2.0 `Origin.Hash` = `2b3ec43`（release 那笔）；
- 而当前 `refs/tags/v0.2.0` 指向 `3d43ac3b`（后一笔 CI 修复）；
- **sumdb 收录的是旧 tag 的内容树**，与现在能下载到的自然对不上。

**定位手法（分三步，每步排除一种可能）**：
1. **比 `/go.mod` 的校验和**——本例两边**一致**（`h1:/hZkR4P6S…`），
   说明 go.mod 没变、**只有内容树变了**（若 go.mod 也不一致，才是 go.mod 被改）；
2. **查官方代理的 `Origin.Hash`**（`curl https://proxy.golang.org/<mod>/@v/<ver>.info`
   → `Origin.Hash`）——它记的是**首次收录时**的 commit，与现在的 tag 不一致即确诊；
3. **比 tag 指向的 commit 与内容树 hash**——确认远端内容没被改（是 tag 移动，不是内容篡改）。

**处置纪律（关键）**：
- **不要动已发布的 tag**。移动已发布 tag 会破坏它自己的校验和——那正是本次的成因，
  治它反而会加重它。要修只能**发新版本**。
- **不要用 `GOPRIVATE`/`GONOSUMDB` 绕过**。绕过后 `go.sum` 里留的是被绕过的状态，
  且**把上游问题转嫁给下游**：本仓 CI 与其他开发者若不带同样的环境变量，会直接构建失败。
- **判据是「下游能按版本号引入」**，不是「本机能编过」。本轮的真验证是：独立目录 +
  官方 sumdb 校验 + **冷缓存** `go get` + 真编译运行通过。

**发版纪律（据此新增）**：
- **tag 一旦推送就不再移动**——它不是 git 的版本号，是**校验和的锚点**。
  要改内容就发新版本号。
- **发版顺序**：`commit → push → 打 tag → push tag`。tag 必须在内容定稿后打，
  且打了就不动。
- **发版后自检要覆盖「校验和这一层」**：CI 里除了「下游能 `go get`」，还要确认
  **sumdb 已收录且与 tag 一致**（`curl https://sum.golang.org/lookup/<mod>@<ver>`）。

### 同一病的第二种形态：第三方仓移动了 tag（2026-10-19 批次三百五十五实弹）

本轮冷缓存验证时又撞上一个 `checksum mismatch`——`github.com/cloudwego/gopkg
v0.2.0`（经 `thriftgo/parser` 进构建面）。**同款病，发生在我们无法控制的
第三方仓**：它的 `v0.2.0` tag 现在指向 `dd4992be`，而官方代理/sumdb 收录时是
`6ce9fd1e`——**上游把已发布的 tag 移了**。

**这行 go.sum 是历史遗留**（本轮没碰它），但它会**阻断冷缓存构建**——即 CI 的
干净环境必红，而本地有缓存时是绿的。**本地绿 ≠ CI 绿**，同一个陷阱的另一种形态。

**修法（不绕过）**：升到上游**没被移动过**的新版本（`gopkg v0.2.1`，其官方代理
`Origin.Hash` 与 tag 一致）——`go get github.com/cloudwego/gopkg@v0.2.1` + tidy。
**注意 `thriftgo` 的 go.mod 仍要求 v0.2.0**：MVS 取「最大」，故 v0.2.1 自动生效，
无需动 thriftgo。

**纪律**：
- **定期跑一次冷缓存构建**（空 `GOMODCACHE` + `GOPROXY=direct`）——它是唯一能
  发现「go.sum 里有失效条目」的手段。本地缓存会把这类问题藏起来。
- 冷缓存构建撞到 mismatch 时，**先查这是不是历史遗留**（`git show <旧commit>:go.sum`
  比对那行在不在）——不是本轮引入的，说明它一直在那里等着 CI 去踩。

apply when: 升任何按版本号引入的外部模块时（报 checksum mismatch 时）；
给本仓或外仓发版时；设计发版流水线时。

## god object 分解：搬实现 ≠ 降数（2026-10-18 批次三百五十一实弹，收官见下节）

`Scheduler` 从 **166 方法降到 49**，跌破 `max_methods_per_type=60` 门禁——**god object
清单已清空**（`make architecture-check` 不再列出任何类型）。前两轮（publisher / flow 两簇）
**已经搬走了实现却把方法数纹丝不动**——因为保留了转发壳
（`func (s *Scheduler) pub(...) { s.publisher().pub(...) }`）。**转发壳照样算
Scheduler 的方法**，簇内边没变短、计数没降、读者还要多跳一层。真正的降数动作是
**改调用点 + 删转发壳**。

**收官那一步（166→49 的关键）**：把所有 core 接口从「每个方法一个壳」改成「索取子结构
访问器」。此前 `flowCore` 声明了 22 个由 Scheduler 实现的方法（`pub` / `pubStepFinished` /
`measurePressure` / `failoverCandidates` / `planAndApprove` / `runVerdictJudge` …），每一个
在宿主上都要一个壳方法；改成 `publisher() *publisher` / `pressure() *pressureMonitor` /
`dispatch() *dispatcher` / `plan() *planner` / `verify() *verifier` / `adjudicate() *adjudicator`
之后，**壳全删、访问器零新增**（它们本来就在）。一条规则消掉 22 个方法。

**簇的形态，按簇外依赖数选**（依赖集由编译器实测得出，不是设计臆测）：
- 簇外依赖 ≤ ~3、且方法体只经 `d()`/`logf()` 取装配 → **内嵌窄接口**，
  `type X struct{ coreInterface }`，方法体逐字不动即可整体迁出（target 14 / pressure 6）。
- 依赖多、或**簇自有状态** → 显式 `c coreInterface` 字段 + 状态一并下沉
  （recovery 簇搬走 `mu`/`cancels`/`bootedAt`；dispatcher 簇搬走 `capMu`/`cap` 能力画像缓存
  ——它们的全部读写者都只服务本簇，留在宿主等于把簇的内部状态暴露给其余方法）。
- **多文件同域的要合簇，不要按文件拆**：clarifier（route/normalize/autonomy/meta_answer/
  conv_mode/chitchat/supervisor/config_guide 八文件）、verifier（postverify/approved_exec/
  goal/chain_eval 四文件）、compactor（compact/report_stream/usage/dialogue 四文件）、
  generalist（flow/handoff 两文件）、dispatcher（dispatch/dispatch_route 两文件）——
  按文件拆会把簇内边变成簇外边。

**现役 14 簇**（方法数）：flowEngine 44 / targetResolver 14 / recovery 14 / clarifier 12 /
verifier 9 / generalist 9 / dispatcher 9 / finalizer 8 / planner 7 / inputQueue 7 /
pressureMonitor 6 / compactor 6 / publisher 5 / adjudicator 5。Scheduler 余下 49 个 =
**26 个对外 API + 14 个子结构访问器 + 9 个装配/日志/状态基建**（`d`/`logf`/`logWarn`/
`instanceID`/`setConfig`/`dropped`/`execTimeout`/`detachTurnCtx`/`dispatchFlow`），
是协调器该有的样子。

**踩过的坑（勿重复）**：
- 批量改接收者时 perl 的 `$in` 状态机在**函数体内嵌套闭包**处会断（`supervisorDecide` 里的
  `parseSupervisorDecision` 是**包级函数以 `*Scheduler` 作参数**，不是方法），漏改的
  `s.` 要靠编译错误逐个捞。
- 改接口声明**不要用跨行正则**（`(?:.*\n)*?` 配 `/^}/` 会把整个文件截断，本轮吃到过
  recovery.go 470→46、finalize.go 340→38 行的教训）。接口块用 Edit 工具改。
- 若 `git checkout` 报 `index.lock: File exists`（并发会话遗留），**别删锁**：用只读的
  `git show HEAD:<path> > <path>` 绕开 index 还原。注意 HEAD 版本可能还是迁移前的旧
  import 路径（`internal/engine/protocol` 等），还原后要补路径改写。

## 判据语义变更：拆完之后，门禁量的已不是「复杂度」（2026-10-20 实测）

**先说结论**：`Scheduler` 拆到 14 个子包后**已经是一个纯 façade**，
而 `max_methods_per_type` 量的**不再是复杂度集中度，是公共 API 表面规模**——
**判据的语义在无人察觉的情况下变了**。这比「阈值该定多少」更要紧。

**实测（2026-10-20，当前工作树）**

| 指标 | `Scheduler` | 对照组 `Runner` / `SessionSvc` / `CredentialSvc` |
|---|---|---|
| 方法数 | **52**（HEAD 51；阈值 60） | 47 / 46 / 42 |
| 其中纯转发壳 | **12**（23%） | **0%** |
| 方法体 ≤140 字符 | **46**（89%） | — |
| 方法体 >400 字符 | **4**（8%） | 13 / 16 / 20 |
| **方法体中位数** | **52 字符** | — |

**方法体中位数 52 字符**是 façade 的签名——一个类型的「方法」平均只有两行。
对照组的转发壳占比是 **0%**、各有 13–20 个 >400 字符的实质方法：**它们是真复杂，
不是 façade**。同时实测**子包对 `*Scheduler` 定义的方法数 = 0**（子包完全不碰宿主
类型，分层是干净的）——**分解质量没问题，是判据看不出这件事**。

**为什么这要紧**：判据自己的注释写「方法数超阈值意味着该类型同时承担了过多关注点」。
**对 façade 这个前提不成立**——它承担了零关注点，方法数 ≈ API 表面规模。
分解之前，方法数是复杂度的**代理量**；分解之后，它变成了另一个量，而判据没有改口。

> **一个门的判据语义在无人察觉的情况下改变，比一个判据错更危险**——
> 因为没人知道它现在到底在护什么了。维护者会以为它还在护「复杂度集中」，
> 实际上它护的是「API 表面规模」。

**上游 issue 已清偿（2026-11-19 核实）**：`yi-nology/agent-harness#13`（god object 判据
区分「转发壳/访问器」与「实质方法」）与 **#14**（泛型实例聚合键）**均已修**，
修复自 kernel v0.10.0 起在版（本仓 v0.49.2 自然含带）——**「上游未修前」的旧口径
已作废**。现判据口径（kernel `godObjects`，`go/ast` 判定）：

- 阈值比的是**实质方法数** = 方法总数 − 转发壳数；转发壳 = 方法体只有一条转发语句
  且剥掉注释与空白后长度 ≤ `forwarding_shell_max_chars`（policy 可选字段，**缺省
  140**——不写即生效，老 policy 无需改动；显式写 0 = 关闭区分、退回旧口径）。
- 报告**同时给出总数与壳数**（`pkg.T (45 个方法 = 7 转发壳 + 38 实质)`）——原始信号不丢。
- 泛型实例按实例报告（`pa.Manager[int]` / `pa.Manager[string]` 各自计数）。

⇒ 现在撞线只剩一种含义：**实质方法数回潮**（拆解欠账或新复杂度堆积），不再有
「façade 被误伤」这一形态。处置纪律随之收敛：

1. 撞线时**先看报告里的壳数**——壳占比高说明 API 表面长大（façade 增厚），先查
   转发壳是不是该用访问器替代（见上节「用访问器替代逐方法转发壳」）；
2. **仍不要靠「把簇合回去」或「调高阈值」解**——前者撤销正确重构，后者放弃判据；
3. **判据形态变更时必须同步本节**——本节是门禁语义变更的唯一记录面。

**附**：上游 `godObjects` 已从逐行正则升级到 **`go/ast`**（#13 修法的一部分——
「一个函数体是不是只有一条转发语句」是结构性问题，只有语法树能判）。
本仓侧可复用的判据已在上表。
**增长曲线**（本日实测，别再按「每簇加若干方法」估）：6 个新簇的拆包只让方法数
49 → 51（≈+0.33/簇）——因为严格遵守了「用访问器替代逐方法转发壳」的纪律。

## 并行会话与本地 replace 目录（2026-10-18 批次三百五十二实弹，**该 replace 已撤除**）

> **现状（2026-10-21 核实）**：本仓 `go.mod` **无任何 replace 段**（`964a371c`
> 已撤除那行本地路径替换）。⇒ 下面这段是**历史实况**：教训仍然有效，但
> 「本仓有一行 replace」这句话**已不成立**——照着它去改依赖会做错事。

**历史实况**：当时 `go.mod` 有一行 `replace github.com/yi-nology/agent-harness => ../agent-harness`，
**指向的是工作树不是发布版本**。这意味着：

- **对方一改 `../agent-harness/go.mod`，本仓立刻变成「go.mod 需要更新」**，
  `go build` 直接报 `updates to go.mod needed; to update it: go mod tidy`——
  报错信息完全不提真正原因（是本地依赖地板抬高，不是本仓漏了 require）。
- 实弹一轮内被抬高 **两轮**：先 mcpkit v0.2.1→v0.4.0 / runtime v0.3.1→v0.4.0 /
  toolgate v0.2.1→v0.6.1 / concurrency v0.15.0→v0.16.0，稍后又是 oekit/middleware
  v0.10.0→v0.11.0 / oekit/core v0.8.0→v0.9.0。
- **解法固定**：`GOPROXY=direct go build -mod=mod ./...` 精确同步（**不要 tidy**，见上），
  然后验证 `go build ./...` 与 `(cd tools && go build ./...)` 都能在 `GOPROXY=off` 下通过——
  e2e 脚本会把 `tools/` 单独构建一遍，主模块绿不代表它绿。
- **e2e 必须最后跑**：对方中途再抬一次版本，e2e 会在某个重建步骤以
  `module lookup disabled by GOPROXY=off` 断掉（症状看着像脚本 bug，实际是依赖没预取）。
- 反过来（**replace 时期**），本仓任何 `replace`/依赖面变更也会打断对方——**改依赖前先看 `../agent-harness`
  的 `git status`**，它有未提交改动就说明对方正在发版中，此时别在本仓做依赖面实验。

## HEAD 独立构建：工作树绿 ≠ HEAD 绿（2026-10-19 实测，**已恢复**）

**先说结论**：本仓 HEAD 曾在 2026-10-19 **单独 checkout 出来编译不过**（工作树才绿），
**已于同日修复**——`7620f504` 把往届会话的在制品补提交后，干净 worktree 单独
checkout HEAD = build 0 + 全量 go test exit 0 + archcheck 10/10。

**当时的两处成因（都属往届会话的在制品，不是回归）**，现均已闭合：

1. `internal/engine/scheduler`：god object 分解（批次三百五十一）新增的
   `flow_engine.go` / `contract_adapter.go` 等文件**未提交**，而已跟踪的
   `model_profile.go` / `usage.go` 引用它们 → `undefined: flowEngine`。
   **已随 `7620f504` 落定**。
2. `internal/service` 四处 `github.com/oekit/pkg/uidgen` 旧导入路径：
   `oekit/pkg` v0.15.1 里 uidgen 已迁到该模块的 `kitx/uidgen` 子目录，旧路径在
   这个版本**不存在**。**已于 2026-10-19 修掉并提交**（129c6c03，每文件一行 import）。

**教训仍然有效**：工作树绿**不能**证明 HEAD 绿——并行会话的在制品就躺在工作树里，
没提交的部分 HEAD 看不到。**怎么验 HEAD 到底能不能独立构建**（不要只在工作树里 build）：

```bash
# worktree 放哪都行（当前 go.mod 无 replace ⇒ 无相对路径解析约束；
# 历史上因为 replace ../agent-harness 相对解析，才必须与本仓同父目录）
git worktree add ~/my_project/bianque/worktrees/bq-verify HEAD
cd ~/my_project/bianque/worktrees/bq-verify && GOFLAGS=-mod=mod GOPROXY=off CGO_ENABLED=0 \
  GOMODCACHE=~/my_project/bianque/bianque-service/.gomodcache-mavis go build ./...
```

**提交纪律（更严了一档）**：本仓长期有**并行会话的未提交在制品**。提交时
**只 `git add <具体路径>`**，且**默认不提交它们**——那是并行会话的活，卷进来会把
半成品固化进历史。**判据是修改时刻，不是目录也不是文件类型**：最近若干分钟被动过的
文件=在途，不提交。但要**逐个验证排除后是否仍能编译**——若某文件与前序在制品
**同文件不可分**（本轮 `dispatch.go` 即如此：既有前序下沉改动、又有对方新改造，
排除它整个提交集编译不过），则**按当前绿树状态纳入**并在提交信息里写明理由。



## 编排内核外仓：agent-harness（2026-10-17 起；**2026-11-11 起 module path = goagent-kernel**）

- **存在独立仓**（module path 迁移链：`git.enjoye.top/enjoydream/agent-harness`
  →（2026-10-18）`github.com/yi-nology/agent-harness` →（**2026-11-11，v0.31.0**）
  **`github.com/yi-nology/goagent-kernel`**——GitHub 仓名同步改名（issues/PR 随仓
  转移、旧 URL 重定向），**API 逐字不变**，下游机械替换 import + `go mod tidy`
  即可（上游 CHANGELOG 明示）；go 指令安全地板随之抬到 **1.27.4**。
  ⚠️ 改名迁移的实操纪律（与 2026-10-18 那次同款）：本仓 require 与**全部 import**
  须同批跟改，`docs/architecture-policy.yaml` 的 `ext:github.com/yi-nology/agent-harness`
  **9 处 ext 前缀声明**也要换——ext 是前缀匹配，不换 = 依赖边声明失配 ⇒ archcheck 红；
  否则断供报 `no required module provides package .../eventbus`。
  **历史条目里旧名不改写**（与上游 CHANGELOG 同纪律）：AGENTS.md/BATCHES.md 的历史
  记录与 issue 链接（`yi-nology/agent-harness#NN`）保留旧名——GitHub 重定向兜住；
  门禁规则 ID（`harness-*`）是内部标识符不在更名范围：
  编排内核的通用机制面已从本仓下沉——`protocol` / `eventbus` / `spill` / `pii` /
  `netguard` / `statemachine` / `policy` / `dispatch`（L1 整包搬）+ `ptc` /
  `watchdog` / `delta` / `pending` / `reminder` / `drain`（L2 逐能力抽）。
  **改这些能力必须去 ../goagent-kernel 改**（本地 checkout 已随仓改名，2026-11-11 批次五百六十四），
  本仓只剩适配层（`internal/engine/dispatch/guard.go`、
  `internal/engine/scheduler/harness_facade.go`）。
- **引入方式：版本化引入、零 replace**（⚠️ 2026-10-21 核实：本仓 `go.mod`
  **已无任何 replace 段**——`964a371c`（2026-09-10）撤除了那行本地路径替换）。
  **升级依赖一律用真实发布 tag + `go get` + `go mod tidy`，不再使用任何 replace**：
  ① 本地路径替换（`=> ../邻仓`）让**拿到仓就构建不了**（邻仓不在位即断供）；
  ② 固定版本替换（`=> <mod> <ver>`）让依赖图里的版本**变成假的**
  （`go list -m` 读到的不是真地板，审计与门禁都被骗）。
  ⇒ 顺带自查「replace 的等价物」：`go.work`（workspace 覆盖）、blank-import
  版本钉子文件、`GOFLAGS`/`GOPRIVATE` 残留——它们一样会替人做版本决策。
- **拆分的完整设计与验证口径见 `../goagent-kernel/docs/SPLIT_PLAN.md`**，含一条
  关键结论：L2 机械抽取止于「编排状态模型归谁」——`model.Session` 37 字段带
  `Host`/`Cluster`/`TargetPending`/`Entry`/`PolicyMode` 等纯运维域语义，
  **只要它是宿主资产，环节执行机制就不可能下沉**。继续 L2 前先定编排状态契约。
- **门禁新增 god object 判据**：`docs/architecture-policy.yaml` 的
  `thresholds.max_methods_per_type`（当前 60，`god_object_scan_roots` 排除
  hz 生成码——`biz/` 里单个 client 接口就挂 190 方法，不排除真信号会被淹没）。
  `Scheduler` 是手写码唯一超限类型（165 方法），由 `make architecture-check` 持续监控。
- **判死清单复审批次 587（2026-11-16）**：51 包全量逐条核实，证据表见
  `docs/KERNEL_DEATHLIST_REVIEW_20261116.md`。**三条判死理由已订正**：
  ①`taskboard`/`worker`/`controlplane` 的「本仓无跨进程任务板」**不成立**（会话派发面
  就是任务板，仍不接但换成租约语义/任务形状差异，且留「派发面迁 worker.Loop」待拍板）；
  ②`skilldisclose` 不是「没需求」而是已有 `skill_budget.go`，增量只值数百篇规模；
  ③`sideeffect` 与 `internal/effects` 的保证方向相反（at-most-once vs at-least-once）。
  **复审方法**：判死理由必须写成**可证伪的句子**（「本仓没有 X」「X 与本仓语义相反」），
  复审时逐句找反例；「重复实现」类判据要读**保证强度**，不只读功能名。
- **批 588 迁移判定（2026-11-16，用户令「可以重构逻辑 进行迁移到 goagent-kernel」）**：
  - **派发面不迁 `worker.Loop`**：本仓的「任务」= 会话行，**一次认领后立即进 running、
    终态写有状态 CAS、永不被重新认领** ⇒ kernel 的 lease/fence 要防的那个竞态
    （租约到期被接管后旧持有者仍写）**在本仓不存在**；等价物是实例心跳
    （`bq_instance_heartbeat` + recovery 宽限窗），已有。硬迁会引入「租约到期要续期」
    这个**新**失败面，还要把 `taskboard.Task` 撑成 37 字段会话行。
  - **迁的是跨副本并发配额**（`scheduling.QuotaStore`）：`runner/spawn_capacity.go`
    头注自己写着「跨副本是另一层问题，明写不做」——本轮补上：
    `repo.QuotaStore`（账本 + **凭令牌归还** + 过期租约惰性 sweep）+
    `generalist.spawn_quota_global`（**缺省关**，不改变既有行为）。账本故障
    **fail-open**（本地闸仍生效）+ 指标 `bianque_spawn_quota_errors_total` + 日志：
    拒绝一切 spawn 会把一次 DB 抖动放大成「所有专家派工全挂」。
  - **判据（可复用）**：判断「该不该迁某机制」看的不是**形状像不像**，而是
    **「kernel 那个机制要防的竞态/失效在我们这里存不存在」**。形状同构但竞态不存在
    ⇒ 迁进来只会加失败面（lease/续期/令牌都是新的可坏零件）。
  - **已启用（批 589）**：`etc/config-cluster.yaml` / `config-cluster-a` / `config-cluster-b`
    三份**入库**的多副本配置已置 `generalist.spawn_quota_global: true`；`config-cluster-x7/y7`
    是 gitignore 的**环境私有**配置，同样已置。**单机配置刻意不开**（local/real/
    k8s-standalone 都是单副本——没有「合计超卖」问题，开着只是每次 spawn 多两次 DB 往返）。
    装配可断言：`runner.SpawnQuotaEnabled()` + `TestWithSpawnQuotaWiring`
    （**「配了」≠「生效了」**：装配期 EnsureLimit 失败会退回进程内闸，只看配置看不出来）。
- **批 590 内核升级 v0.40.0→v0.41.0 + 关机判定收编 bashguard（2026-11-17）**：
  - **版本面**：kernel v0.41.0（连带 guardx v0.28.0 / concurrency v0.38.1）。
    v0.41.0 的新能力 `backend.Job.ExecSpec/JudgeExec`（作业声明 → `sandbox.Spec`，
    容器硬约束判据：镜像 digest/挂载白名单/控制面 socket/只读 rootfs…）在本仓
    **无消费面**——`run_program` 唯一后端是进程内 goja（LevelProcess），不跑容器。
    记录为「无消费面」，**不是**「已收编」。
  - **真红利在 `tools/bashguard` 的 AST 面**（本仓早已 pin tools v0.15.0，机制一直
    没接）：`screenShutdown` 原是自造「拆段 + 段首锚定前缀正则」，包装器一叠就
    看不见内核 ⇒ **八族全漏**：`sudo -u root shutdown`（带值旗）/`setsid reboot`/
    `env -i reboot`/`bash -c 'shutdown'`/`su -c "reboot"`/`eval reboot`/
    `FOO=1 reboot`/`systemctl --no-wall poweroff`。现改 `bashguard.Analyze`
    （AST/引号/包装剥壳单源）+ 本仓策略表；`Unevaluated` 时回落旧文本兜底
    （「判不动」≠「判净」，与 dispatchErrorClass 同款两层纪律）。
  - **两条踩坑（勿重复）**：
    ① **上游 `Destructive` 是「二次确认」语义，不是「硬拒」**：整表收进来会把
       `rm -rf /tmp/x`、`chmod -R <dir>` 这类合法运维动作直接拒掉 ⇒ 只挑
       「关机/重启/换内核族 + 在别处执行包装器」条目，**策略值仍宿主定**。
    ② **未登记命令会走「内核兜底」扫参数**：`last reboot`、`man reboot`、
       `rpm -qf /sbin/reboot`、`ausearch -m reboot` 会被误判成动作——而
       `last reboot` 恰是重启事件后的**标准诊断**。修法=登记「参数检视器」
       （`shutdownInspectors`：token 是参数不是命令）；新误报按同一判据追加。
       `command -v reboot` 是上游 **Wrapper 语义的有意多报**（`command reboot`
       真会执行），本仓接受，等价诊断用 `which`/`type`（已放行，用例钉住）。
  - **⚠️ 前提订正（批 591 实读）**：上文「guardx rbac 未收编」是**错的**——矩阵
    内核（`gxrbac.Matrix` 的 `Can`/`ReadOnly`）**批次五百六十九就已收编**
    （`internal/auth/rbac.go` 的 `rolePermissions` 就是 `rbac.Matrix`，词表 27 条
    早已按域分好）。当时唯一没接的是上游 **`Matrix.Lint`**（见下一条）。
- **批 591：rbaccheck 的矩阵语义判据切到上游 `Matrix.Lint`（2026-11-17）**：
  - 切过去的两条：单调性（`Order=admin>user>viewer`，anonymous 不可比不入链）、
    矩阵角色词表闭合的「出现词表外角色」侧（`Roles=4 档`）。判据 ID
    （`rbac-matrix-non-monotonic` / `rbac-role-vocab-drift`）**保持不变**，
    Finding→Violation 的渲染映射在 rbaccheck。上游 `Finding` 不带位置，契约行号
    由声明面回填。
  - **留在宿主的三条**（上游表达不了，因为它比对的是声明面而不是矩阵）：
    消费点（需 file:line 定位）、矩阵**缺**角色、anonymous 不可指派 / 可授予档位
    校验；外加 `basic` 判据 5/6/7（裸角色比较、管理伞例外、队内角色登记）。
  - **发现一条按构造恒绿的判据**：`rbac-permission-orphaned`（能力词无人持有）——
    admin 行 = `matrixOf(allPermissions...)`，而 `AllPermissions()` 返回的正是
    同一份全集 ⇒ 声明面每条都天然被 admin 持有，这条今天**量不到东西**。
    它的价值只在「admin 不再是全集」那天（按域下放/新增独立档位）才兑现；
    **别把它当成在护装饰词**——装饰词由判据 1（消费点）护。已在代码注释就地写明。
  - 反向验证：给 viewer 塞 `settings.write` ⇒ `non-monotonic` 红；矩阵塞
    `superuser` 角色 ⇒ `role-vocab-drift` 红；两者还原后复绿。
- **批 596：内核升级 v0.41.0→v0.43.0 + 配额租约语义 + 终态事件 Outbox（2026-11-17）**：
  - **版本面**：v0.42/v0.43 区间无依赖地板变更；唯一编译破口 =
    `scheduling.QuotaStore` 三新方法（`ReserveLease`/`Reclaim`/`SweepExpired`，
    内核 issue #267——本仓 `repo.QuotaStore` 是实现方）。`finalize.Route` 是变参
    （`Route(ctx, userCancel ...error)`）、哨兵统一为 `contract.ErrUserCancelled`
    别名，**都不破编译**；本仓取消哨兵就是内核单源，`==` 判定无需改写。
  - **配额租约语义**（收编 #267）：`Reclaim` 三判据（已到期 + 关联任务租约经
    `TaskLeaseOracle` 确认失效 + DELETE RETURNING 认领；判定面在存储事务**外**，
    AGENTS「持锁不调回调」同款）；`SweepExpired` **显式排除不限期租约**
   （`Until` 零值——SQLite 文本比较里零值会小于 now，不排除就被误回收，这是
    「零值=永不回收」契约在存储层的落地形态）；`WithQuotaLeaseOracle` 接缝保留
    但本期不注入——spawn 槽位无任务租约，TaskID 留空=只按 TTL 回收（如实声明）。
  - **升级回归三处（均为上游有意变更，宿主侧配套）**：
    ① **pii#295 未登记形状 fail-closed**：`pii.ApplyValue` 只对登记形状逐值脱敏，
    命名类型（`contract.Slots`、`[]contract.TraceNode`）整段 `"[redacted]"`。
    宿主配套 = `internal/redact.NormalizePayload`（结构体走 JSON 往返展开——正是
    载荷落库形态；命名 map/slice 按底层种类展开），在 publish 与 service/common
    两条脱敏入口**之前**归一。归一化**不放松**脱敏（每字符串真过规则），但注意
    它也顺带让 `redact.RedactKeys`/`logredact` 多看见一层嵌套（旧行为是跳过）。
    ② **pii#297 身份证打码**「前4+12星+后2」→「前4+14星」（尾部不再保留，更严）；
    钉形态的用例随上游口径更新。
    ③ **severity 词表外值 rank=6**（高于 critical，#324）：任何「拿 rank 做
    钳位/比较」的宿主点必须加 `IsSeverityValid` 前置，否则「读不懂」被静默
    改写成 medium（替没做过的判断签字）。本仓落点=`adjudicate.ApplyDisputeCap`。
  - **deadline.Begin 三态**（#318）：返回值从 bool 改 `Constraint`（off/active/
    expired）——「关闭直通」与「受约束」不再同为 false；宿主判「本轮过期」
    只认 `.Expired()`。误用 bool 会把关闭模式的每一轮判成 timed_out。
  - **终态事件 Outbox**（`reconcile.FinalizeStore` #272，独立提交）：堵
    「终态已落库、事件永久缺失」。存储侧 `bq_finalize_outbox`（EventID 稳定幂等键）
    + `repo.FinalizeSessionStatus`（条件迁移+Outbox 行同事务；Outbox 写失败⇒状态
    回滚）+ `ReopenSessionDroppingFinalize`（接管撤回未投递事件）；发布侧
    `publish.PubErr` + `RedactPayload` 单源（Outbox 是持久留存面，**不得**绕过
    bq_event 脱敏管道）；收尾面 `convergeTerminalEvent` 四条终态路径收口
    （needs_review 判定前移：判据改「结算前非 succeeded 即存疑」，与旧口径集合
    恒等）；恢复循环每轮开始幂等补做。**刻意不接线**：`FinalizeBudgetExhausted`
    （自带事件语义）与 `RecoverPanic`——挂账留专项。
  - **archcheck 自校验门禁**（v0.43 新增 `harness-policy-self-check`）：每条正则
    备选分支必须有 `want: hit` 样例钉住——**升级内核必跑**
    `make architecture-check`（本轮 42 条缺样例当场被抓）。样例怎么写：`/` 支
    用子包形态、`$` 支用恰好根包形态；公因子分解支（如 `a(?:gents|uth|ccesslog)`）
    被父支遮住时只报父支，父支补齐后**内层支会继续报**——逐支补齐到绿。
  - **两条环境坑（复用）**：`go mod download all` 会**灌肥 go.sum**（30+ 行传递
    哈希）⇒ 缓存重灌后 `git restore go.sum` + `tidy -diff` 复验；并行会话清共享
    缓存后 `go: downloading` 全量重灌即可自愈（别慌，构建错误全是缓存噪声）。
- **批 606：内核升级 v0.46.1→v0.48.0 + family_exclude 强制迁移（2026-11-18）**：
  - **版本面**：差量薄——v0.47.0 = 词表门禁第十四阶段（族归属改「各表/各条目声明
    前缀 + 最长匹配前缀优先」派生，**`family_exclude` 废弃且自校验阻断**）+ 第十五
    阶段 ledgercheck（内核内部）；v0.48.0 = examples/sqlitestore 参考实现 + 部署矩阵
    转 available，**宿主零消费面**（如实记「无红利」，不当「已收编」凑数）。依赖地板
    零变更。
  - **唯一强制项 = family_exclude 迁移**：`DiagSeverity*` 改由 not_registered 条目
    声明 `pkg + prefixes: [BqSeverity, DiagSeverity]` 持有（最长前缀天然压过 DiagCodes
    的 Diag 族声明）——一个条目同时承接批 603 判死条目与原豁免。判据：升级 v0.47+
    前先 grep policy 的 `family_exclude`，有即同步迁移，否则 archcheck 必红。
  - **反向验证**：塞回 family_exclude ⇒ `word_table_family_exclude_stale`（前缀在
    族里一个常量都匹配不到 = 归属已移走）+ `policy_self_check` 废弃阻断双红，还原
    复绿。
  - **两条坑（勿重复）**：① policy YAML 散文里嵌 ASCII `key: value`（冒号+空格）=
    YAML 键语法 ⇒ 解析炸「mapping values not allowed」——policy 的 reason/desc 散文
    禁裸 ASCII 冒号，要写就整行加引号；② **后台套件运行期间不得动工作树**（stash/
    checkout/编辑全禁）——TestUpstreamRunClean 的 22s 窗口吃到 stash 态出假红，
    与 AGENTS「别在脚本运行期间编辑它」同族：stash 也是编辑。
- **批 638：内核 v0.49.3→v0.51.0 + oekit 全族升级（2026-11-21）**：
  - **内核无宿主红利（如实记）**：v0.50.0 全是 `examples/sqliteadapter`+`pgstore`+
    `cmd/storagecheck`，v0.50.1/v0.50.2 纯文档，v0.51.0 是 examples 与内核内部门禁
    （goroutine join 规则、storagecheck F1–F5/W1–W3）⇒ **宿主零消费面**；下游唯一
    可感的行为面变更在 examples 的 PG 快照溢出守卫（宿主不 import examples）。
    「examples/cmd 只增」的版本不要当红利，也不要去接它的参考实现。
  - **thrift 0.13→0.25 挂账（勿重复试）**：thrift v0.14+ 的 Go `TProtocol` 全方法
    加了 `context.Context`，而 **thriftgo v0.4.5（当前最新 tag）的生成模板仍产
    pre-ctx 调用**（`iprot.ReadStructBegin()`）⇒ 全量 `biz/model/*` 编译红。这不是
    「改几行」的问题：生成件禁手编（IDL 单一事实源），换生成器才有解。⇒ 升
    apache/thrift 前先查 thriftgo 模板是否已支持 ctx 模式；未支持就钉 0.13。
  - **oekit 族的红利是「零依赖新原语」，按 1:1 收编、各带可编译变异**：
    `timex.SleepContext`（repo 的 retryMigrate）、`contextx.OrBackground`（agents 的
    nil ctx 兜底）、`pathx.JoinURL`（deploy 探针 URL 四处）——三处都做了
    「去掉这层语义 ⇒ 对应用例红」的反向验证。**判据面**：新原语只收编语义逐字
    等价的点；`errors.RecoverTo`（recover 点都要自定义降级载荷）、
    `stringx.RandomToken`（上游返回 error，宿主签名无 error）、
    `container.VersionedCell`（宿主 atomic.Pointer 不发布代次）均**不 1:1 ⇒ 不收**。
  - **自动受益的真修复**（不改宿主代码，但值得记）：timertask#279 requeueClaim
    canonicalMember（redis 集群后端「同拍重发=双跑」）；pkg cache.Checker nil-ctx。
    **无触点的行为变更**：middleware `Fail` 的 ErrNoInstances 码 503→50300（本仓零
    用法）、kitx JTI 回读删除（无 jti）、hertz govhertz 限流信封（不用 governance）、
    gormx MySQL 构造护栏（只用 pg/sqlite）——核对完写清「无触点」，别当已验收。
  - **顺带修了 HEAD 存量红**：批 626 把 `UserAssetToggle` 加进 `migrateAll` 却漏进
    `internal/model/tables_test.go` 的 `registrations` ⇒ **HEAD 的全量 go test 恒红
    两条**（工作树绿不等于 HEAD 绿的老病）。⇒ 每次批次收尾跑「全量」而不是「定向」，
    并先分辨红是不是自己引入的（`git show HEAD:<file>` 比名单）。
- **已勘察但刻意不引的 4 个包（2026-10-18 批次三百四十六起，勿重复调研）**：
  > **⚠️ 计数订正（2026-10-22 实测重数）**：harness 的包数与本仓引用数都变了，
  > 原标题「5 个」与正文「4 个」都已作废——**当前口径**：harness 登记 **29 个**模块
  > （`agent-harness/architecture-policy.yaml` 的 `modules` 段），本仓生产代码引用
  > **18 个**（其中 `archcheck` 是门禁执行体、非运行时 ⇒ 运行时 **17 个**）。
  > 引用数按 import 路径逐包统计（生产代码，排除 `_test.go`）；
  > **统计时务必排除仓内模块缓存目录**（`.gomodcache-mavis/` 等）——缓存里是 harness
  > 自己的源码，它的 import 会把计数**整体抬高**（本轮就踩过一次：`grep -rho`
  > 不带文件名，过滤失效，读到的是缓存而非本仓）。
  > 已勘察且判定**不引**的实为 **4 个**（`budget`/`offload`/`tooldisclose`/`checkpoint`）——
  > 它们**不是本仓的重复实现，而是尚未激活的新能力**，硬引会让代码更复杂而非更简单。
  > 逐条理由：
  - `tooldisclose`：与本仓重叠面仅 `dedupTools` 一个 12 行去重函数，且 Catalog 存纯
    数据、去重对象是活 `tool.BaseTool`，换不掉；渐进披露要新增失败模式与 prompt 纪律。
  - `budget`：唯一真重叠是 `pressure.go` 的窗口/压力判定，但 `Classify` 与本仓三处
    **语义相反**（`capacity<=0` 判 Critical vs 本仓关闭、85% 一档 vs 75/90 两档、
    `Report` 拒绝 provider 回填 vs 本仓「取大」）——属行为变更，不是重构。
  - `toolfail`：**判定面已改（批次三百五十四更正）**。旧结论说它「吃错误字符串」
    ——那是 **v0.2.0 之前**的形态。v0.3.2 的 `toolfail.Classify` **全程走 error 链**
    （`errors.As` 取链上 `*Failure` / 错误自报 `Retryable`，`errors.Is` 查哨兵集），
    **零文本匹配**，正是本仓需要的形态。本轮已接：**`dispatchErrorClass` 改为
    error 链优先、文本兜底**（链上判不出才回落旧文本逻辑）。**业务失败面仍不落
    toolfail**（`errorAsObservation` 的降级语义必须保留，见上），接的只是
    **改派分类**这一个消费点。
  - `offload`：附件 consumed 一次性语义已实现等效卸载（批次二百八十一已定性），落点要
    等多模态图片进上下文那天。
  - `checkpoint`：**仍不接，但原理由之一已失效（2026-10-23 订正）**。
    ⚠️ **订正**：原记「本仓链是**含并行分支的 DAG**，`BuildPlan` 的「线性连续前缀
    可信」模型不成立」——**这一条已解除**：harness PR #20 给 `StepDef` 加了依赖声明
    （`DependsOn` / `Isolated`），`BuildPlan` 的可信边界从「连续已完成前缀」推广为
    **按依赖判定** ⇒ 并行分支（含乱序完成的 fan-out）现在有判据了
    （**零值语义与旧口径逐字不变**）。
    ⇒ **剩下的不接理由只有一条**：恢复语义相反——本仓 deny-by-default（重跑会产生
    重复环节与二次审批），`BuildPlan` 立论是「续跑而非重放」。这是**定位差异，
    不是能力缺口**，别再当缺口重复调研。
  - 但**判定式可以单独借**：`AnomalyDoneNotInGraph`（已完成项不在图内）已落地到
    `chain_resume.go` 的陈旧锚点裁剪，复用本仓既有的 `walkChainPaths` 走全量 path。
- **harness 新增 4 个包，已勘察（2026-10-22 定案，harness v0.9.0–v0.11.0 新增）**：
  > 逐条对位结论见下。**接与不接都有依据**，别再重复调研。
  - `retryplan`：**不接**（重复实现）。本仓 `runWithProtocolRetry` 已实现同一判定
    ——「变更类工具已被调用 ⇒ 跳过整体重试（防副作用重复）」，且其变更类工具判定内核
    **已消费上游 `agentrun` 的单源实现**（`IsMutatingTool` + `MutatingVerbs` +
    `SideEffectTracker`，agentrun v0.9.4 起）。`retryplan` 的三档路径里
    `PathReplayed`（走幂等键重放）需要 `sideeffect`，本仓尚无幂等键机制 ⇒ 那条路
    对本仓也不存在 ⇒ **增量为零**。
  - `sidetest`：**随 `sideeffect` 一并定**（它是 `sideeffect.Store` 的验收面，
    本仓不实现 `sideeffect` 就没有可验收的对象）。
  - `sideeffect`：**待需求触发**（机制面已就绪，本仓无缺口之外的阻碍）。
    **判据精确化（批 587）**：原写「本仓无通用幂等机制」不够准——本仓有
    `internal/effects`（统一副作用队列），不变量是「同一 `(kind,key)` 恒一行，重入=替换
    payload 并立即到期」。但它是 **at-least-once 投递**（保证最终送达，重复由消费方幂等），
    而 `sideeffect.Store` 是 **at-most-once**（幂等键 + 租约 + 结果已知/未知态，未知态须对账）。
    **两种保证方向相反**：对外通知/回写重复一次无害，而「重复执行变更命令」不可接受。
    ⇒ 本仓用 `effects` 走通知、用「变更后不重试」规避重复施加，是**各自正确的选择**。
    触发条件不变：出现「变更已落地但需要安全重跑」的实弹需求；届时
    `sideeffect` + `sidetest` + `retryplan` 三件配套接入。
  - `gatecheck`：**当前形态不接**（冗余）。查证结论：本仓 `run_program` 走
    `sandbox.Execute`（档位下限与预算可兑现性由此强制），**审批门那一层也已有着落**——
    程序**内部**的每次绑定调用都逐笔过审计门（工具表快照取自已包装的审计门工具，
    见 `runner.go` 的 `ptcTableFrom(tools)`）。故联合判据的两层各有归属：
    「档位不足不降级」由登记簿强制，「要不要人审」由工具层逐笔审。
    ⇒ 再叠 `gatecheck` 只会**重复审批**（同一个问题问两次）。
    ⇒ 它的增量出现在两个**本仓当前没有**的场景：① 程序执行要求**强于进程级**的档位
    （此时「档位不足 ⇒ 不必问人、直接拒绝」这条次序纪律才有意义）；② 执行**不来自工具调用**
    （后台/定时/API 触发）。那时再接。接线形态见 harness 的 `docs/USAGE.md` §3.11；
    注意**登记簿要分两个**：真后端进内层登记簿（供 `Check` 判「环境能否满足档位/预算」），
    受管版单独进执行用登记簿——两者混在一个登记簿里，`Resolve` 会按「选最弱满足者」
    先挑中真后端，**受管版永远轮不到**（判据被绕过）。
  - `ptc` 的**未受管逃逸口**（内核 v0.32.0 起 PTC 缺省即拒：装了工具绑定却没装
    判定环 ⇒ 拒绝执行，`ErrorKind=unmanaged`）：本仓走**逃逸口**
    （`ptc.Provider.AllowUnmanaged`）而不是第二套 `invoke.Stage` 判定环。
    理由同上（叠上去是重复审批），另加两条硬伤：① 上游 `policy.Stage` 的 op 是
    **模板**——`Type/Mode/Risk/Mutating` 在装配期固化，只有 `Tool` 每次由链上的
    实际调用覆盖 ⇒ 一条 stage 服务不了一批「变更性不同」的工具；② 它的裁决映射里
    `VerdictNeedHuman` 是**直接拒绝**（判定环没有请人的通道），装上之后 confirm 档
    的变更调用会变成「程序失败」而不是「挂起等人审」。
    ⇒ **逃逸口不是常量**：它的值取自 ctx 标记（审计门在场才打），审计门缺席时
    内核按「有绑定无判定环」拒绝执行（fail-closed），不静默跑一次没人审的批量调用。
    声明点**单点收口**在 `internal/engine/tools/ptc_escape.go`，取舍与依据见同目录
    `ptc_escape.go` 的文件头；因内核的逃逸门禁按「字段出现」判生产代码，本仓在
    `docs/architecture-policy.yaml` 的 `exceptions` 段**显式登记**了豁免与拆除条件
    （`path`+`line` 精确三元组——改了那一行必须同步改 policy，否则门禁变红）。
    ⚠️ 内核 **v0.32.0 上这条豁免路径是「照着指引做就红」**（自校验只认 policy
    `rules` 段的规则 id，而逃逸门禁是恒开的、不在 rules 段里）——内核 v0.32.1 已修。
    ⇒ **依赖方向的一条硬事实**（本轮踩到）：`internal/engine/tools` 的**测试文件**
    import `internal/engine/runner`（dispatchexplore_test.go），故 **runner 不得
    import tools**——否则测试期成环（`import cycle not allowed in test`）。
    故 ctx 键归**编排侧**（runner）定义、工具侧 import 编排侧读它（键归设置方所有）。
- **`commitgate` / `guardset`：2026-10-22 补勘察（此前一直挂着「待决」）**：
  - `commitgate`：**不接**，但它指向的那个缺口在**本仓有一处更便宜的修法**。
    本仓 `repo.TransitionStep` 已是**带守卫的 CAS**（`WHERE id=? AND status=?`）
    ⇒ 「同一环节终态只允许迁移一次」**已经有着落**（第二次迁移 0 行、返回 false）。
    ⇒ 与 `commitgate` 的差别只剩一处：`flow.FinalizeStepReport` **丢弃了
    `TransitionStep` 的返回值**（`_, _ =`）⇒ 独占失败（第二次迁移 0 行）时
    **仍照发** `step_finished` 与 `validated` 事件 ⇒ **终态事件可能重复**
    （审计面不一致）。
    ⚠️ **可达性已排除（2026-10-24 实查）**：`generalist_flow.go` 的三处
    `FinalizeStepReport` 在**互斥分支**（各自 return），迭代勘探续轮也只在
    循环结束后收尾一次；且 `evalID` 每次调用由 `OpenFlowStep` **新开** step 行
    ⇒ **同一 stepID 至多收尾一次**。
    ⇒ 按「把不变式钉住比修一个不存在的问题更值」：**已补守门员用例**
    （`internal/engine/scheduler/finalize_terminal_cas_internal_test.go`：
    二次收尾不改写行终态 + `TransitionStep` 的条件 UPDATE 是 CAS）。
    钉的是**闸**（可机械验）不是**症状**（不可达、验不了）——风险恰在闸被拆时
    才从「潜在」变「已证实」；已做反向验证（拆掉 CAS 前置态条件 ⇒ 用例变红）。
    ⇒ **事件侧仍不与行状态严格一致**（条件迁移失败时事件照发），这是**有意不改**：
    改它会把「事件与行矛盾」换成「行永久 running 且无事件」（DB 抖动场景），
    两者都不是纯改善。若该路径将来变为可达，修法是**一行级**的：拿返回值决定
    发不发事件；**不必**接 `commitgate`（那要把收尾路径整体重写成租约形态，
    代价远大于收益）。
  - `guardset`：**定案不适用（2026-11-16 批次五百八十四实读核实，撤销此前「待排期」）**。
    此前结论的前提是「identity/schema/audit 是纯判定，可当 guard」——**实读不成立**：
    - `WithIdentityGate`（`runner/identity.go:64`）**先执行工具再判出参**（requested 与
      resolved 的自证名/checksum）⇒ 后置判定，调用前无从判起；
    - `WithSchemaGuard`（`runner/schema_guard.go:45`）同样**后置**，且**不拒绝**——校验
      失败只是往输出追加 `schemaDriftNote`（advisory 变换，不是门）；
    - 唯一前置判定是 `policy.AuditGate`（`oagentkit/toolgate/policy/toolgate.go:34`）：
      `gate.Decide` 在调用前裁决，但它**自带副作用**（onAudit 落审计事件、need_human
      带外等人）——正是 guardset 契约明确排除的那类（「只适用于纯判定、无副作用、
      彼此独立」）。
    - 其余（timeout / output budget / injection scan）是变换，没有判定面。

    ⇒ 本仓**前置纯判定 = 0 个**，也就不存在「多个守卫同时拒、模型一轮只听一个理由」的
    场景；硬接等于把一个带副作用的判定塞进无副作用契约里。**再触发条件**：将来出现第二个
    **前置且纯**的判定（参数级策略校验、资格预检一类）且与审计门彼此独立时，再按 kernel
    的 `guardset.Set` 形态接——届时不需要「拆链」，因为新判定本来就长在前置位上。
- **`trajectory`：已接（批次五百八十六，触发条件达成）**——原定案（2026-11-04 批次四百八十一）
  是「不接（暂）：本仓后端没有执行流水的消费点」，并写明触发条件 = 执行流水需要在后端
  消费。**本轮触发点出现且已落地**：诊断包（`internal/service/hostdiag`）此前只有
  `recent_errors` 的**截断事件原文**，答不了排障最常问的两句——「每段花了多久」
  「工具调用有没有丢结果」。现由 `trajectorySection` 把最近会话的事件流投影成
  **行**（实测时长 + 四种配对缺口 `Issues()`）进包。
  - 收编面：`NewProjector/Apply/Rows/Issues/Finalize`；**行不含时长字段**（Duration()
    现算）这条结构性纪律必须在视图层同样守住——`ok=false` 时**不写** `duration_ms`，
    不拿 0 冒充瞬时完成。
  - ⚠️ **API 陷阱**：`Finalize()` 返回的是**仍未收口的行**，不是全量行；全量在
    `Rows()`。把 Finalize 当行源会让 timeline 只剩孤儿行（本批第一版即如此，被用例抓住）。
  - **前端 `execTimeline` 不搬**：它是**展示投影**（ChartSpec + 中文名词 + 本地时区
    HH:MM + 状态→颜色），内核明确「轨迹行是数据不是视图」。二者是 data/view 两层，
    不是重复实现——原「时间线在前端派生」的表述据此订正。
  - 未接的仍是 `eval`（trajectory 的录制/重放/差异比对）：本仓没有「拿轨迹做回归
    比对」的需求（金标准评测比的是诊断质量，不是轨迹确定性）。
  另注（版本事实，2026-11-04 核实）：harness v0.15.0 是 annotated tag 且**与 main
  逐提交相同**；agent-memory v0.9.0 之后 main 仅 1 条 docs 提交 ⇒ 两仓均无未发版
  增量，「升级」到最新已完成的口径 = 当前 pin。
- **harness v0.27 新增 9 包 + pkg v0.41 新增 4 子包：勘察定案（2026-11-10 批次五百五十二，勿重复调研）**：
  升级（批五百四十一）后逐包读 doc 定性，**全部挂账（不接，暂）**——有对位面的也挂，
  触发条件各注：
  - `cmdpolicy`（命令级判据——工具**内部**执行的命令判定，与 tooldisclose/policy 的工具层互补）：
    对位本仓 bashguard.Destructive 正查（tools#38 收编建议在案）。触发=命令面判定需要机制面单源时。
  - `delegate`（异构委托契约面——请求能否交出去/结果算不算完成）：对位本仓 a2ax A2A 出向桥。
    触发=a2ax 需要「完成判定」契约时。
  - `egress`（工具执行形态的出站策略声明+兑现判据——netguard 只覆盖进程内 HTTP）：对位本仓 internal/egress。
    触发=本仓 egress 需要覆盖子进程出站时。
  - `hookengine`（Hooks 判定面——Codex/DSH 形态已分叉故内核只做判定）：本仓无 hooks 形态，纯挂账。
  - `memorypipe`（记忆注入-引用-打标三段）：对位本仓 memstore 记忆面——语义面广，专项评估后再定。
  - `preset`（命名权限预设=隔离档位×审批模式×出口策略三件收成具名不可变整份）：本仓恰是三件散参数形态。
    触发=policy mode 组合面需要具名预设时。
  - `sessionref`（跨会话引用快照）：本仓无消费点，纯挂账。
  - `skilldisclose`（技能披露确定性挑选，与 tooldisclose 分工：技能是带资源文件的工作流）：对位本仓 skills 注入面。
    **判据订正（批 587）**：不是「没需求」——本仓已有 `runner/skill_budget.go`（清单预算 + 全文上限，
    确定性降级）；增量是 kernel 的「相关度 + 用户点名双信号」挑选，而本仓技能总数 **18 篇 / 6 包**，
    按相关度挑的收益低于漏挑风险。**触发=技能数进入数百量级或清单预算开始稳定截断**时再接。
  - `taskboard`（任务板认领并发判据）：**判据订正（批 587）——原写「本仓子任务跑在单进程 Runner，
    无跨进程任务板」对会话派发面不成立**：`repo.ClaimPendingSessions` 是
    `FOR UPDATE SKIP LOCKED ... RETURNING` 的跨副本原子认领，`bq_instance_heartbeat` 是存活租约，
    recovery 是死主回收，`ORDER BY priority` 是优先级——**会话派发面就是一张任务板**。
    仍不接的理由换成三条可验证差异：①租约语义（kernel 是 TTL + 存储铸令牌 + 显式 Renew；
    本仓是 owner 字段 + 心跳宽限，**没有令牌**，而 owner 被 recovery/事件/诊断多处消费）；
    ②任务形状（`taskboard.Task` 带依赖图，本仓「任务」是 37 字段的会话行）；
    ③收益 vs 风险（worker.Loop 的并发池/续期/panic 隔离本仓已有等价约束，迁移是核心调度面重构）。
    ⇒ **待拍板专项**：会话派发面是否迁 `worker.Loop`；在此之前 `worker`/`controlplane` 随之不接
    （后者还缺「裁决未知结果」的对位概念——本仓没有 sideeffect 的 uncertain 态）。
  - pkg `pathx`（MatchesPath/SanitizeRel 相对路径清洗）：与 SanitizeFilename **语义不同**（文件名 vs 路径段序列）判死；
    workspace normalizeRemotePath 是远端绝对路径语义也不匹配。
  - pkg `secretx`（AES-GCM 信封加密）：本仓 credentials/crypto.go **AAD 绑定 typ+name（防换名粘贴）语义更强**
    且存量密文格式绑定——判死不迁移。
  - pkg `shellx`（POSIX 单引号转义/分词）：本仓命令拼接面在 tools/servers，暂无逐字对位。挂账。
  - pkg `ptrx`（指针泛型 Of/Deref）：零依赖小件，需要时直用。挂账。
- **批次五百四十一大升级的三处 BREAKING 行为面核实（2026-11-10，均无本仓影响）**：
  ①middleware v0.15.0 JWTAuth 验签密钥改实例私有（多实例共享旧密钥的形态本仓无——单服务单密钥启动期固定，无热轮换）；
  ②toolgate v0.17.0 删除 `invoke` 包（本仓零消费）；③kitx v0.5.0 RandomString(n<=0) 改 panic
  （kitx#50 同口径——本仓调用点 n 全硬编码正数 4/16）。**同批发现的 harness 薄转发缺口**：
  `harness/policy` 漏转发 toolgate 的 `Mutating(b)` 构造器（Op.Mutating 已三态化 *bool）——
  本仓直引 `toolgate/policy` 绕过；上游补转发后可回归单源。
- **⚠️ 矩阵的 `breakingIndex` 不可信（2026-10-19 批次三百五十四实测）**：
  - oekit 侧：**24 个模块里 5 个模块、15 条** CHANGELOG 已标注的 Breaking **没进
    breakingIndex**（registry v0.4.0 的包路径重组、nns v0.4.0 的包提升、tracing
    v0.2.0 的包删除与改名、logx v0.7.0 的签名变更）——已提 matrix-tools#31。
  - oagentkit 侧：**13 个模块的 breakingIndex 全是空数组**，且
    `packages[].importPath` 登记的是**变更前旧路径**（`llm` 登记
    `github.com/oagentkit/llm/llm`，而 v0.9.0 已改为 `github.com/oagentkit/llm`）
    ——机器读到的就是错的，已提 matrix-tools#15。
  - **升版前必读各模块 CHANGELOG 的 `### Breaking` 段**，不能只看矩阵。踩过的坑：
    升 `registry`/`nns` 后直接构建断裂，报错是
    `no required module provides package github.com/oekit/registry/registry`
    ——**报错完全不提真正原因**（真正原因是包路径重组），连带升 middleware/
    bootstrap/hertz/nns 才通。
- **基线（2026-10-21 批次三百九十一，家族仓全部追到当时 latest，**零 replace**）**：
  agent-harness **v0.8.4** + agent-memory **v0.8.0** +
  oekit（pkg **v0.20.0** / concurrency v0.19.0 / core v0.11.0 /
  **registry v0.5.0**（Nacos 拆成子模块 `registry/nacos` + `registry/nacosimpl`，
  根仓回归零第三方依赖 ⇒ 只消费 SPI 的宿主不再被拖 63 个模块）/ nns v0.4.4 /
  middleware v0.12.1 / bootstrap v0.6.4 / bootstrap-nacos v0.3.3 /
  gormx v0.6.1 / hertz v0.7.1 / network v0.5.5 / timertask v0.2.1 /
  tracing v0.3.0 / logx v0.7.1 / metrics v0.1.9 / kitx v0.2.1）+
  oagentkit（llm **v0.15.2** / agent v0.10.4 / mcpkit v0.8.5 / rag v0.8.5 /
  skillkit v0.8.4 / toolgate v0.12.4 / queue v0.6.3 / tools v0.10.3 /
  textx v0.6.2 / guardx v0.13.1）。
  ⚠️ **版本号是散文、不受机器管**——核对用
  `go list -m github.com/oagentkit/llm github.com/yi-nology/agent-harness`，
  别照抄本段。
  **`agent-harness` 的 require 行此前与实际编译面脱节**：go.mod 写 v0.2.0，但
  `replace => ../agent-harness` 指向本地工作树，实际编的一直是 v0.3.2——
  **声明与事实脱节会让 `go list -m` 说谎**。改 require 版本号时注意：本地 replace
  下版本号只影响声明，不影响解析。
- **`git.enjoye.top/enjoydream/agentkit` 已归零**（2026-10-18 批次三百四十五）：
  该门面仓在 oagentkit 侧已降级为「兼容门面，v1.x 后退役，新代码不要引」。
  本仓 14 个包 110 处引用改写到 10 个 oagentkit 模块（agent/guardx/llm/mcpkit/
  obs/queue/rag/runtime/skillkit/textx），**包名逐一同一，故零别名改动**；
  依赖图里不再有 enjoydream/agentkit。
- **agent-memory 已升 v0.3.0**（2026-10-19 批次三百五十五）：`v0.1.0 → v0.3.0`，
  **零 replace、版本化引入**（M7-b1 定案的引入方式不变）。v0.3.0 含「事实卡可按宿主
  实体限定」（`recall.Config.RestrictAtomsToEntities`）+「无捕获面形态」
  （`NoCaptureFace`）——即上一轮提的 agent-memory#8 的实现。**本仓暂无用点**：
  本仓未接召回链（M7-b2 裁定不做），两条开关都在 recall 链上；`RawReader` 是 recall
  包的**可选接口**，与 `store.Store` 契约无关。
- **熔断已按 llms.txt 归位**：agentkit/breaker 是分裂前自持实现（矩阵内无对应），
  现用 `oekit/concurrency/breaker`（`internal/llm/breaker_model.go`）。**API 两套约定：
  旧 `New(trip,cooldown)`+`Allow(now) bool`+`Opened(now)`，新
  `NewBreaker(name,opts)`+`Allow(ctx)(Promise,error)`+`State()`**。保住原语义的关键：
  ①走 `GenBreaker` 扩展面（`AllowGen`/`FailureGen(ctx,gen)`）——`Promise` 无 ctx 参数，
  只有代绑定面才对「ctx 已取消不计连续失败」这条判定边界同口径；
  ②用 `NewBreaker` 而非 `GetBreaker`（后者按 name 全局共享，会把同名模型的多个装饰器
  串成同一状态）；③`WithCooldown`/`WithConsecutiveFailures` 对非法值直接 panic，
  `<=0` 必须不传选项走内核缺省。
- **oekit 侧本轮零改动**：13 个在用模块均已是矩阵最新版，`pkg/uidgen`→`kitx/uidgen`
  拆分（批次三百四十二）早已完成。注：`versions.json` 记 pkg latest=v0.13.0，
  本仓实际用 v0.14.0（矩阵生成器滞后于发版），以本地 go.mod 为准。
- **⚠️ `oekit/pkg` v0.26.0 是 BREAKING，本仓有两处必须同步改**（2026-10-25 上游发布，
  本仓当前钉 v0.25.2 ⇒ **尚未断**；触发时机 = 依赖地板抬到 v0.26.0 时）：
  `convert.ResolveClientIP` **去掉 xri 入参**，`GetClientIP`/`GetClientIPWithProxies`
  **不再采信 X-Real-IP**（上游 pkg#106 收口：XRI 是**单跳头**，无法区分「代理写的」与
  「客户端自带的」；网关默认不写该头但原样透传客户端自带的 ⇒ 客户端可任意改写自己的
  客户端 IP ⇒ 限流/锁定计数桶绕过 + 审计 IP 可改写）。
  ⇒ 本仓 `biz/handler/bianque/common.go` 与 `internal/accesslog/accesslog.go`
  **两处「显式传空串」的写法要删掉那个实参**——此前是为绕开上游缺口而做的**下游兜底**，
  现已由上游单源兜住：
  ```go
  // 改前（下游兜底）：convert.ResolveClientIP(remote, xff, "", trusted)
  // 改后（上游单源）：convert.ResolveClientIP(remote, xff, trusted)
  ```
  ⚠️ **不要**改用 `ResolveClientIPWithXRI` 变体——那等于把同一个洞请回来（本仓部署在
  集群内 Higress(Envoy) 网关之后，网关原样透传客户端自带的 XRI）。
  ⇒ 上游 CHANGELOG 的 v0.26.0 段已写明这条配方（下游判升版只读那一段）。
- **别被 llms.txt 的「progress 撞名」误导本仓**：那条讲 `oekit/concurrency/progress`
  （阶段进度追踪器）与 `oagentkit/runtime/progress`（事件总线）语义相反；
  本仓两者都没引（曾疑似引 agentkit/progress，核实是模块缓存里的 agentkit 自身
  交叉引用，非本仓代码）。
- **grep 统计依赖面时必须排除仓内模块缓存**：沙箱把 GOMODCACHE 放在 `.gomodcache-mavis/`
  （仓内、已 gitignore），`grep -r` 会把缓存里的第三方源码算进来——本轮就因此把
  「1 处 agentkit/progress」误判成本仓调用点。用 Grep 工具（遵循忽略规则）或
  `git ls-files -co --exclude-standard` 才准。同理 `make fmt-check` 的 `gofmt -l .`
  在沙箱下会扫进缓存报假红，等价口径是排除 `.gomodcache-mavis`/`.gocache-mavis`。

## 对标上游外观：抄「最终生效值」，不抄「基线定义」（2026-10-22 批次三百九十六实弹）

本轮把 octop 对标从**令牌层**（批次三百一十八）推到**页面/组件层**。抄上游外观时踩到的
四条纪律（octop 仓在 `/tmp/octop-ref`，MIT，clone 后逐文件读）：

1. **对标对象是最终生效值，不是基线定义**。octop 的 LESS 有基线层 + 覆盖层
   （`pages/Chat/index.module.less:4-14` 按序 import 11 个 partial，
   `chatThemeOverrides.partial.less` 在**最后** ⇒ 同优先级下覆盖前面全部）。
   本轮输入卡就抄错过一次：按基线层（`chatInputCore`）改成 20px 圆角 + `--fn-border-primary`，
   实际生效值（覆盖层 `:778-801`）是 **24px 圆角 + `--fn-assistant-bubble-border` + 聚焦 4px 光环**
   ⇒ **先确认层序，再取被覆盖后的值**。
2. **CSS 变量「定义了」≠「被用了」**。octop 的 `--fn-assistant-bubble-bg` /
   `-bg-gradient` / `--fn-assistant-glow-color` 全仓**零消费点**（死变量，唯一活的是
   `-border`，且用在**输入框外框**而非助手气泡）。theme-vars.css:89 的「frosted glass」
   只是**变量语义注释**，没落到任何元素 ⇒ 照注释实现等于自造。
   **判据：grep 消费点，别读变量定义处的注释**。
3. **对标注释要带行号并定期重核**。本仓 `UserMessage.tsx` 写着「octop 用户气泡配方
   （chatMessages:423-440）」——当前上游 423-440 已是别的东西（真配方在 434-447，
   是**中性面**不是品牌渐变）⇒ **行号会漂移**，不重核就变成「看起来有依据」的错。
4. **实机截图是对标任务唯一可信的验收**。令牌层对齐（变量名一致）不代表**渲染**对齐：
   本轮「引擎头像每行重复」「主行被 8 个徽标挤扁」两处都是截图才发现的，读代码看不出来。
   做法：`pnpm dev` + 真实会话 + chrome-devtools 截图（别只看 CSS）。
5. **「CSS 里已有配方」≠「已对齐」**：`.back-to-bottom` 的药丸配方早就在样式里，
   但按钮本体还是右下角圆形钮 ⇒ **形态要在 DOM 层核对**（`shape="circle"` 之类）。
6. **宽度轴要跨页核**：欢迎页快捷卡/输入卡限宽 680px 而会话页输入卡 960px ⇒
   单看任一页都正常，**切页时输入框宽度会跳** ⇒ 对标类改造必须做「同轴检查」
   （量 `getBoundingClientRect().width/left`，别目测）。

## SQLite 改主键只能重建表：改名让位会撞索引名（2026-10-22 实弹，已修）

迁移 0005（画像表主键加 team_id）的 **SQLite 路径**用「老表改名让位 → GORM 按新模型建
同名表」。**SQLite 的索引名占 schema 全局命名空间，改表名不带走索引名** ⇒ 老表的
`idx_bq_memory_subject_page_dirty` 改名后**仍占着这个名字** ⇒ 随后的 `CreateTable`
建同名索引必撞「already exists」⇒ **每一个新建 SQLite 库都起不来**（本机库 + e2e 沙箱库全卡）。
修法：建新表**前**先删老表上的显式索引（跳过 `sqlite_autoindex%`）。

**为什么判据没抓到**：既有判据造的老表是**裸 `CREATE TABLE`** ⇒ **没有 dirty 索引**
⇒ 恰好绕开缺陷。**修法**：判据要**复刻生产真实形状**（老表 + AutoMigrate 建出的显式索引），
并做反向验证（摘掉修复 ⇒ 判据红在**与生产完全相同的报错**）。
与批次三百九十四（PG 路径 23502）同族：**同一条迁移的两条方言路径，两种失败形态**。

## 新增「事务内先读后写」的写路径：一律套 `busyRetry`（2026-10-22 实弹）

SQLite 写锁竞态是本仓**高复发**面，且**退避骨架早已存在**（`repo_session_input.go:37-51`
的 `busyRetry` = `ekitretry.Do` + 既有 `isBusyErr`）——但**新写的写路径不会自动用上它**。

实弹（2026-10-22 e2e EP 段）：`AppendAuditLog` 事务内「读链尾 → INSERT」=
**先读后写**，而 gorm 默认 `BEGIN DEFERRED` ⇒ 他连接持写锁时**读→写升级立即
SQLITE_BUSY**（`busy_timeout` 管不着这类升级冲突）⇒ 审计动作**零留痕**，
而链**自洽** ⇒ `verify` 仍报 ok ⇒ **缺口在面板上完全看不出来**。

**纪律**：本仓新增「事务内先读后写」的写路径时，**一律套 `busyRetry`**；
写路径失败若被降级成 WARN，**必须同时有指标面**（否则缺口不可见＝等于没记）。
另：重试前要**重置自增态**（`row.ID = 0`）——上次尝试若在 Create 成功后失败，
旧 ID 会被带进重试 ⇒ 写出错 ID 的行 ⇒ 链分叉。

## 本机构建环境（沙箱内会话必读，2026-10-17 实测踩平）


普通 shell 里 `go build` 直接跑即可；**代理沙箱会话必须显式指定工作区缓存**：

```bash
export GOMODCACHE=$PWD/.gomodcache-mavis GOCACHE=$PWD/.gocache-mavis
export GOPROXY=off GOPRIVATE='git.enjoye.top/*' CGO_ENABLED=0
unset GOFLAGS        # -mod=mod 会触发模块图重解析 → 需要联网，失败
```

- 两个缓存目录体积约 2.4GB，已在 `.gitignore`，**可安全删除**；删除后按
  `../goagent-kernel/docs/SPLIT_PLAN.md` §六 重建，否则本机无法离线构建。
- **三类静默失败（都不指向真实原因，实弹在案）**：
  1. `no required module provides package X` —— 模块目录哈希与 `go.sum` 不符时
     **模块被静默跳过**，错误信息完全误导；`go mod verify` 才能看出真相；
  2. `checksum mismatch` —— 同名 tag 被重推（批 344 已记 hertz 同类坑）；
  3. 模块明明在、就是找不到 —— 先 `GOCACHE` 换新目录试，**build cache 会被
     前几轮失败尝试污染**。
- **`.gitmodules` 被沙箱单独拦截**（其他点文件正常）——Go 解压含该条目的模块必失败；
  构建期不校验目录哈希所以可跳过，但 `go mod verify` 会报（那是显式完整性命令）。
- **`go mod tidy` 在沙箱下必红，绕法在「构建绿之后」**（2026-10-18 实弹）：
  tidy 要覆盖全导入图，会去解 `github.com/cloudwego/base64x`（sonic 的
  `internal/rt` 在 build tag 之后，`CGO_ENABLED=0` 构建用不到，所以**平时
  `go build`/`go test` 全绿、tidy 才炸**）；该 zip 含 `.gitmembers` → 解包被拦；
  换 `GOMODCACHE=/tmp/...` 同样 `operation not permitted`。当时的绕法：**不跑 tidy**，
  改用 `go mod edit -droprequire/-require` 精确换依赖，再用 `go list -m all`
  核依赖图、用 `sed` 手工摘掉 direct 依赖上的 `// indirect` 标记（tidy 失败时
  新加的 require 会一律被标 indirect，误导 review）。
  ⚠️ **2026-10-21 实测：该拦截已不成立**——本机 `go mod tidy` **EXIT=0 且
  go.mod 无变化** ⇒ **现在升级依赖走标准流程**（`go get <mod>@<tag>` + `go mod tidy`），
  **不要**再照旧绕法手工摘 `// indirect`（那是在给一个已消失的问题打补丁）。
  ⚠️ 另注：绕法里的 `go mod edit -replace` **已禁用**——见上面「零 replace」纪律。


## 发版到 215：两条「看起来对、实际会坑」的硬纪律（2026-10-26 实弹）

本轮实弹部署 `05c339de` 上 215（现役从 `d9680fcc` 跨 49 个提交）时抓到的两条：

1. **部署脚本的产物存在性检查会跳过重建 ⇒ 陈旧产物上线**。`scripts/deploy-215.sh`
   里 `[ -x "$TOOLS_BIN" ] || make -C tools cross` 是**存在性短路**——`tools/dist/`
   里的产物只要还在就**永不重建**，哪怕 `tools/` 源码已经变了。本仓 `tools/` 在
   10-10~10-26 间有 **9 个提交**的变更（决策面下沉、pagination 口径…），
   而产物仍是 10-10 那份 ⇒ 直接发版会把**旧工具面二进制**发上线
   （失效形态极隐蔽：服务照常起、工具面只是旧行为）。
   ⇒ **发版前必须先手工 `make -C tools cross`**，别指望脚本兜。
   ⇒ 待修：把短路改成「按源码新鲜度判定」（源文件 mtime/内容哈希 vs 产物）。

2. **「提交」是部署的硬前置，不是可选的整理动作**。`deploy-215.sh` 的
   `VER="$(git rev-parse --short HEAD)"`，而编译进二进制的是**工作区**。
   工作区脏时 LDFLAGS 打的是 `a3ddadf2-dirty` ⇒ 容器内 `-version` 与门禁期望的
   `a3ddadf2` **不相等** ⇒ 健康门禁的版本核对必然拦下。
   ⇒ 即便「门禁会拦」也不能带着 `-dirty` 去发版：**版本指纹必须与线上实际内容
   对得上**，否则日后排障/回滚认的是错的版本（`-dirty` 版本号的二进制没有
   对应的提交可回滚）。
   ⇒ 纪律：**发版前先把工作区提交（或明确 stash 到某个提交）**，让
   `VER == 线上二进制内容` 成立。

附：本轮还踩到一次自己的**子串匹配**失误——验「ext_api 缺省关（8990 未监听）」
时用 `grep 8990`，被 `18990`（另一个容器端口）命中，误判为「8990 在监听」。
⇒ 验端口要用**词边界**（`grep -E "(^|:)8990$"`），别用裸数字——与本仓
「裸数字匹配是系统性技术债」同族，这次错的是**验收脚本自己**。

## 会话协作纪律（历史教训）

- 用户会并行开多个会话实时改文件：动手前看 git log/status；Edit 撞 "modified
  since read" 必须重读叠加；提交用 `git add <具体路径>`，**禁止 git add -A**
  （曾卷入 scratch 目录，实弹两次）。
- 中文文档批量 Edit 后 grep U+FFFD 自检。
- **macOS bash 3.2 多字节炸弹（2026-10-02 实弹在案）**：shell 脚本里 `$VAR` 后紧跟
  中文/全角字符（如 `"$MP_PROF）"`），bash 3.2 会把多字节首字节吞进变量名，
  `set -u` 下直接 `unbound variable` 崩掉整脚本——一律写 `${VAR}` 花括号形态；
  排查法：正则 `\$[A-Za-z_]\w*(?=[^\x00-\x7f])` 全文扫描。

## 写盘+热生效类端点：加载期约束是硬闸，真链路不可省（2026-10-30 实测）

新建「写资产文件 + 触发 reload」类端点（专家/包/技能）时，四条纪律：

1. **加载器才是最终裁判**，加载期约束不止字段合法性，还有**跨文件/跨包的枚举与闭包**
   （专家的 `route_group` 须在 `_shared/agents.yaml` 的 `route_groups` 清单内；
   非法值 ⇒ **整包装载失败 ⇒ 平台起不来**，不是「这条专家不准」）。
   ⇒ 创建接口落盘前要**预检这些清单**（清单从运行时文件读，别硬编码），
   且报错要**列出合法值**——用户要能自助改。
2. **reload 失败必须回滚**：半残资产留在盘上 ⇒ 下次 reload 照样失败 ⇒ 平台**持续**不可用。
   注意与「技能创建失败」分级：技能失败是**单资产级**（只影响该技能），
   专家/包失败是**整包级** ⇒ 后者必须回滚（处置不能照抄邻近实现）。
3. **reload 失败别拍平成 500**：加载器的裁决文本是唯一可诊断信息 ⇒ 透出真因
   （400 + 原文），否则用户只看到 `internal server error`
   （实测踩过：route_group 非法 ⇒ 用户完全看不到真因）。
4. **生成侧要喂清单**：LLM 不知道平台有哪些合法值 ⇒ 名册 / 关键词占用表 / 枚举清单
   都要喂进提示词，草稿期预检（与落盘前预检同口径）⇒ 少一轮「生成完才发现不合法」。

⭐ **单测 + 全部门禁绿 ≠ 真能用**（本轮实弹）：资产域代码 + 单测 + 21 项门禁全绿，
真实服务里第一次调用即 500（加载期约束未预检）。
⇒ **新端点必须起隔离实例跑一遍真实链路**（独立二进制 + 独立数据目录 + 三隔离 +
冷门端口 + mock LLM 不消费额度），至少验四条：①生成口**不落盘**、产物不合规时
**回显问题清单**（不冒充成功）；②落盘口落盘 + **名册出现 + reload 生效**；
③重名 409；④非法枚举 400 且**消息含合法值**。

## 跨侧契约钉：两侧各抄一份 = 零校验（2026-11-03 批次四百七十三实弹）

前后端契约（段位名 / 事件类型名 / payload 键）的判据，**两侧各抄一份就等于没钉**：
后端测试钉后端、前端测试用**另一份手抄 fixture** 守前端 ⇒ 任一侧改键名，另一侧
那份副本**不会响** ⇒ 漂移全程静默。本轮三处实证：

- **段位契约**（`runner.TestCompositionSegContract`）：后端全集原是测试文件里
  **手抄的 14 段清单** ⇒ ① 装配面在**条件分支**里新增段（运行期采样只跑一个专家
  一条请求 ⇒ 采不到 ⇒ 旧判据不响 ⇒ 前端缺渲染 ⇒ **占比失真**——正是该用例当初
  要防的形态）；② 后端**删段**而清单没改 ⇒ 前端留**死配置**键 ⇒ 旧判据也不响。
  ⇒ 修法：后端侧改 **AST 派生**（扫源码取 `seg.add("X",…)` / `ctxSegs["X"]=…`
  字面量，**与分支无关** ⇒ 条件分支里的段也收得到），前端侧改**按内容定位**
  （找**定义** `SEGMENTS` 的文件）。
- **成本口径**（`scheduler.TestUsageCostContractCrossSide`）：事件面 payload 的
  键名前后端各抄一份 ⇒ 前端改读 `cost_unpriced` ⇒ 读到恒 undefined ⇒
  **「运维没配该模型单价」被静默读成「已计价但金额为 0」（免费模型）** ⇒ 账目
  缺口在看板上消失、指标面还在告警 ⇒ 两面互相打脸（§8.50 同族病：「没查」被
  当成「没有」）。⇒ 修法：后端侧用**真实发布器**产出键集（**运行期派生**，
  连脱敏管道一起过），前端侧按**定义锚点**定位消费面（用定义而非引用——消费方
  import 与测试调用都会命中引用锚点）。
- **事件类型名**同样无钉：前端 `EventType` 带 `(string & {})` 逃生舱 ⇒ 名字打错
  **不报编译错**，只会静默不认这个事件 ⇒ 面板恒空。

三条通则：

1. **判据面要派生，不要手抄**——手抄记的是「清单当时的答案」，不是「现在真的
   写了什么」；能 AST 派生就 AST，能跑真实产出就跑真实产出。
2. **钉语义，别钉路径**——硬编码前端文件路径 ⇒ **改名即红**（红因是路径不是契约，
   契约本身仍成立）＝假红；改按内容定位 ⇒ **改名不红、删除才红**。
3. **变异要打在判据真正读取的量上**——本轮 7 颗变异里最有说服力的是**旧判据的
   对照件**：把旧判据（只修路径）拉回来跑同一颗变异，绿的绿、红的红，**实证旧
   判据确实无牙**；只报「新判据能红」证明不了旧判据曾经瞎。

## 并行会话共享工作树：`git add -A` 会吞掉别人的删除（2026-11-19 两次实弹）

本仓多会话共用一个工作树。两轮清理的删除**各被并行会话的提交整批吸走**：

| 提交 | 声称内容 | 实际吸走 |
|---|---|---|
| `581ab190` | k8s 前端容器部署 | 第一批 8 个前端/DIAG 删除（含提交信息完全没提的文件） |
| `e23b32ad` | KylinInsight MCP 台账 | 第二三批 98 个文件删除（-42914 行），**已推 origin/master** |

机制：对方执行 `git add -A` / `git commit -a` 时，**工作树里别人已暂存（staged）的
删除**被一并提交 ⇒ 提交信息与内容不符，且断链（其中 5 份文档仍被
`scripts/check-ledger-sections.sh`、`idl/*.thrift`、`web/src/api/*.ts`、
`internal/*` 注释引用，删了门禁红/溯源失效）。

**纪律**：

1. **改动做完立即提交，不要留在工作树等下一轮**——工作树是共享资源；删除/重构
   这类「工作树状态就是成果」的改动尤其如此。
2. **提交只用 `git add <具体路径>`**，禁用 `git add -A` / `git commit -a`
   （历史「提交纪律」已要求只 add 具体路径，本次补上后果实弹）。
3. **删除前查活引用面**：AGENTS/BATCHES/README/`scripts/check-*.sh`/`idl`/生产代码
   注释。被 `scripts/check-*.sh` 读取的文件 = **门禁输入**，删了门禁恒红或走
   「存在才跑」静默空转——「没用的」判据必须覆盖这一面。
4. **被吞后不改写已推送历史**：用新提交恢复被活引用的文件，提交信息写清
   「恢复自哪个提交、因哪处引用」，并同步修索引（如 `docs/README.md`）。

## 用户资产作用域（批次六百二十六）：按用户启停插件

- 语义：有效可用 = 全局启用 ∧ 未被管理员禁用 ∧ 未被本人禁用；**只做减法**（用户不能越权打开管理员关掉的东西）。
- **判定入口唯一**：engine 侧一律 `contract.ExpertEnabled(ctx, deps, slug)`（调度器 15 处 `Plug.Enabled` 已收口，拒绝 reason 区分 `disabled_by_user_scope` / `disabled_by_operator`）；runner 侧 MCP 用 `mcpDisabledFor/mcpOff`、技能在 `assembleSegs` 剔除、`InvokeTool` 同判；intent 候选面按 `AssetScope.Signature()` 缓存（无作用域走全局面零成本）。
- 作用域只在 `HandleTask` 每轮按 `Session.Creator` 解析一次（`internal/service/assetscope`，失败 fail-open + WARN）；机器身份/匿名无作用域。绑定专家时 `service/session` 提前拒绝并指路「我的插件」（运行期闸门仍兜底）。
- **新增任何「专家/MCP/技能可不可用」判定点先 grep 这两个入口**——绕开它们就是一条静默越权路径（全局允许、本人关了却仍被派到）。
- 平台骨架（`pluggable:false`、`_shared` 专家、含锁定专家的包）两层写入都拒绝；包级禁用是**派生**（`PackMeta.Experts/Skills` + `MCPDecl.Pack`），不另维护清单。
- 控制台单一数据源 = `web/src/store/assetScopeStore.ts`：写面按「直接禁用」重建集合（包级继承位不落库），页面不得自己算。

## 用户资产作用域（批次六百二十六）验证面

- Go：`go test ./internal/agents ./internal/service/assetscope ./internal/engine/... ./internal/service/session ./internal/auth`；夹具用 `agents.SeedFS()`（真实 packOf/Skills 归属）。
- 契约：`make idl-gen && make ts-gen` 成对；`TestContractTSTypesFresh` 拦漂移。
- 前端：`make web-test`（全量）+ `pnpm exec tsc --noEmit`。
- 门禁：`make architecture-check`（新包在 service 根下，requires 已覆盖）。

## 会话操作纪律（腐化病防线，2026-11-23 批656 实弹）

AI 编码代理在本仓长会话中会触发**输出腐化病族**（批607/640 同族，本批渗盘级复发）：
病相阶梯=解说高密重复短句/错字突发/token 拼接伪影（前兆）→ 解说词渗入工具调用
参数（路径撕裂/引号崩坏/\r 注入）（升级）→ **渗盘**（最重：工具报「成功」但垃圾
落进文件）。实录：批656 一次 Edit 报成功但 new_string 带垃圾落盘
（`internal/terminal/manager.go:22`），靠 git diff+Read 双读盘才实锤；会话前树干净
⇒ `git checkout -- <file>` 洗盘后干净重做，盘面零残留。

- **「报成功」≠安全**：写面工具返回成功后，必须用**独立读路径**核盘（git diff /
  重新 Read = 磁盘真值）；工具自述与结果侧写都不算证据。
- **前兆即收**：解说出现高密重复/错字/拼接伪影，立刻收解说、只发调用。病发条件=
  长轮次+多调用块（实录每块恰有一个调用被污染）——**单调用块全程零腐化**。
- **照抄已验证源**：工具参数里的路径/字符串一律照抄已验证源（成功命令输出、
  Read/diff 回显），不凭记忆重组。
- **渗盘即洗 + build 闸兜底**：会话前树干净时 `git checkout -- <file>` 回退洗盘；
  垃圾是未终结字符串时活不过 `go build ./...`（本机纪律带 `CGO_ENABLED=0`，见
  本机环境节）——提交前必跑 build 闸，垃圾无法存活到 commit。

已上抛副本：goagent-runtime `AGENTS.md`（89e3bf6 已推 GitHub）。
