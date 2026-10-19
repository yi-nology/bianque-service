// eval 是评测族的独立二进制形态（批次三百五十六 cmd 入口收拢）。
//
// 实现主体在 internal/evaltool（可导入包），本文件只做装配——与主二进制的
// `bianque eval <子命令>` 同一份实现，两条路径行为一致。
//
// 评测 runner 花真实 LLM 额度、跑数十分钟且自带隔离数据目录，故独立成族
// （不混入门禁/生成面或 e2e 夹具面）。
//
// 用法:
//
//	go run ./cmd/eval <子命令> [参数...]
//	bianque eval <子命令> [参数...]
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/evaltool"
)

func main() {
	os.Exit(evaltool.Main(os.Args[1:]))
}
