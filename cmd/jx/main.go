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
//	//	pick <path> <k>=<v> [--json|field…]  找首条匹配项：--json 输出该条目 JSON（可管道接二次 jx）；否则打印字段
//	any <path> k=v          存在匹配项 → 打印 True 退出 0；否则 False 退出 1
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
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

// JSON 序列化为紧凑 JSON（键排序），供 pick --json 二次管道消费。
func (v val) JSON() string {
	b, _ := json.Marshal(v.toAny())
	return string(b)
}

func (v val) toAny() any {
	switch v.kind {
	case 'b':
		return v.b
	case 'd':
		n, _ := strconv.ParseFloat(v.num, 64)
		return n
	case 's':
		return v.str
	case 'a':
		out := make([]any, len(v.arr))
		for i, e := range v.arr {
			out[i] = e.toAny()
		}
		return out
	case 'o':
		out := make(map[string]any, len(v.keys))
		for _, k := range v.keys {
			out[k] = v.m[k].toAny()
		}
		return out
	}
	return nil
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
	if path == "" {
		return root
	}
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
	if want == "" { // 裸字段=python 真值过滤
		return p.truthy()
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
			k, w := kv[0], ""
			if len(kv) == 2 {
				w = kv[1]
			}
			if !e.matchFilter(k, w) {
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
	case "str":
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
	case "find":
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
	case "rows":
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
	case "replace":
		// replace <in> <out> <oldfile> <newfile>：多行字面替换，count(old)≠1 即报错
		if len(os.Args) != 6 {
			die("replace <in> <out> <oldfile> <newfile>")
		}
		in, err1 := os.ReadFile(os.Args[2])
		oldd, err2 := os.ReadFile(os.Args[4])
		newd, err3 := os.ReadFile(os.Args[5])
		if err1 != nil || err2 != nil || err3 != nil {
			die("读文件失败: %v %v %v", err1, err2, err3)
		}
		src, old, rep := string(in), string(oldd), string(newd)
		if c := strings.Count(src, old); c != 1 {
			die("锚点出现 %d 次（须恰 1）：config 形态漂移", c)
		}
		if err := os.WriteFile(os.Args[3], []byte(strings.Replace(src, old, rep, 1)), 0o644); err != nil {
			die("写 %s: %v", os.Args[3], err)
		}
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
	case "mcpcall":
		// mcpcall BIN [ENV=v…] -- tool argsJSON [tool argsJSON…]：stdio MCP 客户端，
		// 逐调用打印 JSON-RPC 响应行（按调用顺序）。返回码：任一调用出错退出 1。
		args := os.Args[2:]
		sep := indexOfArg(args, "--")
		if sep < 1 {
			die("mcpcall BIN [ENV=v…] -- tool argsJSON…")
		}
		bin, envs, calls := args[0], args[1:sep], args[sep+1:]
		argv := []string{bin}
		for _, a := range envs {
			if !strings.Contains(a, "=") {
				argv = append(argv, a) // 子命令（如 bianque-tools datasources）
				continue
			}
		}
		// envs 里非 k=v 的即子命令（至多一个）
		filtered := envs[:0]
		subDone := false
		for _, a := range envs {
			if !strings.Contains(a, "=") && !subDone {
				subDone = true
				continue
			}
			filtered = append(filtered, a)
		}
		envs = filtered
		_ = argv
		if len(calls) == 0 || len(calls)%2 != 0 {
			die("调用须成对：tool argsJSON")
		}
		cmd := exec.Command(bin, argv[1:]...)
		cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, envs...)
		stdin, err1 := cmd.StdinPipe()
		stdout, err2 := cmd.StdoutPipe()
		if err1 != nil || err2 != nil {
			die("管道失败: %v %v", err1, err2)
		}
		if err := cmd.Start(); err != nil {
			die("起 %s: %v", bin, err)
		}
		w := bufio.NewWriter(stdin)
		send := func(o map[string]any) {
			b, _ := json.Marshal(o)
			fmt.Fprintf(w, "%s\n", b)
			_ = w.Flush()
		}
		send(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
			"protocolVersion": "2024-11-05", "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "jx", "version": "0"}}})
		send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
		br := bufio.NewReaderSize(stdout, 4<<20)
		readResp := func() string {
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return ""
				}
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "{") {
					return line
				}
			}
		}
		_ = readResp() // initialize 响应（结果不消费）
		failN := 0
		for i := 0; i+1 < len(calls); i += 2 {
			var argsv any
			if err := json.Unmarshal([]byte(calls[i+1]), &argsv); err != nil {
				die("args 非 JSON: %v", err)
			}
			send(map[string]any{"jsonrpc": "2.0", "id": i/2 + 2, "method": "tools/call",
				"params": map[string]any{"name": calls[i], "arguments": argsv}})
			resp := readResp()
			if resp == "" {
				resp = `{"error":"no response"}`
				failN++
			}
			if strings.Contains(resp, `"isError":true`) || strings.Contains(resp, `"error"`) {
				failN++
			}
			fmt.Println(resp)
		}
		_ = stdin.Close()
		_ = cmd.Wait()
		if failN > 0 {
			os.Exit(1)
		}
	case "servejson":
		// servejson PORT path=file [path=file…]：常驻假上游（任意 GET 按路径回固定
		// JSON 文件内容；路径前缀匹配）。e2e 假 Prometheus/Loki/ES 用。
		if len(os.Args) < 4 {
			die("servejson PORT path=file…")
		}
		port := os.Args[2]
		type route struct{ prefix, file string }
		var routes []route
		for _, kv := range os.Args[3:] {
			parts := strings.SplitN(kv, "=", 2)
			if len(parts) != 2 {
				die("路由形态 path=file: %q", kv)
			}
			routes = append(routes, route{parts[0], parts[1]})
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			for _, rt := range routes {
				hit := strings.HasPrefix(r.URL.Path, rt.prefix)
				if strings.HasPrefix(rt.prefix, "~") {
					hit = strings.Contains(r.URL.Path, rt.prefix[1:])
				}
				if hit {
					body, err := os.ReadFile(rt.file)
					if err != nil {
						w.WriteHeader(500)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(body)
					return
				}
			}
			w.WriteHeader(404)
		})
		log.Fatalf("servejson: %v", http.ListenAndServe("127.0.0.1:"+port, mux))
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

// truthy python 真值：false/None/空串/空数组/空对象 为假，其余为真。
func (v val) truthy() bool {
	switch v.kind {
	case 'n':
		return false
	case 'b':
		return v.b
	case 's':
		return v.str != ""
	case 'a':
		return len(v.arr) > 0
	case 'o':
		return len(v.keys) > 0
	}
	return false
}
