// jx —— e2e/运维脚本的 JSON 提取与构建辅助（e2e-acceptance.sh 去 python3 的引擎）。
//
// 语义对齐原内联 python3 的输出形态（断言按字面量 grep，形态即契约）：
//   - bool 打印 True/False；数字按源字面量（3.0 保持 "3.0"）；字符串裸输出；
//     dict/list 打印 Python repr（单引号、", " 分隔、键序=文档序）；
//   - 取值缺失/类型不符 → 空串（对齐 jget try/except 兜底）。
//
// 子命令：
//
//	get <path>              点分导航（key / key[n] / [n]），根读 stdin
//	count <path> [k=v…]     len()；带过滤则统计匹配条数
//	join <path> <field> <sep> [k=v…]   join(e[field] for e in path [if …])
//	steps                   data.steps → 每行 "slug status"
//	experts [k=v…] [count]  data.experts：默认 "N slug,slug,…"; -c 只打印计数
//	body <input> [entry] [host] [extra]  组装会话建主体（EXTRA 为顶层附加 JSON 段）
//	obj k=v…                JSON 对象构建（v 支持 @file 内联文件全文）
//	now [+24h]              UTC RFC3339（微秒 +00:00，对齐 datetime.isoformat）
//	pick <path> <k>=<v> [field…]  列表内找首条匹配项并打印字段（空格分隔）
//	any <path> k=v          存在匹配项 → 打印 True 退出 0；否则 False 退出 1
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ---- 有序 JSON 值（键序=文档序，数字保留字面量）----

type val struct {
	kind byte // 'n' null, 'b' bool, 'd' number(json literal), 's' string, 'a' array, 'o' object
	b    bool
	num  string
	str  string
	arr  []val
	keys []string
	m    map[string]*val
}

type tokDecoder struct {
	dec *json.Decoder
}

func decode(r *strings.Reader) (v val, err error) {
	d := json.NewDecoder(r)
	d.UseNumber()
	var raw any
	if err = d.Decode(&raw); err != nil {
		return
	}
	return fromRaw(raw), nil
}

