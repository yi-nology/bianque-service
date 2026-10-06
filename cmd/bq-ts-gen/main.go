// bq-ts-gen：thrift IDL → 前端 TS 类型生成入口（core 在 internal/tscodegen）。
// make ts-gen = 落盘；make ts-gen-check（或 go test 契约门）= 漂移检查。
package main

import (
	"flag"
	"fmt"
	"os"

	"git.enjoye.top/enjoydream/bianque/internal/tscodegen"
)

func main() {
	idl := flag.String("idl", "idl", "IDL 目录")
	out := flag.String("out", "web/src/types/api", "TS 输出目录")
	check := flag.Bool("check", false, "只检查漂移不落盘（漂移 exit 1）")
	flag.Parse()

	if *check {
		if err := tscodegen.Check(*idl, *out); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		fmt.Println("TS 类型与 IDL 一致")
		return
	}
	if err := tscodegen.Write(*idl, *out); err != nil {
		fmt.Fprintln(os.Stderr, "生成失败:", err)
		os.Exit(1)
	}
	fmt.Println("已生成", *out)
}
