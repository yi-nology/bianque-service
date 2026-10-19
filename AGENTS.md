# AGENTS.md — AI 编码代理工作纪律（扁鹊）

面向在 bianque 仓库工作的 AI 编码代理（ZCode 等）与新人。人读版工程约定散见
docs/ 各 spec；本文件只收「代理容易踩」的硬纪律。

## 架构治理

- 提交前跑 `make architecture-check`——规则源=docs/architecture-policy.yaml
  （模块清单/依赖方向/禁入规则，对标 ZCode architecture-policy）。
- 依赖方向红线：model 零内部导入；repo 不得上溯 service/engine；engine 不得依赖
  service（测试豁免）；llm 不得依赖 engine/service/repo；service 不得依赖 biz。
  新依赖方向先改 policy 再写代码；例外在 policy `exceptions` 显式登记+写拆除条件。
- web 控制台 HTTP 只经 `web/src/api` 客户端（唯一例外：SSE 流式
  `hooks/useSessionEvents.ts` 原生 fetch）。
- 前端 wire 类型是 IDL 生成件（批次一百六十五）：`web/src/types/api/`（除
  envelope.ts）由 `make ts-gen` 从 `idl/*.thrift` 生成，**禁手编**；改 IDL 必须
  `make idl-gen && make ts-gen` 成对跑，漂移由 biz/handler/bianque 的 TS 契约
  测试拦截（改 IDL 忘跑 ts-gen 会在 go test 直接红）。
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
- 改 web/ 后 `make console-build` 与 go build 必须**成对**：控制台 embed 进二进制，
  只跑一边=跑旧产物。
- **内容资产单源纪律（2026-10-01）**：包内容唯一编辑点=上游仓 yi-nology/bianque-hub
  （GitHub main 分支）；本仓 `internal/agents/seed/` 只是同步快照——改内容走
  「hub → `bq-markettool seed-sync --hub <hub> --apply` → pack-lint（无 experts/ 的
  cwd 才走内嵌源）+ go build」。直接改 seed 会在下次同步被覆盖。平台代码**不上
  GitHub 任何形态**（主仓 origin=Forgejo git.enjoye.top/enjoydream/bianque，git push
  直达；hub 仓 main 仅限内容资产）。
- **e2e 已全沙盘化（2026-10-01）**：experts/knowledge/RAG 三隔离件
  （BQ_EXPERTS_DIR/BQ_KNOWLEDGE_DIR/BQ_RAG_BACKEND=local）+ 沙盘空目录起步由内嵌
  seed 首启落盘——e2e 不再读写本机 `experts/`、`knowledge/` 与共享 Milvus；
  改 e2e 脚本后必须 `bash -n` + 全量跑（批量路径改写曾打进单引号 JSON 体，实弹在案）。
  跑套件省 token：非 TTY（代理/CI 管道）缺省安静模式——段头+失败全文，逐条 ✅ 折叠进
  `/tmp/bianque-e2e-<port>-assert.log`；人肉终端保持逐条形态，`BQ_E2E_QUIET=0/1` 可强制
  （2026-10-02）。查断言细节 grep 该留痕文件，勿重跑全量。
- 知识库残留治理：`go run ./cmd/bq-kbclean`（缺省 dry-run 清点 e2e/mock 归档残留；
  `--apply [--milvus-addr 127.0.0.1:19530]` 才动手，Milvus 按 file 字段定点删不重建）。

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

**两处刻意保留文本判定（勿重复评估）**：`repo.isBusyErr`（SQLite busy）与
`service.isDuplicateErr` / `credentials.Store` 的 UNIQUE 判定。二者都有类型化正解
（驱动 `*sqlite.Error.Code()` / PG `*pgconn.PgError`），但：
- busy 那条**无法在本仓验证等价**——构造「真 busy」需要第二条连接持锁，实测挂住
  （共享缓存内存库下写入阻塞而非立即报错）。误判方向是重试面，宁可保留两个精确稳定的
  SQLite 英文文案，也不在无验证的情况下动它。待办：搭独立进程持锁的集成用例后再收口。
- UNIQUE 那条类型化会把 **driver 实现耦合进业务层**（credentials/service 直接 import
  sqlite 驱动），架构上是**倒退**；正解是方言吸收下沉到 repo 层单一谓词，属独立批次。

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

## 并行会话与本地 replace 目录（2026-10-18 批次三百五十二实弹）

本仓 `go.mod` 有一行 `replace github.com/yi-nology/agent-harness => ../agent-harness`，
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
- 反过来，本仓任何 `replace`/依赖面变更也会打断对方——**改依赖前先看 `../agent-harness`
  的 `git status`**，它有未提交改动就说明对方正在发版中，此时别在本仓做依赖面实验。

## HEAD 独立构建不过：工作树绿 ≠ HEAD 绿（2026-10-19 实测）

