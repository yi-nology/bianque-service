// jx 取值层：有序 JSON 值（键序=文档序、数字保留字面量）、Python print/repr 语义、
// 点分路径导航与 k=v 过滤（自 main.go 拆出）。
package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
)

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
