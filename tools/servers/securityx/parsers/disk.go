package parsers

import (
	"regexp"
	"strings"
)

// DFRow df -hP 单行（filesystem..mount_point 键序 = Python dict 构造序）。
type DFRow struct {
	Filesystem string `json:"filesystem"`
	Size       string `json:"size"`
	Used       string `json:"used"`
	Available  string `json:"available"`
	UseRate    string `json:"use_rate"`
	MountPoint string `json:"mount_point"`
}

// ParseDF “df -hP“ 输出（_parsers.py:136-155）：空行跳过；"Filesystem" 表头
// 的 startswith 判定在原始行（前导空白的表头行不被豁免、按数据行解析——
// Python 实跑一致）；split(None, 5) → 前 5 列 + 尾列挂载点（含空格路径整体
// 保留）；不足 6 列的行跳过。
func ParseDF(output string) []DFRow {
	rows := []DFRow{}
	for _, line := range splitLines(output) {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "Filesystem") {
			continue
		}
		parts := pySplitN(line, 5)
		if len(parts) < 6 {
			continue
		}
		rows = append(rows, DFRow{parts[0], parts[1], parts[2], parts[3], parts[4], parts[5]})
	}
	return rows
}

// lsblkKVRe 正则原文（_parsers.py:158）：`(\w+)="((?:[^"\\]|\\.)*)"`。RE2 兼容
// （字符类交替 + 星号量化，无回溯专有结构）。既知差异：\w ASCII 限（见包注释
// ——键名 ASCII 为主，且 Python \w 同样不含冒号，故 `MAJ:MIN="8:0"` 两引擎均
// 取键 `MIN`）。值内 \" 转义保持原文不还原（Python re 无反转义，实跑一致）。
var lsblkKVRe = regexp.MustCompile(`(\w+)="((?:[^"\\]|\\.)*)"`)

// ParseLSBLK “lsblk -b -P“ 输出（_parsers.py:161-170）：每行按 KV 正则取全部
// 键值（键序 = 行内出现序，重复键原位覆盖，动态键 → KV）；空行与无键值行跳过。
func ParseLSBLK(output string) []*KV {
	rows := []*KV{}
	for _, line := range splitLines(output) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		d := NewKV()
		for _, m := range lsblkKVRe.FindAllStringSubmatch(line, -1) {
			d.Set(m[1], m[2])
		}
		if d.Len() > 0 {
			rows = append(rows, d)
		}
	}
	return rows
}

// mountRe 正则原文（_parsers.py:180-184，Python re.match 起锚语义同 ^；挂载点
// 段 `\S+(?: \S+)*?` 懒惰扩展以容纳含空格路径，RE2 兼容）。无尾随 $：行尾多
// 余内容被忽略（Python 同）。
var mountRe = regexp.MustCompile(
	`^(?P<dev>\S+) on (?P<mp>\S+(?: \S+)*?) type (?P<fstype>\S+) ` +
		`\((?P<opts>[^)]*)\)`)

// mountRe 捕获组下标（dev=1 mp=2 fstype=3 opts=4）。
const (
	mtDev     = 1
	mtMp      = 2
	mtFstype  = 3
	mtOptions = 4
)

// MountEntry mount 单行解析结果（device/mount_point/filesystem/options 键序 =
// Python dict 构造序）。
type MountEntry struct {
	Device     string `json:"device"`
	MountPoint string `json:"mount_point"`
	Filesystem string `json:"filesystem"`
	Options    string `json:"options"`
}

// ParseMount mount 输出（_parsers.py:173-196）：逐行 strip 后匹配；含空格
// 挂载点可正常解析（"/mnt/My Disk" → mount_point，Python 实跑一致）；不匹配
// （如 macOS 无 type 段）→ {"raw": strip 后原行}。
func ParseMount(output string) []any {
	rows := []any{}
	for _, line := range splitLines(output) {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		m := mountRe.FindStringSubmatch(s)
		if m == nil {
			rows = append(rows, RawEntry{Raw: s})
			continue
		}
		rows = append(rows, MountEntry{Device: m[mtDev], MountPoint: m[mtMp], Filesystem: m[mtFstype], Options: m[mtOptions]})
	}
	return rows
}
