BIN      := bianque
ENV      ?= local
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
GIT_BRANCH := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')
# buildVersion 四件套的真实符号在 oekit/core/version（ekit 模块已迁移；旧路径 -X 对不存在
# 的符号静默无效 ⇒ /buildVersion 恒 dev/unknown，批613 实弹）
EKIT_VER   := github.com/oekit/core/version
# main.version 喂 -version flag；ekit/version 四件套喂 /buildVersion 端点（health 包内联渲染）。
LDFLAGS  := -s -w -X main.version=$(VERSION) \
	-X $(EKIT_VER).Version=$(VERSION) \
	-X $(EKIT_VER).BuildCommit=$(GIT_COMMIT) \
	-X $(EKIT_VER).BuildBranch=$(GIT_BRANCH) \
	-X $(EKIT_VER).BuildTime=$(BUILD_TIME)
# GOPRIVATE：私有模块（ekit/agentkit）走 direct 拉取并跳过校验和（GONOSUMCHECK 兼容旧写法）。
EXPORT   := GOPRIVATE='git.enjoye.top/*' GONOSUMCHECK='git.enjoye.top/*'
# BQ_TOOLS_BIN 工具面二进制（etc/config-*.yaml 经 ${BQ_TOOLS_BIN} 引用；tools/ 随仓，make tools-dist 构建后即位）。
BQ_TOOLS_BIN ?= $(CURDIR)/tools/dist/bianque-tools
# cover-gate 覆盖率阈值（internal/ 业务代码；生成层 biz/ 与 main.go 装配不计）。
COV_MIN  := 58

.PHONY: run build build-console console-build idl-gen ts-gen vet fmt-check lint test race cover cover-gate pack-lint doctor tools-dist web-test e2e eval-golden release-standalone architecture-check probe-check alert-metrics-check scheduler-pkg-check api-body-types-check ledger-sections-check makefile-refs-check ci-gate-parity-check ci-modes-check shell-var-boundary-check doctor-env-check deploy-gate-check deploy-preflight-check config-ref-check config-check vuln pkgcov-check pkgcov-baseline prompt-surface-check legacy-projection-check session-url-single-source-check web-lint ci-verify ci-static ci-web ci-go-test ci-deps verify check clean

run: ## 本地启动（standalone，默认 -env local；工具面缺 tools/dist 产物时告警降级，make tools-dist 构建）
	$(EXPORT) BQ_TOOLS_BIN='$(BQ_TOOLS_BIN)' go run . -env $(ENV)

tools-dist: ## 构建工具面二进制（tools/cmd/bianque-tools → tools/dist/；cross 产物同式）
	$(EXPORT) make -C tools build

tools-cross: ## 工具面交叉编译矩阵（darwin/arm64 + linux/amd64 + linux/arm64）
	$(EXPORT) make -C tools cross

tools-test: ## tools 包测试（monorepo 合并后随主门禁）
	$(EXPORT) go test ./tools/... -count=1

build: ## 编译本机二进制（控制台为回退单文件页）
	$(EXPORT) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

console-build: ## 控制台前端构建（web/dist；embedded_console 打包前置；pnpm 生态）
	cd web && pnpm install --frozen-lockfile && pnpm build

build-console: console-build ## 编译本机二进制（内嵌 React 控制台）
	$(EXPORT) CGO_ENABLED=0 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

architecture-check: ## 架构治理门禁（docs/architecture-policy.yaml 规则逐条执行；--report 看超长清单）
	go run ./cmd/tool archcheck $(if $(findstring --report,$(MAKECMDGOALS)),--report,)

probe-check: ## 探针语义一致性门禁（自动重启/流量准入探针不得指向 /health 深检——防回涨）
	@$(EXPORT) bash scripts/check-probe-semantics.sh

alert-metrics-check: ## 告警指标名一致性门禁（告警规则引用的指标必须在 internal/metrics 真有定义）
	@$(EXPORT) bash scripts/check-alert-metrics.sh

scheduler-pkg-check: ## 调度器簇包边界门禁（簇子包不得 import 根包；契约包必须 leaf）
	@$(EXPORT) bash scripts/check-scheduler-pkg-boundary.sh

