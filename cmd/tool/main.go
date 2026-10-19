// tool 是工具面族的独立二进制形态（批次三百五十六 cmd 入口收拢）。
//
// 实现主体在 internal/tooling（可导入包），本文件只做装配——与主二进制的
// `bianque tool <子命令>` 同一份实现，两条路径行为一致。
//
// 用法:
//
//	go run ./cmd/tool <子命令> [参数...]
//	bianque tool <子命令> [参数...]
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/tooling"
)

func main() {
	os.Exit(tooling.Main(os.Args[1:]))
}
