package parsers

import "strings"

// ParsePS “ps -eo“ 输出（_parsers.py:331-341）：整表跳过首行表头
// （splitlines()[1:]——空输出 → 0 行）；空行跳过；strip 后 split(None,
// len(fields)-1) 使末列保留剩余内容（含空格）；不足 len(fields) 列的行跳过；
// 行键序 = fields 顺序（动态键 → KV）。
func ParsePS(output string, fields []string) []*KV {
	rows := []*KV{}
	lines := splitLines(output)
	if len(lines) > 1 { // splitlines()[1:]：空/仅表头 → 0 行
		lines = lines[1:]
	} else {
		lines = nil
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := pySplitN(line, len(fields)-1)
		if len(parts) < len(fields) {
			continue
		}
		row := NewKV()
		for i, f := range fields {
			row.Set(f, parts[i])
		}
		rows = append(rows, row)
	}
	return rows
}
