package agents

import (
	"strconv"
	"strings"
)

// JSON Pointer（RFC 6901）下钻：条件判定用（ChainWhen.Pointer）。
//
// 判定对象可以是图模型变量池里的任意值（`n1.output.json` = 上游报告整包），
// 也可以是 v2 的「最近一份报告」（field=report）。指针让我们不必为每个可判定
// 字段都在变量键表里登记一行——`/severity`、`/recommendation/action`、
// `/evidence/0/tool` 都是同一条确定性路径。
//
// 语义严格按 RFC 6901：
//   - 空指针 = 整个文档；
//   - 必须以 "/" 开头；"~1" 反转义为 "/"，"~0" 为 "~"（先 ~1 后 ~0）；
//   - 数字 token 仅用于数组索引（"0" 合法，"01" 非法，"-" 是追加位置、读路径不存在）；
//   - 路径不存在 / 类型不匹配 ⇒ (nil,false)，由调用方按「不命中」处理（不 panic）。
func ResolveJSONPointer(v any, pointer string) (any, bool) {
	if pointer == "" {
		return v, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	cur := v
	for _, raw := range splitJSONPointer(pointer[1:]) {
		token := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch t := cur.(type) {
		case map[string]any:
			nv, ok := t[token]
			if !ok {
				return nil, false
			}
			cur = nv
		case []any:
			if token == "-" || token == "" {
				return nil, false
			}
			idx, err := strconv.Atoi(token)
			if err != nil || idx < 0 || idx >= len(t) || strconv.Itoa(idx) != token {
				return nil, false
			}
			cur = t[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// splitJSONPointer 按 "/" 切分（不合并连续斜杠：RFC 里 "//" 代表一个空 token）。
func splitJSONPointer(s string) []string {
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, "/")
}