api-body-types-check: ## 前端 API 请求体类型化门禁（post 的 body 须受 IDL Req 类型约束——防新增端点漏加）
	@test -f web/scripts/check-api-body-types.mjs || { \
		echo "api-body-types-check: 门禁脚本 web/scripts/check-api-body-types.mjs 缺失 —— 本门禁本次未执行"; \
		echo "  判据：脚本已随 070d0eea 入库，缺失即仓库损坏，不是「可以跳过」的理由（批次四百二十三）"; \
		exit 1; \
	}
	@cd web && node scripts/check-api-body-types.mjs

ledger-sections-check: ## 台账段号连续性门禁（§8.N 无缺口、无未登记重复——防并发部分暂存丢段落）
	@$(EXPORT) bash scripts/check-ledger-sections.sh

makefile-refs-check: ## Makefile 引用面一致性门禁（引用的仓内脚本须存在且已入库——防 fresh clone 必红）
	@$(EXPORT) bash scripts/check-makefile-refs.sh

ci-gate-parity-check: ## CI 门禁面一致性门禁（CI 声明面 ≡ Makefile 聚合面——防本地/CI 再次分叉）
	@$(EXPORT) bash scripts/check-ci-gate-parity.sh

ci-modes-check: ## 门禁面清单一致性门禁（docs/ci-modes.tsv ↔ Makefile 目标双向钉死——防清单漂移/门禁暗藏）
	@$(EXPORT) bash scripts/check-ci-modes.sh

shell-var-boundary-check: ## shell 变量名边界门禁（$var 后紧跟多字节字符 ⇒ bash 吸进变量名 ⇒ set -u 下崩）
	@$(EXPORT) bash scripts/check-shell-var-boundary.sh

doctor-env-check: ## doctor 运行期解析门禁（doctor 传给子进程的 BQ_TOOLS_BIN 须与 `make run` 同源——防 doctor 假红/无牙）
	@$(EXPORT) bash scripts/check-doctor-env.sh

deploy-gate-check: ## 部署后健康闸判定面门禁（内部部署脚本 的「验过了」必须为真——防发版假绿）
	@$(EXPORT) bash scripts/check-deploy-gate.sh

deploy-preflight-check: ## 发版连通性预检判定面门禁（目标不可达要在**编译前**就拦下并归因——防白烧构建窗口 + 防「发了一半」误判）
	@$(EXPORT) bash scripts/check-deploy-preflight.sh

web-lint: ## 前端静态检查（eslint；package.json 早有 lint 脚本，但此前**无门禁调用它**——已提交文件里的未用变量错误因此长期无人拦）
	@cd web && { [ -d node_modules ] || { echo "web/node_modules 未安装：cd web && pnpm install"; exit 1; }; } && pnpm lint

