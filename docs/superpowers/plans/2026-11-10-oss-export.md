# 扁鹊开源版（tuxbuddy/bianque）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development
> (recommended) or superpowers:executing-plans to implement this plan task-by-task.
> Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 落地开源版三件套：源侧净字（~15 文件）+ 同步器（ossync + policy + 门禁）+ 公开侧自有件 staging。

**Architecture:** 同步器=确定性单向变换（git archive HEAD → 排除 → 模块路径前缀重写 → 禁词
fail-closed 扫描 → 管辖面 manifest 写入 → 构建门 → 机械提交，只 commit 不 push）。
公开仓两区制：管辖面 vs 公开侧自有件（源单 deploy/oss/，永不导出）。

**Tech Stack:** Go（internal/tooling/ossync，参照 kbclean/tenantcheck 同域形态）；
yaml.v3（policy 解析，本地最小 strict 解码）；exec git（archive/commit，测试夹具=真实 mini 仓）。

**Spec:** docs/superpowers/specs/2026-11-10-oss-export-design.md（§3 排除/残余清单、§4 policy schema、
§5 算法 12 步、§6 净字清单、§8 验收表 A1–A9——执行者必读，本计划不重复其内容）

**批次:** 五百五十一（已领，spec 已提交 49cbe13f）

## Global Constraints

- 一切 go build/test 带 `CGO_ENABLED=0`；沙箱会话先 export GOMODCACHE/GOCACHE 到仓内 mavis 缓存、
  GOPROXY=off（AGENTS.md 本机构建环境节）。
- 提交只 `git add <具体路径>`，禁止 git add -A；**tools_plane.go 正被并行会话修改**，
  Task 1 碰它前先 `git diff` 核查是否仍在途，在途则跳过该件留待补批。
- 提交信息主题与 BATCHES.md 行一致（批次五百五十一系列）。
- 禁词/重写对的唯一事实源=spec §4；本计划与代码都不得自持第二份字面量清单。
- policy 文件自身随导出；ossync 代码不内嵌任何禁词/路径字面量（全部从 policy 读）。

### Task 1: 源侧净字——Go 注释/夹具（10 件 + tools_plane.go 避让核查）

**Files:**
- Modify: internal/engine/runner/tools_plane_variant_test.go（9 处）
- Modify: internal/engine/runner/runner_target_render_test.go（9 处）
- Modify: internal/engine/scheduler/target/target.go（3）/ target_test.go（5）
- Modify: internal/agents/registry.go（1）
- Modify: internal/engine/runner/assemble.go（1）
- Modify: internal/service/chain/chain_svc.go（1）/ chain_svc_test.go（1）
- Modify: internal/mcpclient/assemble_test.go（1）
- 摘录追加: BATCHES.md 尾部「净字摘录（批次五百五十一）」段

**Interfaces:**
- Produces: 导出面零禁词残余（除模块路径行）；后续 ossync 禁词门禁以此为基础假设。

**步骤:**
- [ ] 1.1 `grep -nE '\brd1\b|\brd2\b|kylin\.me|jihulab' <上列逐件>` 逐件定位命中行，
  先逐件把命中行原文追加进 BATCHES.md 摘录段（叙事不丢）。
- [ ] 1.2 逐件改写：rd1→cluster-a、rd2→cluster-b；「实弹」类内网叙事压缩为中性描述
  （例：「rd2 集群实弹：变体真切到 rd2、数据全对」→「变体集群实测：真切到变体、数据全对」）。
  **只改注释与字符串字面量；断言逻辑/键名/标识符不动**（rd1/rd2 若出现在断言键里，
  夹具与断言成对改，跑测试确认语义不变）。
- [ ] 1.3 tools_plane.go 单独核查：`git diff internal/engine/runner/tools_plane.go` 若非空
  （并行会话在途）⇒ 本件跳过并在台账行备注「净字补批」；若干净 ⇒ 按同法处理（2 处）。
- [ ] 1.4 跑受影响包测试：CGO_ENABLED=0 go test ./internal/engine/runner/... ./internal/engine/scheduler/target/...
  ./internal/agents/... ./internal/service/chain/... ./internal/mcpclient/...（红=夹具断言被误改，回查 1.2）
