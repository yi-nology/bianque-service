// mcpcall 是 e2e 夹具面 MCP 客户端的**独立二进制形态**（批次三百五十六）。
//
// 独立形态的原因：e2e 脚本按需构建后反复调用（tools/list、tools/call），
// 独立小二进制起得快、无平台配置副作用。实现复用 internal/e2etool/mcpcall
// （与 `bianque e2e mcpcall` 同一份代码），本文件只做装配。
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/e2etool/mcpcall"
)

func main() {
	os.Exit(mcpcall.Main(os.Args[1:]))
}
