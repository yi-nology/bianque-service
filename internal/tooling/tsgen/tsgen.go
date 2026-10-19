// Package tsgen 是 thrift IDL → 前端 TS 类型生成入口的可导入实现。
//
// core 在 internal/tscodegen（生成与漂移检查的实现在那里）；本包只做命令行装配：
// make ts-gen = 落盘；make ts-gen-check（或 go test 契约门）= 漂移检查。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool ts-gen …）。
package tsgen

import (
	"flag"
	"fmt"
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/tscodegen"
)

// Main 是命令行入口：生成或检查 TS 类型，返回进程退出码。
func Main(args []string) int {
	fs := flag.NewFlagSet("ts-gen", flag.ExitOnError)
	idl := fs.String("idl", "idl", "IDL 目录")
	out := fs.String("out", "web/src/types/api", "TS 输出目录")
	check := fs.Bool("check", false, "只检查漂移不落盘（漂移 exit 1）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	if *check {
		if err := tscodegen.Check(*idl, *out); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			return 1
		}
		fmt.Println("TS 类型与 IDL 一致")
		return 0
	}
	if err := tscodegen.Write(*idl, *out); err != nil {
		fmt.Fprintln(os.Stderr, "生成失败:", err)
		return 1
	}
	fmt.Println("已生成", *out)
	return 0
}