**先说结论**：本仓 `master` 的 HEAD 目前**单独 checkout 出来是编译不过的**，工作树
才绿。动本仓前必须知道这件事，否则会把「HEAD 坏了」误判成自己改坏的。

**两处独立成因（都属往届会话的在制品，不是回归）**：

1. `internal/engine/scheduler`：god object 分解（批次三百五十一）新增的
   `flow_engine.go` / `contract_adapter.go` 等文件**未提交**，而已跟踪的
   `model_profile.go` / `usage.go` 引用它们 → `undefined: flowEngine`。
2. `internal/service` 四处 `github.com/oekit/pkg/uidgen` 旧导入路径：
   `oekit/pkg` v0.15.1 里 uidgen 已迁到该模块的 `kitx/uidgen` 子目录，旧路径在
   这个版本**不存在**。**已于 2026-10-19 修掉并提交**（129c6c03，每文件一行 import）。

**怎么验 HEAD 到底能不能独立构建**（不要只在工作树里 build）：

```bash
# worktree 必须与本仓同父目录——go.mod 里的 replace ../agent-harness 相对解析
git worktree add ~/my_project/bq-verify HEAD
cd ~/my_project/bq-verify && GOFLAGS=-mod=mod GOPROXY=off CGO_ENABLED=0 \
  GOMODCACHE=~/my_project/bianque/.gomodcache-mavis go build ./...
```

**纪律**：本仓工作树长期有**往届会话的未提交在制品**（2026-10-19 实测 290 个文件），
提交时**只 `git add <具体路径>`**，且**默认不提交它们**——那是并行会话的活，
卷进来会把半成品固化进历史。代价就是 HEAD 可能编译不过（当前即如此）。



## 编排内核外仓：agent-harness（2026-10-17 起）

- **存在独立仓** `../agent-harness`（**module path 已于 2026-10-18 迁 GitHub：
  `github.com/yi-nology/agent-harness`**；此前为 `git.enjoye.top/enjoydream/agent-harness`，
  改路径时本仓 require+replace 须同步跟改，否则断供报
  `no required module provides package .../eventbus`）：
  编排内核的通用机制面已从本仓下沉——`protocol` / `eventbus` / `spill` / `pii` /
  `netguard` / `statemachine` / `policy` / `dispatch`（L1 整包搬）+ `ptc` /
  `watchdog` / `delta` / `pending` / `reminder` / `drain`（L2 逐能力抽）。
  **改这些能力必须去 ../agent-harness 改**，本仓只剩适配层
  （`internal/engine/dispatch/guard.go`、`internal/engine/scheduler/harness_facade.go`）。
- **本仓 `go.mod` 有一行本地 replace** `github.com/yi-nology/agent-harness =>
  ../agent-harness`——外仓发布 v0.1.0 tag 后删除，回到「版本化引入、零 replace」。
- **拆分的完整设计与验证口径见 `../agent-harness/docs/SPLIT_PLAN.md`**，含一条
  关键结论：L2 机械抽取止于「编排状态模型归谁」——`model.Session` 37 字段带
  `Host`/`Cluster`/`TargetPending`/`Entry`/`PolicyMode` 等纯运维域语义，
  **只要它是宿主资产，环节执行机制就不可能下沉**。继续 L2 前先定编排状态契约。
- **门禁新增 god object 判据**：`docs/architecture-policy.yaml` 的
  `thresholds.max_methods_per_type`（当前 60，`god_object_scan_roots` 排除
  hz 生成码——`biz/` 里单个 client 接口就挂 190 方法，不排除真信号会被淹没）。
  `Scheduler` 是手写码唯一超限类型（165 方法），由 `make architecture-check` 持续监控。
- **已勘察但刻意不引的 5 个包（2026-10-18 批次三百四十六，勿重复调研）**：harness 有
  21 个包，本仓已引 16 个；剩下 `budget` / `offload` / `tooldisclose` / `toolfail` /
  `checkpoint` 经逐项对位后判定**不是本仓的重复实现，而是尚未激活的新能力**——硬引
  会让代码更复杂而非更简单。逐条理由：
  - `tooldisclose`：与本仓重叠面仅 `dedupTools` 一个 12 行去重函数，且 Catalog 存纯
    数据、去重对象是活 `tool.BaseTool`，换不掉；渐进披露要新增失败模式与 prompt 纪律。
  - `budget`：唯一真重叠是 `pressure.go` 的窗口/压力判定，但 `Classify` 与本仓三处
    **语义相反**（`capacity<=0` 判 Critical vs 本仓关闭、85% 一档 vs 75/90 两档、
    `Report` 拒绝 provider 回填 vs 本仓「取大」）——属行为变更，不是重构。
  - `toolfail`：唯一同构面是 `dispatchErrorClass`，但它吃错误**字符串**（且混进
    「已同域改派 X 仍失败」累积噪声）；`Classify` 走 error 链，而本仓无任何生产者发出
    分类错误（`tools_plane.go` 的 `errorAsObservation` 已把业务失败降级为文本观察），
    直接换会让瞬态跨域兜底全判 unknown 而失效。**先改生产者才是正解，顺序反了是净负**。
  - `offload`：附件 consumed 一次性语义已实现等效卸载（批次二百八十一已定性），落点要
    等多模态图片进上下文那天。
  - `checkpoint`：本仓链是**含并行分支的 DAG**，`BuildPlan` 的「线性连续前缀可信」模型
    不成立；且恢复语义相反——本仓 deny-by-default（重跑会产生重复环节与二次审批），
    `BuildPlan` 立论是「续跑而非重放」。
  - 但**判定式可以单独借**：`AnomalyDoneNotInGraph`（已完成项不在图内）已落地到
    `chain_resume.go` 的陈旧锚点裁剪，复用本仓既有的 `walkChainPaths` 走全量 path。