# ── 门禁清单的**单一事实源**（批次四百二十三）─────────────────────────────
# 本仓的门禁清单只写在**一处**：ci-verify 的依赖行。
#   本地提交前：make verify     = ci-verify + lint
#   CI         ：make ci-verify + golangci-lint action（lint 判据源 = .golangci.yml）
#   ⇒ 新增门禁只改这一行；本地与 CI 不会再分叉。
#
# ⚠️ 此前 **check 与 verify 互为盲区**（check 有 race/cover-gate/tenant-check/
#    guard-check/probe-check/alert-metrics-check/scheduler-pkg-check/config-*，
#    却无 architecture-check/web-test；verify 反之）⇒「本地跑的那套」与
#    「CI 跑的那套」从来不是同一套。而 CI 又**只跑自己手搓的 6 步**，
#    仓内门禁一个都不进 CI ⇒ 门禁恒红无人知（makefile-refs-check 从
#    070d0eea 起红了 37 个提交即其实例）。详见 scripts/check-ci-gate-parity.sh。
#
# ci-verify **刻意不含**的三项及理由（都是有意排除，不是漏项）：
#   - lint        → CI 用 golangci-lint action 承担（判据源是 .golangci.yml，
#                   不是命令行；版本钉 v2.14.0 与本地一致，见 .gitea/workflows/ci.yml）。
#   - race        → CI 单独一步 `make race`（全仓 -race 很慢，与 cover-gate
#                   的 internal/... 覆盖重叠，拆开跑更清晰）。
#   - tools-test  → 已被 CI 的 `go test ./...` 覆盖；**并行双跑会引入竞态**
#                   （01500ce8「双跑竞态」在案）。
# ── 门禁面（批次五百四十八）───────────────────────────────────────────────────
# 清单的**单一事实源 = docs/ci-modes.tsv**（scripts/check-ci-modes.sh 双向钉死本文件与清单：
# mode 目标存在、目标依赖集 == 声明集、每道门禁恰好属于一个 mode、ci-verify 只依赖 mode）。
# 分面依据 = 执行面所需环境与耗时（dsh 的 job 拆分依据）：纯静态（秒级）/ 前端（需 pnpm）/
# Go 测试（慢）/ 依赖漏洞（需 govulncheck）。
ci-static: fmt-check vet architecture-check api-body-types-check \
	ledger-sections-check makefile-refs-check doctor-env-check deploy-gate-check \
	deploy-preflight-check \
	rbac-check guard-check probe-check alert-metrics-check \
	scheduler-pkg-check config-ref-check config-check pack-lint event-check write-owner-check \
	prompt-surface-check legacy-projection-check session-url-single-source-check ci-gate-parity-check shell-var-boundary-check ci-modes-check ## 静态与结构类门禁（只需 Go 工具链；秒级）

ci-web: web-test web-lint ## 前端门禁（需 node/pnpm）

ci-go-test: cover-gate pkgcov-check ## Go 测试与覆盖率面（慢）

ci-deps: vuln ## 依赖漏洞面（需 govulncheck）

ci-verify: ci-static ci-web ci-go-test ci-deps ## CI 门禁聚合（= 四道面的并集；判据源单一：本地 make verify 与 CI 跑同一份清单）

verify: ci-verify lint ## 提交前门禁聚合（本地；= CI 门禁面 + lint；lint 判据源 .golangci.yml）

idl-gen: ## IDL 变更后重建 biz 层（hz update 增量：新方法 append，已有 handler 体不覆盖；与 ts-gen 成对跑）
	$(EXPORT) hz update --idl idl/bianque.thrift

ts-gen: ## IDL 变更后重建前端 wire 类型（idl/*.thrift → web/src/types/api；与 idl-gen 成对跑，漂移由 ts 契约测试拦截）
	$(EXPORT) go run ./cmd/tool ts-gen --idl idl --out web/src/types/api

event-gen: ## 事件词汇表生成（Go kinds.go → web/src/types/eventkinds.ts；与 ts-gen 分文件产出，勿合并）
	$(EXPORT) go run ./cmd/tool event-gen --out web/src/types/eventkinds.ts

event-check: ## 事件载荷字面量门禁（裸 map[string]any 只准出现在 internal/engine/events；豁免见 docs/EVENT_PAYLOAD_ALLOWLIST.txt）
	$(EXPORT) go run ./cmd/tool event-check

config-ref: ## 生成配置参考文档（internal/conf 结构体 → docs/CONFIG_REFERENCE.md；改配置面后重跑）
	$(EXPORT) go run ./cmd/tool config-ref --conf internal/conf --out docs/CONFIG_REFERENCE.md

config-ref-check: ## 配置参考文档漂移检查（与结构体不一致即非零退出；门禁也由 go test 兜底）
	$(EXPORT) go run ./cmd/tool config-ref --conf internal/conf --out docs/CONFIG_REFERENCE.md --check

config-check: ## 配置静态预检（仓内全部配置 vs 当前版本：未知键/结构错误；纯只读，不连 DB 不起服务）
	$(EXPORT) go run ./cmd/tool config-check -all

