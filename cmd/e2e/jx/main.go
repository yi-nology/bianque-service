// jx 是 e2e 夹具面 jx 工具的**独立二进制形态**（批次三百五十六 cmd 入口收拢）。
//
// 为什么另有独立形态：e2e-acceptance.sh 把 jx 当**高频调用**的 JSON 提取引擎
// （20+ 处调用，每次都要起一个进程）——若走主二进制，每次都要加载一遍平台配置，
// 副作用与启动开销都不该由这个纯解析器承担。实现仍复用 internal/e2etool/jx
// （与 `bianque e2e jx` 同一份代码），本文件只做装配。
//
// 用法：jx <get|count|join|steps|experts|body|obj|now|pick|any> …
package main

import (
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/e2etool/jx"
)

func main() {
	os.Exit(jx.Main(os.Args[1:]))
}
