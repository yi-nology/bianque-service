// fakeoidc 是 e2e 夹具面假 OIDC IdP 的**独立二进制形态**（批次三百五十六）。
//
// 独立形态的原因：e2e 脚本要把它当**长驻服务**起进程（后台跑、等就绪、最后 kill），
// 与主二进制的生命周期不同。实现复用 internal/e2etool/fakeoidc（与
// `bianque e2e fakeoidc` 同一份代码），本文件只做装配。
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/e2etool/fakeoidc"
)

func main() {
	os.Exit(fakeoidc.Main(os.Args[1:]))
}
