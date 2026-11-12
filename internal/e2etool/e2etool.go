// Package e2etool 是 e2e 夹具族门面：测试用夹具工具的统一分发入口。
//
// 为什么要独立成族（批次三百五十六）：e2e 夹具与门禁/生成工具的**形态要求不同**——
// 夹具被 e2e 脚本单独构建成独立二进制（jx 是高频调用的 JSON 提取引擎，fakeoidc 与
// fakeidp 是长驻服务），它们需要的是「一个小二进制」而不是「主二进制的一个子命令」。
// 故夹具族保留独立的族门面与独立二进制形态，但实现同样下沉为可导入包。
//
// 参数面一律用各工具独立的 flag.FlagSet——同族多个工具塞进一个二进制后，全局 flag 集
// 会让同名 flag 互相覆盖（flag redefined panic）。
//
// 子命令清单（tools 表）是族内单一事实源：既驱动分发，也驱动裸跑时的清单打印。
package e2etool

import (
	"cmp"
	"fmt"
	"os"
	"slices"

	"git.enjoye.top/enjoydream/bianque/internal/e2etool/fakeidp"
	"git.enjoye.top/enjoydream/bianque/internal/e2etool/fakeoidc"
	"git.enjoye.top/enjoydream/bianque/internal/e2etool/jx"
	"git.enjoye.top/enjoydream/bianque/internal/e2etool/mcpcall"
)

// tool 是族内一个子命令的登记项。
type tool struct {
	name string
	desc string
	run  func(args []string) int
}

// tools 是族内子命令单一事实源。
var tools = []tool{
	{"jx", "JSON 提取与构建辅助（e2e-acceptance.sh 去 python3 的引擎；输出形态即契约）", jx.Main},
	{"fakeidp", "假 IdP + MCP streamable 端点夹具（OAuth 全链验证）", fakeidp.Main},
	{"fakeoidc", "假 OIDC IdP 夹具（authorization code + PKCE S256）", fakeoidc.Main},
	{"mcpcall", "MCP 客户端（对 bianque MCP Server 发 Streamable HTTP JSON-RPC）", mcpcall.Main},
}

// Main 是命令行入口：按 argv[1] 分发到族内子命令，返回进程退出码。
func Main(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage()
		return 0
	}
	for _, t := range tools {
		if t.name == args[0] {
			return t.run(args[1:])
		}
	}
	fmt.Fprintf(os.Stderr, "e2e: 未知子命令 %q\n\n", args[0])
	usage()
	return 2
}

// usage 打印族内子命令清单。
func usage() {
	fmt.Fprintf(os.Stderr, "用法: bianque e2e <子命令> [参数...]\n\n可用子命令:\n")
	names := make([]tool, len(tools))
	copy(names, tools)
	slices.SortFunc(names, func(a, b tool) int { return cmp.Compare(a.name, b.name) })
	for _, t := range names {
		fmt.Fprintf(os.Stderr, "  %-12s %s\n", t.name, t.desc)
	}
	fmt.Fprintf(os.Stderr, "\n各子命令的参数用 <子命令> -h 查看。\n")
}
