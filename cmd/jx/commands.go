// jx 查询/组装类子命令（自 main.go 大 switch 拆出；形态即契约——输出与原内联
// python3 逐字面量对齐，e2e 断言按字面量 grep）。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func cmdGet() {
	if len(os.Args) < 3 {
		die("get <path>")
	}
	fmt.Println(evalPath(readStdin(), os.Args[2]))
}

func cmdGetm() {
	if len(os.Args) < 3 {
		die("getm <path>…（多值空格分隔，python print(a, b) 语义）")
	}
	root := readStdin()
	parts := make([]string, 0, len(os.Args)-2)
	for _, path := range os.Args[2:] {
		parts = append(parts, evalPath(root, path))
	}
	fmt.Println(strings.Join(parts, " "))
}

func cmdStr() {
	// JSON 字符串安全转义（stdout 单行输出 json.Marshal 的串体，含首尾引号）
	text := ""
	if len(os.Args) > 2 {
		text = os.Args[2]
	} else {
		raw, _ := os.ReadFile("/dev/stdin")
		text = strings.TrimRight(string(raw), "\n")
	}
	b, _ := json.Marshal(text)
	fmt.Println(string(b))
}

func cmdFind() {
	// find <path> k=v [-j sep] [field…]：条件寻条目；-j 时字段值(数组/串)按 sep 连接
	if len(os.Args) < 4 {
		die("find <path> k=v [-j sep] [field…]")
	}
	list := nav(readStdin(), os.Args[2])
	joinSep := ""
	args := os.Args[3:]
	if i := indexOfArg(args, "-j"); i >= 0 && i+1 < len(args) {
		joinSep = args[i+1]
		args = append(append([]string{}, args[:i]...), args[i+2:]...)
	}
	var found *val
	for _, e := range filterList(list, []string{args[0]}) {
		found = &e
		break
	}
	if found == nil {
		fmt.Println()
		return
	}
	fields := args[1:]
	if len(fields) == 0 {
		fmt.Println(pyPrint(*found))
		return
	}
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		p, ok := found.m[f]
		if !ok {
			parts = append(parts, "")
			continue
		}
		if joinSep != "" && p.kind == 'a' {
			var ss []string
			for _, e := range p.arr {
				if e.kind == 's' {
					ss = append(ss, e.str)
				}
			}
			parts = append(parts, strings.Join(ss, joinSep))
			continue
		}
		parts = append(parts, pyPrint(*p))
	}
	fmt.Println(strings.Join(parts, " "))
}

func cmdJoinstr() {
	if len(os.Args) < 4 {
		die("joinstr <path> <sep>（字符串数组连接）")
	}
	list := nav(readStdin(), os.Args[2])
	parts := []string{}
	if list.kind == 'a' {
		for _, e := range list.arr {
			if e.kind == 's' {
				parts = append(parts, e.str)
			}
		}
	}
	fmt.Println(strings.Join(parts, os.Args[3]))
}

func cmdCount() {
	if len(os.Args) < 3 {
		die("count <path> [k=v…]")
	}
	list := nav(readStdin(), os.Args[2])
	if len(os.Args) == 3 {
		if list.kind != 'a' {
			die("count 目标非数组")
		}
		fmt.Println(len(list.arr))
		return
	}
	fmt.Println(len(filterList(list, os.Args[3:])))
}

func cmdJoin() {
	if len(os.Args) < 5 {
		die("join <path> <field> <sep> [k=v…]")
	}
	list := nav(readStdin(), os.Args[2])
	field, sep := os.Args[3], os.Args[4]
	items := filterList(list, os.Args[5:])
	parts := make([]string, 0, len(items))
	for _, e := range items {
		if e.kind == 'o' {
			if p, ok := e.m[field]; ok && p.kind == 's' {
				parts = append(parts, p.str)
			}
		}
	}
	fmt.Println(strings.Join(parts, sep))
}

func cmdSteps() {
	d := nav(readStdin(), "data.steps")
	if d.kind != 'a' {
		return
	}
	for _, s := range d.arr {
		if s.kind != 'o' {
			continue
		}
		slug, _ := s.m["agent_slug"]
		st, _ := s.m["status"]
		fmt.Printf("%s %s\n", pyPrint(*slug), pyPrint(*st))
	}
}

func cmdExperts() {
	d := nav(readStdin(), "data.experts")
	countOnly := false
	var filters []string
	for _, a := range os.Args[2:] {
		if a == "-c" {
			countOnly = true
		} else if strings.Contains(a, "=") {
			filters = append(filters, a)
		}
	}
	items := filterList(d, filters)
	if countOnly {
		fmt.Println(len(items))
		return
	}
	parts := make([]string, 0, len(items))
	for _, e := range items {
		if e.kind == 'o' {
			if p, ok := e.m["slug"]; ok && p.kind == 's' {
				parts = append(parts, p.str)
			}
		}
	}
	fmt.Printf("%d %s\n", len(items), strings.Join(parts, ","))
}