fmt-check:
	# 只扫 **git 跟踪的 .go 文件**。
	#
	# 为什么不用 `gofmt -l .`（2026-10-20 实弹，原实现恒红）：
	#   1. gofmt **不认 .gitignore**——仓内 .gomodcache-mavis/ / .gocache-mavis/
	#      （离线构建缓存）里的第三方源码会被扫进去，它们未按本仓风格格式化，
	#      于是门禁恒红；
	#   2. 更糟的是那些缓存里含**故意语法错误的测试数据**
	#      （golang.org/x/tools 的 packagestest testdata），
	#      gofmt 解析它们直接报 "expected ';', found '.'"；
	#   3. .superpowers/ 下的历史快照同理。
	# 这三类都是**假红**，而假红是门禁的头号死法：团队会开始用 nolint 绕它，
	# 绕过的门禁等于没有门禁。
	#
	# 改用 git ls-files 驱动：门禁只管**本仓源码**（已跟踪的文件），
	# 语义精确且与提交内容一一对应——未提交的新文件也能被扫到（git ls-files 列出
	# 已 add 的文件，未 add 的新文件不在其中，故用 --cached --others 合并）。
	@git ls-files --cached --others --exclude-standard '*.go' \
		| grep -v '^\.superpowers/' \
		| xargs -r gofmt -l > /tmp/bianque-fmt-$$.txt 2>/dev/null; \
	if [ -s /tmp/bianque-fmt-$$.txt ]; then \
		echo "gofmt 未格式化文件:"; cat /tmp/bianque-fmt-$$.txt; rm -f /tmp/bianque-fmt-$$.txt; exit 1; \
	fi; \
	rm -f /tmp/bianque-fmt-$$.txt

lint: ## golangci-lint 静态检查（errcheck/govet/staticcheck/ineffassign；未安装时明确报错退出）
	@command -v golangci-lint >/dev/null 2>&1 || { echo "golangci-lint 未安装：brew install golangci-lint"; exit 1; }
	$(EXPORT) golangci-lint run ./...

vet:
	$(EXPORT) go vet ./...

test:
	$(EXPORT) go test ./... -count=1

race:
	$(EXPORT) go test ./... -race -count=1

cover: ## internal/ 覆盖率明细
	$(EXPORT) go test ./internal/... -coverprofile=coverage.out -count=1
	go tool cover -func=coverage.out | tail -1

cover-gate: ## 覆盖率阈值门禁：低于 COV_MIN 则失败（此前 cover 永不红，门禁形同虚设）
	@$(EXPORT) go test ./internal/... -coverprofile=coverage.out -count=1 > /tmp/bianque-cover-gate-$$.txt 2>&1 || \
		{ echo "internal 测试失败（失败详情见下）:"; cat /tmp/bianque-cover-gate-$$.txt; rm -f /tmp/bianque-cover-gate-$$.txt; exit 1; }; \
	rm -f /tmp/bianque-cover-gate-$$.txt
	@total=$$(go tool cover -func=coverage.out | tail -1 | awk '{print substr($$3, 1, length($$3)-1)}'); \
	echo "internal 覆盖率: $$total% (门槛 $(COV_MIN)%)"; \
	awk -v t="$$total" -v m="$(COV_MIN)" 'BEGIN { exit (t+0 >= m+0) ? 0 : 1 }' || \
	{ echo "覆盖率 $$total% 低于阈值 $(COV_MIN)%"; exit 1; }

vuln: ## 依赖漏洞门禁（govulncheck 代码可达漏洞须在 docs/VULN_ALLOWLIST.txt 登记；豁免过期即红；批次五百零五）
	@$(EXPORT) bash scripts/check-vuln.sh

pkgcov-check: cover-gate ## 逐包覆盖率 ratchet 门禁（各包不得低于基线−1 点；新包≥70%；批次五百零六）
	@$(EXPORT) bash scripts/check-pkg-coverage.sh

pkgcov-baseline: cover-gate ## 更新逐包覆盖率基线（覆盖率**提升**后跑；下降须显式 bash scripts/check-pkg-coverage.sh --update --allow-drop）
	@$(EXPORT) bash scripts/check-pkg-coverage.sh --update

guard-check: ## 纪律门禁（锁纪律 / 迁移兼容 / runbook 命令可执行性；批次三百七十二）
	$(EXPORT) go run ./cmd/tool guard-check

