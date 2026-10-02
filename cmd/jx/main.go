// jx —— e2e/运维脚本的 JSON 提取与构建辅助（e2e-acceptance.sh 去 python3 的引擎）。
//
// 语义对齐原内联 python3 的输出形态（断言按字面量 grep，形态即契约）：
//   - bool 打印 True/False；数字按源字面量（3.0 保持 "3.0"）；字符串裸输出；
//     dict/list 打印 Python repr（单引号、", " 分隔、键序=文档序）；
//   - 取值缺失/类型不符 → 空串（对齐 jget try/except 兜底）。
//
// 子命令实现分文件：commands.go（查询/组装类）、tools.go（replace/mcpcall/servejson）、
// value.go（有序 JSON 值与 Python repr 语义）。
package main

import (
	"fmt"
	"os"
)

func die(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "jx: "+format+"\n", a...)
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		die("用法: jx <get|count|join|steps|experts|body|obj|now|pick|any> …")
	}
	switch os.Args[1] {
	case "get":
		cmdGet()
	case "getm":
		cmdGetm()
	case "str":
		cmdStr()
	case "find":
		cmdFind()
	case "joinstr":
		cmdJoinstr()
	case "count":
		cmdCount()
	case "join":
		cmdJoin()
	case "steps":
		cmdSteps()
	case "experts":
		cmdExperts()
	case "body":
		cmdBody()
	case "obj":
		cmdObj()
	case "now":
		cmdNow()
	case "pick":
		cmdPick()
	case "rows":
		cmdRows()
	case "replace":
		cmdReplace()
	case "any":
		cmdAny()
	case "mcpcall":
		cmdMcpcall()
	case "servejson":
		cmdServejson()
	default:
		die("未知子命令 %q", os.Args[1])
	}
}

func indexOfArg(args []string, want string) int {
	for i, a := range args {
		if a == want {
			return i
		}
	}
	return -1
}