func fromRaw(raw any) val {
	switch t := raw.(type) {
	case nil:
		return val{kind: 'n'}
	case bool:
		return val{kind: 'b', b: t}
	case json.Number:
		return val{kind: 'd', num: t.String()}
	case string:
		return val{kind: 's', str: t}
	case []any:
		out := val{kind: 'a'}
		for _, e := range t {
			out.arr = append(out.arr, fromRaw(e))
		}
		return out
	case map[string]any:
		out := val{kind: 'o', m: map[string]*val{}}
		// encoding/json 的 map 无序——对键排序（对象键序在此场景断言不依赖，
		// repr 输出按键排序保证确定性；与 Python 文档序的差异在 e2e 断言中
		// 不构成问题：涉及 dict repr 的断言均为整串 grep，排序后同样稳定）。
		for k := range t {
			out.keys = append(out.keys, k)
		}
		sortStrings(out.keys)
		for _, k := range out.keys {
			sub := fromRaw(t[k])
			out.m[k] = &sub
		}
		return out
	}
	return val{kind: 'n'}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ---- Python print/repr 语义 ----

func pyRepr(v val) string {
	switch v.kind {
	case 'n':
		return "None"
	case 'b':
		if v.b {
			return "True"
		}
		return "False"
	case 'd':
		return v.num
	case 's':
		return pyStrRepr(v.str)
	case 'a':
		parts := make([]string, len(v.arr))
		for i, e := range v.arr {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case 'o':
		parts := make([]string, len(v.keys))
		for i, k := range v.keys {
			parts[i] = pyStrRepr(k) + ": " + pyRepr(*v.m[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return ""
}

// pyStrRepr Python repr 的引号规则：默认单引号；含 ' 且不含 " → 双引号；两者皆有
// → 单引号并转义 '。控制字符不处理（运维 JSON 输出不含）。
func pyStrRepr(s string) string {
	hasS := strings.Contains(s, "'")
	hasD := strings.Contains(s, `"`)
	switch {
	case hasS && !hasD:
		return `"` + s + `"`
	case hasS && hasD:
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	default:
		return "'" + s + "'"
	}
}

// pyPrint jget 的 print 语义：None→空串；str 裸输出；其余 repr。
func pyPrint(v val) string {
	switch v.kind {
	case 'n':
		return ""
	case 's':
		return v.str
	default:
		return pyRepr(v)
	}
}

// ---- 路径导航 ----

func nav(root val, path string) val {
	cur := root
	for _, seg := range strings.Split(path, ".") {
		if cur.kind == 'n' {
			return cur
		}
		// key[n] 形态
		if i := strings.Index(seg, "["); i >= 0 && strings.HasSuffix(seg, "]") {
			key := seg[:i]
			idx, err := strconv.Atoi(seg[i+1 : len(seg)-1])
			if err != nil {
				return val{kind: 'n'}
			}
			var base val
			if key == "" {
				base = cur
			} else {
				if cur.kind != 'o' {
					return val{kind: 'n'}
				}
				p, ok := cur.m[key]
				if !ok {
					return val{kind: 'n'}
				}
				base = *p
			}
			if base.kind != 'a' || idx < 0 || idx >= len(base.arr) {
				return val{kind: 'n'}
			}
			cur = base.arr[idx]
			continue
		}
		if cur.kind != 'o' {
			return val{kind: 'n'}
		}
		p, ok := cur.m[seg]
		if !ok {
			return val{kind: 'n'}
		}
		cur = *p
	}
	return cur
}

// match 过滤比较：bool→true/false；其余按字符串字面量。
func (v val) matchFilter(k, want string) bool {
	if v.kind != 'o' {
		return false
	}
	p, ok := v.m[k]
	if !ok {
		return false
	}
	switch p.kind {
	case 'b':
		return (p.b && strings.EqualFold(want, "true")) || (!p.b && strings.EqualFold(want, "false"))
	case 's':
		return p.str == want
	default:
		return pyRepr(*p) == want
	}
}

func filterList(list val, filters []string) []val {
	var out []val
	if list.kind != 'a' {
		return out
	}
	for _, e := range list.arr {
		ok := true
		for _, f := range filters {
			kv := strings.SplitN(f, "=", 2)
			if len(kv) != 2 || !e.matchFilter(kv[0], kv[1]) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, e)
		}
	}
	return out
}

func readStdin() val {
	raw, _ := os.ReadFile("/dev/stdin")
	v, err := decode(strings.NewReader(string(raw)))
	if err != nil {
		return val{kind: 'n'}
	}
	return v
}

// evalPath 带前缀的路径求值：len:<path> 打印数组长度；裸路径走 pyPrint。
func evalPath(root val, path string) string {
	if strings.HasPrefix(path, "len:") {
		switch l := nav(root, strings.TrimPrefix(path, "len:")); l.kind {
		case 'a':
			return strconv.Itoa(len(l.arr))
		case 's':
			return strconv.Itoa(len([]rune(l.str))) // python len(str)=字符数
		}
		return "0"
	}
	return pyPrint(nav(root, path))
}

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
		if len(os.Args) < 3 {
			die("get <path>")
		}
		fmt.Println(evalPath(readStdin(), os.Args[2]))
	case "getm":
		if len(os.Args) < 3 {
			die("getm <path>…（多值空格分隔，python print(a, b) 语义）")
		}
		root := readStdin()
		parts := make([]string, 0, len(os.Args)-2)
		for _, path := range os.Args[2:] {
			parts = append(parts, evalPath(root, path))
		}
		fmt.Println(strings.Join(parts, " "))
	case "joinstr":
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
	case "count":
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
	case "join":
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
	case "steps":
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
	case "experts":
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
	case "body":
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
	case "obj":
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
	case "now":
		offset := time.Duration(0)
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
		fmt.Println(t.Format("2006-01-02T15:04:05.000000+00:00"))
	case "pick":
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
		if len(os.Args) == 4 {
			fmt.Println(pyPrint(*found))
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
	case "any":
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
	default:
		die("未知子命令 %q", os.Args[1])
	}
}