## 依赖矩阵：oekit + oagentkit 双矩阵对齐（2026-10-18）

两份机器可读清单是依赖面的**权威版本源**，改依赖前先查它们，别凭记忆：
`https://oekit.github.io/versions.json` / `https://oagentkit.github.io/versions.json`
（各自 llms.txt 是人读版，含 breakingIndex）。

- **`git.enjoye.top/enjoydream/agentkit` 已归零**（2026-10-18 批次三百四十五）：
  该门面仓在 oagentkit 侧已降级为「兼容门面，v1.x 后退役，新代码不要引」。
  本仓 14 个包 110 处引用改写到 10 个 oagentkit 模块（agent/guardx/llm/mcpkit/
  obs/queue/rag/runtime/skillkit/textx），**包名逐一同一，故零别名改动**；
  依赖图里不再有 enjoydream/agentkit。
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
- **别被 llms.txt 的「progress 撞名」误导本仓**：那条讲 `oekit/concurrency/progress`
  （阶段进度追踪器）与 `oagentkit/runtime/progress`（事件总线）语义相反；
  本仓两者都没引（曾疑似引 agentkit/progress，核实是模块缓存里的 agentkit 自身
  交叉引用，非本仓代码）。
- **grep 统计依赖面时必须排除仓内模块缓存**：沙箱把 GOMODCACHE 放在 `.gomodcache-mavis/`
  （仓内、已 gitignore），`grep -r` 会把缓存里的第三方源码算进来——本轮就因此把
  「1 处 agentkit/progress」误判成本仓调用点。用 Grep 工具（遵循忽略规则）或
  `git ls-files -co --exclude-standard` 才准。同理 `make fmt-check` 的 `gofmt -l .`
  在沙箱下会扫进缓存报假红，等价口径是排除 `.gomodcache-mavis`/`.gocache-mavis`。

## 本机构建环境（沙箱内会话必读，2026-10-17 实测踩平）

普通 shell 里 `go build` 直接跑即可；**代理沙箱会话必须显式指定工作区缓存**：

```bash
export GOMODCACHE=$PWD/.gomodcache-mavis GOCACHE=$PWD/.gocache-mavis
export GOPROXY=off GOPRIVATE='git.enjoye.top/*' CGO_ENABLED=0
unset GOFLAGS        # -mod=mod 会触发模块图重解析 → 需要联网，失败
```

- 两个缓存目录体积约 2.4GB，已在 `.gitignore`，**可安全删除**；删除后按
  `../agent-harness/docs/SPLIT_PLAN.md` §六 重建，否则本机无法离线构建。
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
  换 `GOMODCACHE=/tmp/...` 同样 `operation not permitted`。正确做法：**不跑 tidy**，
  改用 `go mod edit -droprequire/-require/-replace` 精确换依赖，再用 `go list -m all`
  核依赖图、用 `sed` 手工摘掉 direct 依赖上的 `// indirect` 标记（tidy 失败时
  新加的 require 会一律被标 indirect，误导 review）。


## 会话协作纪律（历史教训）

- 用户会并行开多个会话实时改文件：动手前看 git log/status；Edit 撞 "modified
  since read" 必须重读叠加；提交用 `git add <具体路径>`，**禁止 git add -A**
  （曾卷入 scratch 目录，实弹两次）。
- 中文文档批量 Edit 后 grep U+FFFD 自检。
- **macOS bash 3.2 多字节炸弹（2026-10-02 实弹在案）**：shell 脚本里 `$VAR` 后紧跟
  中文/全角字符（如 `"$MP_PROF）"`），bash 3.2 会把多字节首字节吞进变量名，
  `set -u` 下直接 `unbound variable` 崩掉整脚本——一律写 `${VAR}` 花括号形态；
  排查法：正则 `\$[A-Za-z_]\w*(?=[^\x00-\x7f])` 全文扫描。
