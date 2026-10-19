// jx 查询/组装类子命令（自 main.go 大 switch 拆出；形态即契约——输出与原内联
// python3 逐字面量对齐，e2e 断言按字面量 grep）。
package jx

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func cmdGet() int {
	if len(jxArgs) < 3 {
		return die("get <path>")
	}
	fmt.Println(evalPath(readStdin(), jxArgs[2]))
	return 0
}

func cmdGetm() int {
	if len(jxArgs) < 3 {
		return die("getm <path>…（多值空格分隔，python print(a, b) 语义）")
	}
	root := readStdin()
	parts := make([]string, 0, len(jxArgs)-2)
	for _, path := range jxArgs[2:] {
		parts = append(parts, evalPath(root, path))
	}
	fmt.Println(strings.Join(parts, " "))
	return 0
}

func cmdStr() int {
	// JSON 字符串安全转义（stdout 单行输出 json.Marshal 的串体，含首尾引号）
	text := ""
	if len(jxArgs) > 2 {
		text = jxArgs[2]
	} else {
		raw, _ := os.ReadFile("/dev/stdin")
		text = strings.TrimRight(string(raw), "\n")
	}
	b, _ := json.Marshal(text)
	fmt.Println(string(b))
	return 0
}

func cmdFind() int {
	// find <path> k=v [-j sep] [field…]：条件寻条目；-j 时字段值(数组/串)按 sep 连接
	if len(jxArgs) < 4 {
		return die("find <path> k=v [-j sep] [field…]")
	}
	list := nav(readStdin(), jxArgs[2])
	joinSep := ""
	args := jxArgs[3:]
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
		return 0
	}
	fields := args[1:]
	if len(fields) == 0 {
		fmt.Println(pyPrint(*found))
		return 0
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
	return 0
}

func cmdJoinstr() int {
	if len(jxArgs) < 4 {
		return die("joinstr <path> <sep>（字符串数组连接）")
	}
	list := nav(readStdin(), jxArgs[2])
	parts := []string{}
	if list.kind == 'a' {
		for _, e := range list.arr {
			if e.kind == 's' {
				parts = append(parts, e.str)
			}
		}
	}
	fmt.Println(strings.Join(parts, jxArgs[3]))
	return 0
}

func cmdCount() int {
	if len(jxArgs) < 3 {
		return die("count <path> [k=v…]")
	}
	list := nav(readStdin(), jxArgs[2])
	if len(jxArgs) == 3 {
		if list.kind != 'a' {
			return die("count 目标非数组")
		}
		fmt.Println(len(list.arr))
		return 0
	}
	fmt.Println(len(filterList(list, jxArgs[3:])))
	return 0
}

func cmdJoin() int {
	if len(jxArgs) < 5 {
		return die("join <path> <field> <sep> [k=v…]")
	}
	list := nav(readStdin(), jxArgs[2])
	field, sep := jxArgs[3], jxArgs[4]
	items := filterList(list, jxArgs[5:])
	parts := make([]string, 0, len(items))
	for _, e := range items {
		if e.kind == 'o' {
			if p, ok := e.m[field]; ok && p.kind == 's' {
				parts = append(parts, p.str)
			}
		}
	}
	fmt.Println(strings.Join(parts, sep))
	return 0
}

func cmdSteps() int {
	d := nav(readStdin(), "data.steps")
	if d.kind != 'a' {
		return 0
	}
	for _, s := range d.arr {
		if s.kind != 'o' {
			continue
		}
		slug, _ := s.m["agent_slug"]
		st, _ := s.m["status"]
		fmt.Printf("%s %s\n", pyPrint(*slug), pyPrint(*st))
	}
	return 0
}