- [ ] 1.5 复扫：1.1 的 grep 全仓复跑，仅剩 Makefile/README/seed（Task 2/3 处理）⇒ commit
  （git add 上述逐件路径 + BATCHES.md）。

### Task 2: 源侧净字——web 夹具 + Makefile

**Files:**
- Modify: web/src/components/session/TargetPendingCard.test.tsx（3 处）
- Modify: Makefile（2 处，性质待核）

**步骤:**
- [ ] 2.1 `grep -nE '\brd1\b|\brd2\b' web/src/components/session/TargetPendingCard.test.tsx`
  定位 3 处夹具字符串；rd1→cluster-a、rd2→cluster-b（只改字符串，断言不动）；
  `cd web && npx vitest run src/components/session/TargetPendingCard.test.tsx`（红=误改断言）。
- [ ] 2.2 `grep -n 215 Makefile` 核性质：
  - 注释 ⇒ 改中性表述；
  - `deploy-215`/`forward-215`/`set-pricing-215` 目标行 ⇒ 目标名中性化有连锁（目标被
    deploy 流程文档引用），**改判排除导出**：把 Makefile 加进 policy exclude 不可行（Makefile
    是构建入口必须导出）⇒ 改为「目标行保留、导出侧 line-filter 删行」⇒ 在 policy 增加
    `line_filters: {Makefile: 'deploy-215|forward-215|set-pricing-215|oss-sync'}` 支持
    （ossync Task 4 实现该能力），并同步在 spec §4 补一行 schema 说明。
- [ ] 2.3 `grep -cE '^\s*(oss-sync|deploy-215)' Makefile` 确认 oss-sync 目标行（Task 9 将新增）
  与 deploy-215 族；`make architecture-check` 红=误伤构建面 ⇒ 还原重改。
- [ ] 2.4 commit（Makefile + web 夹具件）。

### Task 3: seed 残余改上游 hub + seed-sync 回填

**Files:**
- Modify(hub 仓): os-basics 包内 CHANGELOG.md（5 处）/ k8s-health/prompt.md（4 处）
- Modify(本仓): internal/agents/seed/os-basics/ 两同名文件（seed-sync 回填产物）

**步骤:**
- [ ] 3.1 定位 hub 本地仓：`ls -d ~/my_project/*hub* /Users/zhangyi/my_project/bianque-hub` 找 clone；
  没有则 `git clone https://github.com/yi-nology/bianque-hub`（内容资产仓，main 仅限内容资产）。
  先核 hub 树干净：`cd <hub> && git status`。
- [ ] 3.2 hub 侧改写：os-basics CHANGELOG.md / k8s-health/prompt.md 的 rd1/rd2 与 sess- 内网叙事
  同 Task 1 法则（rd1→cluster-a、rd2→cluster-b，叙事中性化；prompt.md 的 k8s-health 判据语义不动）。
- [ ] 3.3 hub 侧 pack-lint：`bq-markettool pack-lint`（在无 experts/ 的 cwd 下走内嵌源）或按
  AGENTS.md 内容资产单源纪律的既定流程跑；绿 ⇒ hub commit+push（内容仓，main 直推是既定惯例）。
- [ ] 3.4 本仓回填：`go run ./cmd/tool seed-sync --hub <hub路径> --apply`（确切子命令形态先
  `go run ./cmd/tool seed-sync -h` 核）⇒ `git status` 应只见 internal/agents/seed/os-basics/ 两件
  变化 + skills-lock.json 计数不变（36 文件锁不变）。
- [ ] 3.5 `CGO_ENABLED=0 go build ./...` + packlint 相关测试 ⇒ commit（本仓 seed 回填件）。

### Task 4: ossync 骨架——policy 严格解析 + 禁词扫描（TDD）

