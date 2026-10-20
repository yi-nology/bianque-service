// Package configref 是「配置参考文档生成」的可导入实现。
//
// core 在本包（configref.go）；本文件只做命令行装配：
// make config-ref = 落盘；make config-ref-check（或门禁）= 漂移检查。
//
// 入口形态与族内其他工具一致（批次三百五十六 cmd 入口收拢）：Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool config-ref …）。
package configref

import (
	"flag"
	"fmt"
	"os"
)

// Main 是命令行入口：生成或检查配置参考文档，返回进程退出码。
func Main(args []string) int {
	fs := flag.NewFlagSet("config-ref", flag.ExitOnError)
	confDir := fs.String("conf", "internal/conf", "配置结构体所在目录")
	out := fs.String("out", "docs/CONFIG_REFERENCE.md", "参考文档输出路径")
	check := fs.Bool("check", false, "只检查漂移不落盘（漂移 exit 1）")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	drift, err := WriteOrCheck(*confDir, *out, *check)
	if err != nil {
		fmt.Fprintln(os.Stderr, "生成失败:", err)
		return 1
	}
	if *check {
		if drift {
			fmt.Fprintf(os.Stderr, "配置参考文档与结构体漂移：%s\n  重新生成：make config-ref\n", *out)
			return 1
		}
		fmt.Println("配置参考文档与结构体一致")
		return 0
	}
	fmt.Println("已生成", *out)
	return 0
}
