# bianque-tools 构建入口：单入口 cmd/bianque-tools，纯 Go 静态编译（CGO_ENABLED=0）。
# 产物统一落 dist/（已 .gitignore，不入库）；-s -w 去符号表/DWARF 减体积。
BINARY  := bianque-tools
DIST    := dist
PKG     := ./cmd/bianque-tools
GO      ?= go
LDFLAGS := -ldflags "-s -w"

# 交叉编译矩阵：darwin/arm64（开发机）+ linux/amd64 + linux/arm64（部署目标）
CROSS_TARGETS := \
	darwin/arm64 \
	linux/amd64 \
	linux/arm64

.PHONY: build cross test clean

# 本机平台构建
build:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $(DIST)/$(BINARY) $(PKG)

# 交叉编译矩阵：dist/bianque-tools-<os>-<arch>
cross:
	@mkdir -p $(DIST)
	@for target in $(CROSS_TARGETS); do \
		os=$${target%%/*}; arch=$${target##*/}; \
		echo "==> GOOS=$$os GOARCH=$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build $(LDFLAGS) \
			-o $(DIST)/$(BINARY)-$$os-$$arch $(PKG) || exit 1; \
	done

# 静态检查 + 全量单测
test:
	$(GO) vet ./...
	$(GO) test ./...

# 清理构建产物
clean:
	rm -rf $(DIST)