func cmdBody() {
	if len(os.Args) < 3 {
		die("body <input> [entry] [host] [extra]")
	}
	input := os.Args[2]
	entry, host, extra := "incident", "localhost", ""
	if len(os.Args) > 3 {
		entry = os.Args[3]
	}
	if len(os.Args) > 4 {
		host = os.Args[4]
	}
	if len(os.Args) > 5 {
		extra = os.Args[5]
	}
	obj := map[string]any{"entry": entry, "input": input, "host": host}
	if extra != "" {
		merged := map[string]any{}
		for k, v := range obj {
			merged[k] = v
		}
		if err := json.Unmarshal([]byte("{"+extra+"}"), &merged); err != nil {
			die("extra 段非法: %v", err)
		}
		obj = merged
	}
	b, _ := json.Marshal(obj)
	fmt.Println(string(b))
}

func cmdObj() {
	obj := map[string]any{}
	for _, kv := range os.Args[2:] {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			die("obj 参数须 k=v 形态: %q", kv)
		}
		if strings.HasPrefix(parts[1], "@") {
			raw, err := os.ReadFile(parts[1][1:])
			if err != nil {
				die("读 %s: %v", parts[1], err)
			}
			obj[parts[0]] = string(raw)
			continue
		}
		obj[parts[0]] = parts[1]
	}
	b, _ := json.Marshal(obj)
	fmt.Println(string(b))
}

func cmdNow() {
	offset := time.Duration(0)
	layout := "2006-01-02T15:04:05.000000+00:00"
	if len(os.Args) > 2 && os.Args[2] == "-f" {
		if len(os.Args) < 4 {
			die("now -f <layout> [+dur]")
		}
		layout = os.Args[3]
		os.Args = append(os.Args[:2], os.Args[4:]...)
	}
	if len(os.Args) > 2 {
		s := strings.TrimPrefix(os.Args[2], "+")
		unit := s[len(s)-1:]
		n, err := strconv.Atoi(s[:len(s)-1])
		if err != nil {
			die("时长形态: +24h / +30m（h/m/s）")
		}
		switch unit {
		case "h":
			offset = time.Duration(n) * time.Hour
		case "m":
			offset = time.Duration(n) * time.Minute
		case "s":
			offset = time.Duration(n) * time.Second
		default:
			die("时长单位: h/m/s")
		}
	}
	t := time.Now().UTC().Add(offset)
	fmt.Println(t.Format(layout))
}

func cmdPick() {
	if len(os.Args) < 4 {
		die("pick <path> <k>=<v> [field…]")
	}
	list := nav(readStdin(), os.Args[2])
	kv := strings.SplitN(os.Args[3], "=", 2)
	if len(kv) != 2 {
		die("pick 条件须 k=v")
	}
	var found *val
	for _, e := range filterList(list, []string{os.Args[3]}) {
		found = &e
		break
	}
	if found == nil {
		fmt.Println()
		return
	}
	jsonOut := len(os.Args) > 4 && os.Args[4] == "--json"
	if len(os.Args) == 4 || jsonOut {
		if jsonOut {
			fmt.Println(found.JSON())
		} else {
			fmt.Println(pyPrint(*found))
		}
		return
	}
	parts := make([]string, 0, len(os.Args)-4)
	for _, f := range os.Args[4:] {
		if p, ok := found.m[f]; ok {
			parts = append(parts, pyPrint(*p))
		} else {
			parts = append(parts, "")
		}
	}
	fmt.Println(strings.Join(parts, " "))
}

func cmdRows() {
	// rows <path> <f1> <f2> <sep>：逐条目打印 f1+sep+f2 行
	if len(os.Args) < 6 {
		die("rows <path> <f1> <f2> <sep>")
	}
	list := nav(readStdin(), os.Args[2])
	f1, f2, sep := os.Args[3], os.Args[4], os.Args[5]
	if list.kind != 'a' {
		return
	}
	for _, e := range list.arr {
		if e.kind != 'o' {
			continue
		}
		a, b := "", ""
		if p, ok := e.m[f1]; ok {
			a = pyPrint(*p)
		}
		if p, ok := e.m[f2]; ok {
			b = pyPrint(*p)
		}
		fmt.Printf("%s%s%s\n", a, sep, b)
	}
}

func cmdAny() {
	if len(os.Args) < 4 {
		die("any <path> k=v")
	}
	list := nav(readStdin(), os.Args[2])
	if got := len(filterList(list, os.Args[3:])); got > 0 {
		fmt.Println("True")
		return
	}
	fmt.Println("False")
	os.Exit(1)
}