tenant-manifest: ## 租户表登记面清单重生成（tenantpolicy 注册表 → docs/tenant_tables.txt；判定不在这里——一致性由 manifest_sync_test 判、登记面三条由 architecture-check 的 tenant_gate 判）
	$(EXPORT) go run ./cmd/tool tenant-manifest -o docs/tenant_tables.txt

rbac-check: ## 权限矩阵反漂移门禁（能力词须有生产消费点；矩阵单调/词表闭合；handler 层禁裸角色比较；批次四百三十八）
	$(EXPORT) go run ./cmd/tool rbac-check

write-owner-check: ## 状态列写者单源门禁（docs/write-owners.yaml × AST 扫描；第二个写者即红；批次五百一十四）
	$(EXPORT) go run ./cmd/tool write-owner-check

prompt-surface-check: ## 模型可见文本面门禁（预算 ratchet / 未完成标记 / 未渲染模板 / includes 重复；批次五百一十五）
	$(EXPORT) go run ./cmd/tool prompt-surface-check

session-url-single-source-check: ## 会话 URL 写点单源门禁（#/sessions/<id> 的写只准在 selectSession 单源；第二写点/删单源即红——D1 结构防线）
	@$(EXPORT) bash scripts/check-session-url-single-source.sh

legacy-projection-check: ## 视图层直引派生工具门禁（派生逻辑单源=runtime/projections；直引即红；豁免=docs/LEGACY_PROJECTION_ALLOWLIST.txt；批次五百五十六 P3-c）
	@$(EXPORT) bash scripts/check-legacy-projection-paths.sh

pack-lint: ## 领域包静态校验（与 reload 同一矩阵；./experts 优先，缺目录回退内嵌 seed）
	go run ./cmd/tool pack-lint

doctor: ## 平台自检（一条命令看全貌：工具面二进制/领域包/架构门禁/IDL 漂移/配置；有问题非零退出，CI 可感知）
	@$(EXPORT) CGO_ENABLED=0 ./scripts/doctor.sh "$(BQ_TOOLS_BIN)"





check: ci-verify race tools-test ## 完成度门禁聚合（DONE_CHECKLIST §2；门禁清单源 = ci-verify）


web-test: ## 前端单测（vitest；**经 scripts/run-web-test.sh**：输出落文件(verbose reporter，可定位卡点) + 计时 + 超时看门狗(超预算即带诊断 exit 124) + 并发 pnpm 预检——批次五百五十六收官实弹：裸跑被拖到 900s 超时且零诊断（输出被管道吞掉 + 机器被并发榨干），故把「可诊断」与「不踩并发」钉进执行入口；worker 上限在 vite.config.ts 的 maxWorkers，不走 CLI——**pnpm 不转发 CLI 参数给 vitest**，实测 `pnpm test -- <文件>` 不过滤 ⇒ 批四百六十把上限挪进配置，消掉「4 文件渲染超时假红」；testTimeout=15s 裕度同在 vite.config 段〔批二百四十八〕）
	@bash scripts/run-web-test.sh

e2e: ## 端到端验收（mock 模式一键跑 DONE_CHECKLIST §1 核心用例）
	./scripts/e2e-acceptance.sh

eval-golden: ## 金标准评测（真实 LLM 消耗额度；20 工单，见 scripts/eval-golden/README.md）
	@echo "⚠ 真实 LLM 评测：确认已导出 key（缺 key 会静默回退 mock，评测无效）"
	go run ./cmd/eval golden

tidy:
	$(EXPORT) go mod tidy

release-standalone: console-build ## 双平台免 CGO 交叉编译（内嵌控制台）+ sha256 清单
	mkdir -p bin/release
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-arm64 .
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-amd64 .
	cd bin/release && shasum -a 256 * > sha256sums.txt

clean:
	rm -rf bin coverage.out

oss-sync: ## 开源出口同步器（只 commit 不 push；OSS_REPO_DIR=公开仓 worktree 路径）
	CGO_ENABLED=0 go run ./internal/tooling/ossync --policy oss-sync-policy.yaml --public-repo $(OSS_REPO_DIR)

oss-sync-verify: ## 开源出口禁词复验（verify-only，当前树导出预检）
	CGO_ENABLED=0 go run ./internal/tooling/ossync --verify-only