**Files:**
- Create: internal/tooling/ossync/main.go（入口，flags：--source --public-repo --policy --verify-only --dry-run）
- Create: internal/tooling/ossync/policy.go（Policy 结构 + 严格解析）
- Create: internal/tooling/ossync/export.go（archive→filter→rewrite）
- Create: internal/tooling/ossync/forbidden.go（扫描）
- Test: internal/tooling/ossync/*_test.go（同包）

**Interfaces:**
- Produces:
  - `type Policy struct { Public PublicCfg; Rewrite []RewriteRule; RewriteExtensions []string; Exclude, Include []string; LineFilters map[string]string; Forbidden []ForbiddenRule; ManagedManifest string }`
  - `type PublicCfg struct { Repo, CommitTemplate string }`
  - `type RewriteRule struct { From, To string }`
  - `type ForbiddenRule struct { Name, Pattern string; Allowlist []string }`
  - `func LoadPolicy(path string) (*Policy, error)` —— 未知键/坏正则=error（A5）
  - `func Scan(tree map[string][]byte, rules []ForbiddenRule) []Finding`；`type Finding struct{ File string; Line int; Rule string; Snippet string }`
- [ ] 4.1 写失败测试：policy 未知键报错、坏正则报错、合法最小 policy 通过；
  Scan 对含 kylin.me 的 tree 返回命中（file/line/rule 正确）、allowlist 命中=放行**但进
  `Findings.Allowed` 留痕**（放行不留痕=假账，AGENTS.md 批四百二十三纪律）。
- [ ] 4.2 跑测确认 FAIL（undefined: LoadPolicy/Scan）。
- [ ] 4.3 实现 policy.go（yaml.v3 Unmarshal 到 yaml.Node 先走键白名单校验，~40 行本地实现，
  **不 import internal/conf**——tooling 包自含惯例）+ forbidden.go（RE2，逐文件逐行）。
- [ ] 4.4 跑测 PASS；commit。

### Task 5: ossync 导出面——archive/排除/重写（TDD）

**Files:**
- Modify: internal/tooling/ossync/export.go
- Test: internal/tooling/ossync/export_test.go

**Interfaces:**
- Consumes: Policy（Task 4）
- Produces:
  - `func Export(sourceRepo string, pol *Policy) (map[string][]byte, error)` —— 在 sourceRepo 跑
    `git archive HEAD`（exec），tar 解包内存态；exclude 目录/文件 glob 剔除后，include 文件级拉回；
    rewrite_extensions 集合内做字节前缀替换（RewriteRule.From→To）。
  - `func filterPath(rel string, pol *Policy) bool`
  - `func rewriteContent(name string, b []byte, pol *Policy) []byte`
- [ ] 5.1 失败测试夹具：t.TempDir() 内 `git init` mini 仓 + 提交样例文件
  （main.go 含模块路径 import、docs 内部件、Makefile 含 deploy-215 行、README、etc 配置件），
  断言 Export 结果：模块路径已重写、exclude 件不在、include 拉回、line_filters 删行生效。
- [ ] 5.2 跑测 FAIL ⇒ 5.3 实现 export.go ⇒ 5.4 跑测 PASS ⇒ 5.5 commit。

### Task 6: ossync 写入面——管辖面/manifest/幂等/自毁保护（TDD）

**Files:**
- Create: internal/tooling/ossync/apply.go（写入+manifest）
- Test: internal/tooling/ossync/apply_test.go

**Interfaces:**
- Consumes: Export（Task 5）、Scan（Task 4）
- Produces:
  - `type Manifest struct { Version int; Managed []string; InternalSHA string }`
  - `func Apply(publicRepo string, tree map[string][]byte, m *Manifest, pol *Policy) (changed bool, err error)`
    —— 读 publicRepo/.oss-managed.json（不存在=空管辖面）→ 删管辖面内已消失路径 → 写新树 →
    重算管辖面（本次写入面 ∪ 上次面∩新树 + manifest 自身）→ manifest 内非空 managed 时
    `git add` 逐路径（不含 manifest 外路径）→ 空变更=false。
  - `func guardSelfSync(sourceRepo, publicRepo string, pol *Policy) error` —— 源仓 go.mod module
    == policy.public.repo ⇒ error（A3）
- [ ] 6.1 失败测试（tmpdir mini 公开仓）：A4 公开侧自有件保护（预置 LICENSE/README 后跑 Apply，
  断言两件字节级不变、managed 不含它们）；A8 幂等（二次 Apply changed=false）；删除语义
  （源删文件后 Apply 同步删管辖面内该文件）；A3 自毁保护（源仓 go.mod module 与
  policy.public.repo 同值 ⇒ guardSelfSync 报错，端到端非零退出）。
- [ ] 6.2 跑测 FAIL ⇒ 6.3 实现 apply.go ⇒ 6.4 跑测 PASS ⇒ 6.5 commit。

### Task 7: ossync 收口——构建门 + commit + main 装配 + 策略文件落地

**Files:**
- Create: internal/tooling/ossync/buildgate.go（go build ./... 于公开树，CGO_ENABLED=0，fail-closed）
- Create: internal/tooling/ossync/main.go（装配：LoadPolicy→guardSelfSync→Export→Scan(fail-closed)
  →--verify-only 退出→Apply→changed 才 buildgate→commit（模板渲染 InternalSHA/Date，exec git；
  不 push）→幂等 no-op）
- Create: docs/oss-sync-policy.yaml（**内容=spec §4 YAML 逐字**；exclude 初稿=spec §3 排除清单
  + deploy/oss/；docs include 白名单候选=spec §3；215/secret-shapes allowlist 留空数组）
- Test: internal/tooling/ossync/main_test.go（mini 仓端到端：全流程跑通 + A2 反向：夹具树注入
  kylin.me ⇒ 端到端非零退出且 stderr 含 文件:行+规则名；A6：注入含 git.enjoye.top 的 .go 件 ⇒ 红）
- [ ] 7.1 失败测试（端到端 mini 仓）：正向全流程 + A2 反向（夹具树注入 kylin.me ⇒ 非零退出
  且 stderr 含 文件:行+规则名；**变异验证**：临时从 policy 删一条 forbidden 规则 ⇒ 漏拦=判据无牙
  证明，随后还原）+ A6（注入含 git.enjoye.top 的 .go 件 ⇒ 红）+ A7（公开树放行一个语法坏 .go
  ⇒ 构建门红 ⇒ sync 拒绝 commit 且公开仓 HEAD 不动）。
- [ ] 7.2 跑测 FAIL ⇒ 7.3 实现 ⇒ 7.4 跑测 PASS ⇒ 7.5 commit。
- [ ] 7.6 真仓预检（不写公开仓）：`go run ./internal/tooling/ossync --verify-only --dry-run`——
  对当前 HEAD 导出树跑禁词扫描，**用真扫描结果校准 policy**：命中件逐个判 exclude/源侧净字/
  allowlist 留痕三选一；迭代至零命中（这是 policy 首次真值校准步，spec §3「终版以扫描为准」的落地点）。

### Task 8: Makefile `oss-sync` 目标 + 真仓实跑 A1

**Files:**
- Modify: Makefile（新增 oss-sync 与 oss-sync-verify 两目标，参照既有 check-* 目标形态）
- 步骤:
- [ ] 8.1 加目标：
```make
oss-sync:
	CGO_ENABLED=0 go run ./internal/tooling/ossync --policy docs/oss-sync-policy.yaml --public-repo $(OSS_REPO_DIR)

oss-sync-verify:
	CGO_ENABLED=0 go run ./internal/tooling/ossync --policy docs/oss-sync-policy.yaml --verify-only --dry-run
```
- [ ] 8.3 A1 实跑：tmpdir `git init` 公开仓 → `make oss-sync OSS_REPO_DIR=<tmp>` 全流程绿
  （构建门过=公开树 go build 绿）⇒ 二跑幂等 no-op ⇒ commit Makefile。
- [ ] 8.4 复扫全仓：1.1 grep 复跑（残余应仅剩 README.md/AGENTS.md/BATCHES.md 等排除件内命中）。

### Task 9: deploy/oss/ 公开侧自有件 staging

**Files:**
- Create: deploy/oss/LICENSE（Apache-2.0 全文，https://www.apache.org/licenses/LICENSE-2.0.txt）
- Create: deploy/oss/README.md（公开版：what/why/quickstart/架构；结构参照内部 README 骨架但叙事重写，
  禁词零命中；quickstart 一节给出 docker compose + 默认 config 路径）
- Create: deploy/oss/CHANGELOG.md（stub：v0.1.0 公开首发条目占位，说明公开侧按发布节奏手写）
- Create: deploy/oss/CONTRIBUTING.md（公开版纪律：门禁清单=make check 聚合 + architecture-check、
  提交纪律、e2e 运行法；承接 AGENTS.md 公开面）
- Create: deploy/oss/SECURITY.md / CODE_OF_CONDUCT.md（标准件）
- Create: deploy/oss/quickstart/docker-compose.yml（服务=bianque 单实例 + 可选 PG profile；
  SQLite 缺省零依赖起步）
- Create: deploy/oss/BOOTSTRAP.md（程序：GitHub 建仓（tuxbuddy org 下 bianque，Apache-2.0 +
  默认分支 master）→ clone → 复制 deploy/oss/ 件到位 → make oss-sync OSS_REPO_DIR=<path> →
  自检（go build 绿 + verify-only 绿 + git log 无禁词）→ **push 前停下：push=用户显式外向动作**）
- [ ] 9.1 逐件写内容（README 的 quickstart 步骤须与 quickstart compose 一致；compose 里镜像名/
  服务名用中性名）；全部用 ossync verify-only 自检禁词零命中。
- [ ] 9.2 commit。

### Task 10: 公开仓 CI/release workflow + bootstrap 自检脚本

**Files:**
- Create: deploy/oss/.github/workflows/ci.yml（job1 禁词门禁=ossync --verify-only --dry-run 对当前树；
  job2 build+test 抽样：CGO_ENABLED=0 go build ./... + go test 抽样 ./internal/... 快速集；
  job3 web：pnpm install+build；全部 PR + push master）
- Create: ci.yml 含 release job（tag 触发：goreleaser 或 make cross 形态——**实施时先看仓内
  `make -C tools cross` 形态再定**，首版可只出二进制产物 artifact）
- Create: deploy/oss/scripts/verify-public-tree.sh（bootstrap 自检：go build + verify-only +
  git log 全提交信息过禁词扫描，exit 非零即拦）
- [ ] 10.1 workflow YAML 用 python yaml.safe_load 校验可解析；ossync verify-only 在公开树形态
  的调用约定与 Task 7 实现一致（verify-only 在公开仓内跑=只扫当前树+policy 解析）。
- [ ] 10.2 verify-public-tree.sh 用 `bash -n` + 实跑校验。
- [ ] 10.3 commit。

### Task 11: AGENTS.md 出口例外修订 + 台账收官 + 全门禁

**Files:**
- Modify: AGENTS.md 架构治理节（「平台代码不上 GitHub」处加出口例外三句）
- Modify: BATCHES.md（五百五十一行状态列更新为「已完成（工具+净字+staging 落地；公开仓创建/push 待用户）」）
- [ ] 11.1 AGENTS.md 修订（在「平台代码**不上 GitHub 任何形态**（主仓 origin=Forgejo …）」句后追加）：
```
**OSS 出口例外（批次五百五十一）**：开源出口单源=github.com/tuxbuddy/bianque，**仅经 oss-sync
同步器导出**（策略单源 docs/oss-sync-policy.yaml + internal/tooling/ossync；只 commit 不 push），
**禁直推 GitHub 任何形态**（直推会绕过禁词门禁与管辖面）；公开侧自有件源单=deploy/oss/；
公开仓创建与 push=用户显式外向动作。此例外只适用于 tuxbuddy/bianque；hub 仓 main 仅限内容资产。
```
- [ ] 11.2 全门禁：`make architecture-check` + `CGO_ENABLED=0 go build ./...` + 受影响包测试 +
  `make console-build && CGO_ENABLED=0 go build ./...` 成对（web 夹具改动后）+
  `go run ./internal/tooling/ossync --verify-only --dry-run` 零命中。
- [ ] 11.3 台账行更新 + commit（AGENTS.md + BATCHES.md）。
