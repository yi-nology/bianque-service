// Package evaltool 是评测族门面：金标准评测与路由判分工具的统一分发入口。
//
// 为什么要独立成族（批次三百五十六）：评测面与门禁/生成面、e2e 夹具面的**形态
// 要求不同**——评测 runner 要花真实 LLM 额度、跑数十分钟、且自带隔离数据目录
// （data-eval/），它需要的是「一次一个独立进程」而不是「主二进制的一个子命令」。
// 故评测族保留独立族门面与独立二进制形态，但实现同样下沉为可导入包。
//
// 参数面一律用各工具独立的 flag.FlagSet——同族多个工具塞进一个二进制后，全局 flag 集
// 会让同名 flag 互相覆盖（flag redefined panic）。
//
// 子命令清单（tools 表）是族内单一事实源：既驱动分发，也驱动裸跑时的清单打印。
package evaltool

import (
	"cmp"
	"fmt"
	"os"
	"slices"

	"git.enjoye.top/enjoydream/bianque/internal/evaltool/golden"
	"git.enjoye.top/enjoydream/bianque/internal/evaltool/grade"
	"git.enjoye.top/enjoydream/bianque/internal/evaltool/harvest"
)

// tool 是族内一个子命令的登记项。
type tool struct {
	name string
	desc string
	run  func(args []string) int
}

// tools 是族内子命令单一事实源。
var tools = []tool{
	{"golden", "金标准评测 runner（20 条运维工单逐条建会话等终态；花真实 LLM 额度）", golden.Main},
	{"grade", "金标准评测路由自动判分（summary.csv + data-eval/bianque.db → 命中表）", grade.Main},
	{"harvest", "生产路由日志收割（bq_event 的 intent_routed 台账 → 评测案例集 TSV）", harvest.Main},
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
	fmt.Fprintf(os.Stderr, "eval: 未知子命令 %q\n\n", args[0])
	usage()
	return 2
}

// usage 打印族内子命令清单。
func usage() {
	fmt.Fprintf(os.Stderr, "用法: bianque eval <子命令> [参数...]\n\n可用子命令:\n")
	names := make([]tool, len(tools))
	copy(names, tools)
	slices.SortFunc(names, func(a, b tool) int {
		return cmp.Compare(a.name, b.name)
	})
	for _, t := range names {
		fmt.Fprintf(os.Stderr, "  %-10s %s\n", t.name, t.desc)
	}
	fmt.Fprintf(os.Stderr, "\n各子命令的参数用 <子命令> -h 查看。\n")
}
