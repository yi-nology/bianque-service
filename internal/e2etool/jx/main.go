// jx —— e2e/运维脚本的 JSON 提取与构建辅助（e2e-acceptance.sh 去 python3 的引擎）。
//
// 语义对齐原内联 python3 的输出形态（断言按字面量 grep，形态即契约）：
//   - bool 打印 True/False；数字按源字面量（3.0 保持 "3.0"）；字符串裸输出；
//     dict/list 打印 Python repr（单引号、", " 分隔、键序=文档序）；
//   - 取值缺失/类型不符 → 空串（对齐 jget try/except 兜底）。
//
// 子命令实现分文件：commands.go（查询/组装类）、tools.go（replace/mcpcall/servejson）、
// value.go（有序 JSON 值与 Python repr 语义）。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/e2etool 族门面分发。
package jx

import (
	"fmt"
	"os"
)

// jxArgs 是命令行参数视图：索引与原 os.Args 对齐（jxArgs[0]=程序名，jxArgs[1]=子命令）。
var jxArgs []string

// die 打印错误并返回退出码 2。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/e2etool）还要
// 收尾（汇总退出码），退出决策归调用方。
func die(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "jx: "+format+"\n", a...)
	return 2
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，2=用法/参数错）。
//
// 参数面用 jxArgs 而非全局 os.Args——可导入包不能改写宿主进程的 os.Args（族门面
// 还要用它派发其余子命令），且各子命令的取值索引与原命令行形态逐一对应。
func Main(args []string) int {
	jxArgs = append([]string{"jx"}, args...)
	if len(jxArgs) < 2 {
		return die("用法: jx <get|count|join|steps|experts|body|obj|now|pick|any> …")
	}
	switch jxArgs[1] {
	case "get":
		return cmdGet()
	case "getm":
		return cmdGetm()
	case "str":
		return cmdStr()
	case "find":
		return cmdFind()
	case "joinstr":
		return cmdJoinstr()
	case "count":
		return cmdCount()
	case "join":
		return cmdJoin()
	case "steps":
		return cmdSteps()
	case "experts":
		return cmdExperts()
	case "body":
		return cmdBody()
	case "obj":
		return cmdObj()
	case "now":
		return cmdNow()
	case "pick":
		return cmdPick()
	case "rows":
		return cmdRows()
	case "replace":
		return cmdReplace()
	case "any":
		return cmdAny()
	case "mcpcall":
		return cmdMcpcall()
	case "servejson":
		return cmdServejson()
	default:
		return die("未知子命令 %q", jxArgs[1])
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
