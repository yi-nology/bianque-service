BIN      := bianque
ENV      ?= local
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  := -s -w -X main.version=$(VERSION)
EXPORT   := GONOSUMCHECK=git.enjoye.top/*

.PHONY: run build vet fmt-check test race cover check tidy mock e2e release-standalone clean

run: ## 本地启动（standalone，默认 -env local）
	$(EXPORT) go run . -env $(ENV)

build: ## 编译本机二进制
	$(EXPORT) CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BIN) .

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

mock: ## mock LLM 模式端到端（不花钱）
	$(EXPORT) BQ_LLM_MOCK=1 go test ./test/e2e -count=1 -v

e2e: ## 端到端验收（A1-A8，需百炼 Key 与 ask-ops MCP）
	$(EXPORT) go test ./test/e2e -count=1 -v -tags=e2e

tidy:
	$(EXPORT) go mod tidy

release-standalone: ## 双平台免 CGO 交叉编译 + sha256 清单
	mkdir -p bin/release
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-arm64 .
	$(EXPORT) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/release/$(BIN)-linux-amd64 .
	cd bin/release && shasum -a 256 * > sha256sums.txt

clean:
	rm -rf bin
