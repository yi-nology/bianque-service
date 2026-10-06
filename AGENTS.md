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

## 会话协作纪律（历史教训）

- 用户会并行开多个会话实时改文件：动手前看 git log/status；Edit 撞 "modified
  since read" 必须重读叠加；提交用 `git add <具体路径>`，**禁止 git add -A**
  （曾卷入 scratch 目录，实弹两次）。
- 中文文档批量 Edit 后 grep U+FFFD 自检。
- **macOS bash 3.2 多字节炸弹（2026-10-02 实弹在案）**：shell 脚本里 `$VAR` 后紧跟
  中文/全角字符（如 `"$MP_PROF）"`），bash 3.2 会把多字节首字节吞进变量名，
  `set -u` 下直接 `unbound variable` 崩掉整脚本——一律写 `${VAR}` 花括号形态；
  排查法：正则 `\$[A-Za-z_]\w*(?=[^\x00-\x7f])` 全文扫描。
