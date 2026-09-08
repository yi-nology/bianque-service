BIN      := bianque
ENV      ?= local
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
EXPORT   := GONOSUMCHECK=git.enjoye.top/*

.PHONY: run build build-console console-build vet fmt-check test race cover check tidy e2e release-standalone clean

run: ## 本地启动（standalone，默认 -env local）
	$(EXPORT) go run . -env $(ENV)

build: ## 编译本机二进制（控制台为回退单文件页）
	$(EXPORT) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

console-build: ## 控制台前端构建（web/dist；embedded_console 打包前置；pnpm 生态）
	cd web && pnpm install --frozen-lockfile && pnpm build

build-console: console-build ## 编译本机二进制（内嵌 React 控制台）
	$(EXPORT) CGO_ENABLED=0 go build -tags embedded_console -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

vet:
	$(EXPORT) go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "gofmt 未格式化文件:" && gofmt -l . && exit 1)

test:
	$(EXPORT) go test ./... -count=1

race:
	$(EXPORT) go test ./... -race -count=1

cover:
	$(EXPORT) go test ./... -cover

check: fmt-check vet race cover ## 完成度门禁聚合（DONE_CHECKLIST §2）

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
	rm -rf bin
