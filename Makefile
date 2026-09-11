BIN      := bianque
ENV      ?= local
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
# GOPRIVATE：私有模块（ekit/agentkit）走 direct 拉取并跳过校验和（GONOSUMCHECK 兼容旧写法）。
EXPORT   := GOPRIVATE='git.enjoye.top/*' GONOSUMCHECK='git.enjoye.top/*'
# cover-gate 覆盖率阈值（internal/ 业务代码；生成层 biz/ 与 main.go 装配不计）。
COV_MIN  := 58

.PHONY: run build build-console console-build idl-gen vet fmt-check lint test race cover cover-gate pack-lint check web-test e2e release-standalone clean

run: ## 本地启动（standalone，默认 -env local）
	$(EXPORT) go run . -env $(ENV)

build: ## 编译本机二进制（控制台为回退单文件页）
	$(EXPORT) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

console-build: ## 控制台前端构建（web/dist；embedded_console 打包前置；pnpm 生态）
	cd web && pnpm install --frozen-lockfile && pnpm build

build-console: console-build ## 编译本机二进制（内嵌 React 控制台）
	$(EXPORT) CGO_ENABLED=0 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

idl-gen: ## IDL 变更后重建 biz 层（hz update 增量：新方法 append，已有 handler 体不覆盖）
	$(EXPORT) hz update --idl idl/bianque.thrift

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "gofmt 未格式化文件:" && gofmt -l . && exit 1)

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

check: fmt-check vet lint race cover-gate pack-lint ## 完成度门禁聚合（DONE_CHECKLIST §2）

web-test: ## 前端单测（vitest；pnpm 生态）
	cd web && pnpm test

e2e: ## 端到端验收（mock 模式一键跑 DONE_CHECKLIST §1 核心用例）
	./scripts/e2e-acceptance.sh

tidy:
	$(EXPORT) go mod tidy

release-standalone: console-build ## 双平台免 CGO 交叉编译（内嵌控制台）+ sha256 清单
	mkdir -p bin/release
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-arm64 .
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-amd64 .
	cd bin/release && shasum -a 256 * > sha256sums.txt

clean:
	rm -rf bin coverage.out
