// zentao-shim 是 zentao-mini MCP 桥 stdio 协议垫片的独立入口。
//
// 为什么单独一个 main（而不并入 cmd/tool 工具面大二进制）：本进程是平台按
// MCP 连接拉起的 stdio 子进程——每次建连 exec 一次，二进制越轻越好。cmd/tool
// 会把 kbclean（sqlite/milvus）、archcheck、deploy（argo-cd/helm）等全部依赖
// 带进同一个静态二进制（数十 MB），当热路径子进程用是浪费。实现与测试都在
// internal/tooling/zentaoshim（同时登记为 `bianque tool zentao-shim`，便于人工
// 排障直跑）。
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/zentaoshim"
)

func main() {
	os.Exit(zentaoshim.Main(os.Args[1:]))
}
