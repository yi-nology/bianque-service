package parsers

import "strings"

// SystemctlUnitRow list-units 单行（unit/load/active/sub/description 键序 =
// Python dict 构造序）。
type SystemctlUnitRow struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

// ParseSystemctlList “systemctl list-units --plain“ 输出（_parsers.py:
// 203-227）：空行、UNIT/LOAD 表头（startswith 前缀，小写 loaded 不豁免——
// Python 实跑一致）、含 "units listed" 的尾行跳过；strip 后 split(None, 4) →
// 前 4 列 + 第 5 列整段描述；不足 4 列跳过，恰 4 列描述为空串。
func ParseSystemctlList(output string) []SystemctlUnitRow {
	rows := []SystemctlUnitRow{}
	for _, line := range splitLines(output) {
		s := strings.TrimSpace(line)
		if s == "" ||
			strings.HasPrefix(s, "UNIT") ||
			strings.HasPrefix(s, "LOAD") ||
			strings.Contains(s, "units listed") {
			continue
		}
		parts := pySplitN(s, 4)
		if len(parts) < 4 {
			continue
		}
		description := ""
		if len(parts) > 4 {
			description = parts[4]
		}
		rows = append(rows, SystemctlUnitRow{parts[0], parts[1], parts[2], parts[3], description})
	}
	return rows
}

// SystemctlFileRow list-unit-files 单行（unit/state/preset 键序 = Python dict
// 构造序）。
type SystemctlFileRow struct {
	Unit   string `json:"unit"`
	State  string `json:"state"`
	Preset string `json:"preset"`
}

// ParseSystemctlFiles “systemctl list-unit-files“ 输出（_parsers.py:
// 230-247）：空行、UNIT 表头、含 "unit files listed" 的尾行跳过；strip 后
// split(None, 2) → unit/state/preset；不足 2 列跳过，恰 2 列 preset 为空串。
func ParseSystemctlFiles(output string) []SystemctlFileRow {
	rows := []SystemctlFileRow{}
	for _, line := range splitLines(output) {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "UNIT") || strings.Contains(s, "unit files listed") {
			continue
		}
		parts := pySplitN(s, 2)
		if len(parts) < 2 {
			continue
		}
		preset := ""
		if len(parts) > 2 {
			preset = parts[2]
		}
		rows = append(rows, SystemctlFileRow{parts[0], parts[1], preset})
	}
	return rows
}

// statusPrefixes _STATUS_PREFIXES 原文（_parsers.py:250-256，序即遍历序——
// Main PID 前缀须先于 Memory/Tasks 判定）。
var statusPrefixes = [...]struct{ prefix, key string }{
	{"Loaded:", "loaded"},
	{"Active:", "active"},
	{"Main PID:", "main_pid"},
	{"Memory:", "memory"},
	{"Tasks:", "tasks"},
}

// ParseSystemctlStatus “systemctl status“ 输出（_parsers.py:259-271）：●
// 开头行 → unit_line（lstrip ● 后 strip——连续多个 ● 一并去除）；命中前缀的
// 行 → 取首个冒号后的 strip 值。键序 = 文档行序（动态键 → KV）；无命中返回
// 空 KV（JSON {}）。前缀必含冒号故 SplitN 第二元素恒存在（Python IndexError
// 分支不可达）。
func ParseSystemctlStatus(output string) *KV {
	info := NewKV()
	for _, line := range splitLines(output) {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "●") {
			info.Set("unit_line", strings.TrimSpace(strings.TrimLeft(s, "●")))
			continue
		}
		for _, p := range statusPrefixes {
			if strings.HasPrefix(s, p.prefix) {
				parts := strings.SplitN(s, ":", 2)
				info.Set(p.key, strings.TrimSpace(parts[1]))
				break
			}
		}
	}
	return info
}
