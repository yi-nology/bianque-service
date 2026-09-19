package parsers

import (
	"regexp"
	"strings"
)

// UnameInfo “uname -srm“ 解析（sysname/release/machine 键序 = Python dict
// 构造序；字段恒在，缺位补空串——Python 实跑一致）。
type UnameInfo struct {
	Sysname string `json:"sysname"`
	Release string `json:"release"`
	Machine string `json:"machine"`
}

// ParseUname “uname -srm“ 输出（_parsers.py:278-285）。
func ParseUname(output string) UnameInfo {
	parts := strings.Fields(output)
	var info UnameInfo
	if len(parts) > 0 {
		info.Sysname = parts[0]
	}
	if len(parts) > 1 {
		info.Release = parts[1]
	}
	if len(parts) > 2 {
		info.Machine = parts[2]
	}
	return info
}

// ParseKVPairs "key: value" 形式输出 → KV（_parsers.py:288-295，lscpu /
// hostnamectl 通用）：按首个冒号切分、两侧 strip；无冒号行跳过；空值键保留
// （"Empty:" → ""）；重复键原位覆盖。
func ParseKVPairs(output string) *KV {
	d := NewKV()
	for _, line := range splitLines(output) {
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		d.Set(strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]))
	}
	return d
}

// MemStats free 行内层（值保持字符串——Python 不转 int；omitempty 承载位置
// 截断：不足 6 列时缺位键不出现，与 Python 内层 dict 实跑一致；值来自
// strings.Fields 恒非空串，命中键不会被误省略）。字段序 = _parse_free 的
// keys 元组序。
type MemStats struct {
	Total     string `json:"total,omitempty"`
	Used      string `json:"used,omitempty"`
	Free      string `json:"free,omitempty"`
	Shared    string `json:"shared,omitempty"`
	BuffCache string `json:"buff_cache,omitempty"`
	Available string `json:"available,omitempty"`
}

// FreeInfo free -b 解析（外层仅 mem/swap 键；真实 free 输出恒 Mem 行先于
// Swap 行，字段序即 Python 插入序；缺行 → nil → 键省略，全缺 → JSON {}，
// Python 实跑一致）。
type FreeInfo struct {
	Mem  *MemStats `json:"mem,omitempty"`
	Swap *MemStats `json:"swap,omitempty"`
}

// ParseFree “free -b“ 输出（_parsers.py:298-310）：首列 rstrip(':')+lower
// 为 mem/swap 的行，数值列按 keys 元组位置对齐并以 min(列数, 6) 截断。
func ParseFree(output string) *FreeInfo {
	info := &FreeInfo{}
	for _, line := range splitLines(output) {
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		switch key := strings.ToLower(strings.TrimRight(parts[0], ":")); key { // rstrip(":") 全部尾冒号
		case "mem":
			info.Mem = freeRow(parts[1:])
		case "swap":
			info.Swap = freeRow(parts[1:])
		}
	}
	return info
}

// freeRow 数值列按 total..available 位置对齐截断（_parse_free 内层 dict 推导）。
func freeRow(nums []string) *MemStats {
	row := &MemStats{}
	targets := [...]*string{&row.Total, &row.Used, &row.Free, &row.Shared, &row.BuffCache, &row.Available}
	n := len(nums)
	if len(targets) < n {
		n = len(targets)
	}
	for i := 0; i < n; i++ {
		*targets[i] = nums[i]
	}
	return row
}

// uptimeRe 正则原文（_parsers.py:316-319）：`up\s+(.+?),\s+(\d+)\s+users?,
// \s+load average:\s+([\d.,\s]+)`。RE2 兼容（懒惰 +?、字符类 [\d.,\s]）。
// 既知差异：\d/\s Unicode vs ASCII（入参 ASCII，不钉）。
var uptimeRe = regexp.MustCompile(
	`up\s+(.+?),\s+(\d+)\s+users?,\s+load average:\s+([\d.,\s]+)`)

// uptimeRe 捕获组下标（up=1 users=2 load=3）。
const (
	upUptime = 1
	upUsers  = 2
	upLoad   = 3
)

// UptimeInfo uptime 解析（raw 恒在；命中正则时尾附 uptime/users/load_average
// ——指针承载键存在性：users=0 也必须出现在 JSON（Python 实跑），未命中整键
// 缺位）。
type UptimeInfo struct {
	Raw         string   `json:"raw"`
	Uptime      *string  `json:"uptime,omitempty"`
	Users       *int     `json:"users,omitempty"`
	LoadAverage []string `json:"load_average,omitempty"`
}

// ParseUptime uptime 输出（_parsers.py:313-324）：users 经 groupInt（\d+ 语法
// 错误不可达）；load_average 按逗号切分逐段 strip（恒 ≥1 段，Python split 同）。
func ParseUptime(output string) *UptimeInfo {
	info := &UptimeInfo{Raw: strings.TrimSpace(output)}
	m := uptimeRe.FindStringSubmatch(output)
	if m == nil {
		return info
	}
	uptime := strings.TrimSpace(m[upUptime])
	users := groupInt(m[upUsers])
	info.Uptime = &uptime
	info.Users = &users
	info.LoadAverage = []string{}
	for _, part := range strings.Split(m[upLoad], ",") {
		info.LoadAverage = append(info.LoadAverage, strings.TrimSpace(part))
	}
	return info
}
