// e2e 是 e2e 夹具族的独立二进制形态（批次三百五十六 cmd 入口收拢）。
//
// 实现主体在 internal/e2etool（可导入包），本文件只做装配——与主二进制的
// `bianque e2e <子命令>` 同一份实现，两条路径行为一致。
//
// e2e 脚本按此形态单独构建夹具二进制（jx 高频调用、fakeoidc/fakeidp 长驻）：
//
//	go build -o /tmp/jx ./cmd/e2e && /tmp/jx jx get a
//
// 用法:
//
//	go run ./cmd/e2e <子命令> [参数...]
//	bianque e2e <子命令> [参数...]
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/e2etool"
)

func main() {
	os.Exit(e2etool.Main(os.Args[1:]))
}
