BIN      := bianque
ENV      ?= local
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
GIT_BRANCH := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u '+%Y-%m-%dT%H:%M:%SZ')
EKIT_VER   := git.enjoye.top/enjoydream/ekit/version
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

.PHONY: market-harvest market-convert market-test market run build build-console console-build idl-gen vet fmt-check lint test race cover cover-gate pack-lint tools-dist web-test e2e eval-golden release-standalone architecture-check clean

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
	python3 scripts/arch-check.py $(if $(findstring --report,$(MAKECMDGOALS)),--report,)

verify: fmt-check vet lint architecture-check web-test ## 提交前门禁聚合（对标 ZCode verify:pre-push：本地与 CI 同一条命令）

idl-gen: ## IDL 变更后重建 biz 层（hz update 增量：新方法 append，已有 handler 体不覆盖）
	$(EXPORT) hz update --idl idl/bianque.thrift

fmt-check:
	@test -z "$$(gofmt -l . | grep -v '^\.superpowers/')" || (echo "gofmt 未格式化文件:" && gofmt -l . | grep -v '^\.superpowers/' && exit 1)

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
	$(EXPORT) go test ./internal/... -coverprofile=coverage.out -count=1 >/dev/null
	@total=$$(go tool cover -func=coverage.out | tail -1 | awk '{print substr($$3, 1, length($$3)-1)}'); \
	echo "internal 覆盖率: $$total% (门槛 $(COV_MIN)%)"; \
	awk -v t="$$total" -v m="$(COV_MIN)" 'BEGIN { exit (t+0 >= m+0) ? 0 : 1 }' || \
	{ echo "覆盖率 $$total% 低于阈值 $(COV_MIN)%"; exit 1; }

pack-lint: ## 领域包静态校验（与 reload 同一矩阵；./experts 优先，缺目录回退内嵌 seed）
	go run ./cmd/pack-lint

market-harvest: ## OpenOcta 三注册表收割到本地镜像（devops 范围；重跑覆盖刷新+增量 diff）
	go run ./cmd/bq-markettool harvest -scope devops

market-convert: ## mirror+curation → 归化领域包 + 员工 MCP 片段 + 报告
	go run ./cmd/bq-markettool convert

market-test: ## markettool 单元+fixture 测试
	go test ./cmd/bq-markettool/

market: market-test market-harvest market-convert pack-lint ## 市场管线全链（测试→收割→归化→包校验）

check: fmt-check vet lint race cover-gate pack-lint tools-test ## 完成度门禁聚合（DONE_CHECKLIST §2）


web-test: ## 前端单测（vitest；pnpm 生态）
	cd web && pnpm test

e2e: ## 端到端验收（mock 模式一键跑 DONE_CHECKLIST §1 核心用例）
	./scripts/e2e-acceptance.sh

eval-golden: ## 金标准评测（真实 LLM 消耗额度；20 工单，见 scripts/eval-golden/README.md）
	@echo "⚠ 真实 LLM 评测：确认已导出 key（缺 key 会静默回退 mock，评测无效）"
	./scripts/eval-golden/run.sh

tidy:
	$(EXPORT) go mod tidy

release-standalone: console-build ## 双平台免 CGO 交叉编译（内嵌控制台）+ sha256 清单
	mkdir -p bin/release
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-arm64 .
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-amd64 .
	cd bin/release && shasum -a 256 * > sha256sums.txt

clean:
	rm -rf bin coverage.out