func cmdExperts() int {
	d := nav(readStdin(), "data.experts")
	countOnly := false
	var filters []string
	for _, a := range jxArgs[2:] {
		if a == "-c" {
			countOnly = true
		} else if strings.Contains(a, "=") {
			filters = append(filters, a)
		}
	}
	items := filterList(d, filters)
	if countOnly {
		fmt.Println(len(items))
		return 0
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
	return 0
}

func cmdBody() int {
	if len(jxArgs) < 3 {
		return die("body <input> [entry] [host] [extra]")
	}
	input := jxArgs[2]
	entry, host, extra := "incident", "localhost", ""
	if len(jxArgs) > 3 {
		entry = jxArgs[3]
	}
	if len(jxArgs) > 4 {
		host = jxArgs[4]
	}
	if len(jxArgs) > 5 {
		extra = jxArgs[5]
	}
	obj := map[string]any{"entry": entry, "input": input, "host": host}
	if extra != "" {
		merged := map[string]any{}
		for k, v := range obj {
			merged[k] = v
		}
		if err := json.Unmarshal([]byte("{"+extra+"}"), &merged); err != nil {
			return die("extra 段非法: %v", err)
		}
		obj = merged
	}
	b, _ := json.Marshal(obj)
	fmt.Println(string(b))
	return 0
}

func cmdObj() int {
	obj := map[string]any{}
	for _, kv := range jxArgs[2:] {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			return die("obj 参数须 k=v 形态: %q", kv)
		}
		if strings.HasPrefix(parts[1], "@") {
			raw, err := os.ReadFile(parts[1][1:])
			if err != nil {
				return die("读 %s: %v", parts[1], err)
			}
			obj[parts[0]] = string(raw)
			continue
		}
		obj[parts[0]] = parts[1]
	}
	b, _ := json.Marshal(obj)
	fmt.Println(string(b))
	return 0
}

func cmdNow() int {
	offset := time.Duration(0)
	layout := "2006-01-02T15:04:05.000000+00:00"
	if len(jxArgs) > 2 && jxArgs[2] == "-f" {
		if len(jxArgs) < 4 {
			return die("now -f <layout> [+dur]")
		}
		layout = jxArgs[3]
		jxArgs = append(jxArgs[:2], jxArgs[4:]...)
	}
	if len(jxArgs) > 2 {
		s := strings.TrimPrefix(jxArgs[2], "+")
		unit := s[len(s)-1:]
		n, err := strconv.Atoi(s[:len(s)-1])
		if err != nil {
			return die("时长形态: +24h / +30m（h/m/s）")
		}
		switch unit {
		case "h":
			offset = time.Duration(n) * time.Hour
		case "m":
			offset = time.Duration(n) * time.Minute
		case "s":
			offset = time.Duration(n) * time.Second
		default:
			return die("时长单位: h/m/s")
		}
	}
	t := time.Now().UTC().Add(offset)
	fmt.Println(t.Format(layout))
	return 0
}

func cmdPick() int {
	if len(jxArgs) < 4 {
		return die("pick <path> <k>=<v> [field…]")
	}
	list := nav(readStdin(), jxArgs[2])
	kv := strings.SplitN(jxArgs[3], "=", 2)
	if len(kv) != 2 {
		return die("pick 条件须 k=v")
	}
	var found *val
	for _, e := range filterList(list, []string{jxArgs[3]}) {
		found = &e
		break
	}
	if found == nil {
		fmt.Println()
		return 0
	}
	jsonOut := len(jxArgs) > 4 && jxArgs[4] == "--json"
	if len(jxArgs) == 4 || jsonOut {
		if jsonOut {
			fmt.Println(found.JSON())
		} else {
			fmt.Println(pyPrint(*found))
		}
		return 0
	}
	parts := make([]string, 0, len(jxArgs)-4)
	for _, f := range jxArgs[4:] {
		if p, ok := found.m[f]; ok {
			parts = append(parts, pyPrint(*p))
		} else {
			parts = append(parts, "")
		}
	}
	fmt.Println(strings.Join(parts, " "))
	return 0
}

func cmdRows() int {
	// rows <path> <f1> <f2> <sep>：逐条目打印 f1+sep+f2 行
	if len(jxArgs) < 6 {
		return die("rows <path> <f1> <f2> <sep>")
	}
	list := nav(readStdin(), jxArgs[2])
	f1, f2, sep := jxArgs[3], jxArgs[4], jxArgs[5]
	if list.kind != 'a' {
		return 0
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
	return 0
}

func cmdAny() int {
	if len(jxArgs) < 4 {
		return die("any <path> k=v")
	}
	list := nav(readStdin(), jxArgs[2])
	if got := len(filterList(list, jxArgs[3:])); got > 0 {
		fmt.Println("True")
		return 0
	}
	fmt.Println("False")
	return 1
}
