package parsers

import (
	"regexp"
	"strings"
)

// 批次二解析器（_parsers.py:348-579 逐行移植）：stat / ls -la / find -printf /
// find -ls / file -b 分类 / grep -n -C 上下文状态机。返回形态沿用批次一约定：
// 固定键 dict → 有序 struct（键序 = Python dict 构造序）；可变键 dict（stat
// 部分键、ls_long 的 base_path 分支）→ KV——部分行省键的 wire 形态与 Python
// 完全一致（struct 会多出零值键）。

// ---- stat -c 自定义格式（_parsers.py:348-375）----

// statFields `_STAT_FMT = "%n|%U|%G|%s|%A|%F|%x|%y|%z"` 的字段序（Python
// _STAT_FIELDS 原文）。
var statFields = [...]string{
	"name", "owner", "group", "size", "permissions",
	"file_type", "access_time", "modify_time", "change_time",
}

// ParseStatLines `stat -c` 自定义格式输出（按 `|` 分隔）→ 行字典列表
// （_parsers.py:363-375）：空行跳过；`line.split("|")` 非压缩切分（文件名含
// | 时列偏移，Python 取前 9 列余列丢弃——实跑钉死）；每值两侧 strip；少于
// 9 列 → 尾部键整个缺席（dict 推导 min(len(parts), 9) 语义，KV 省键对齐）。
func ParseStatLines(output string) []*KV {
	rows := []*KV{}
	for _, line := range splitLines(output) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "|")
		n := len(parts)
		if len(statFields) < n {
			n = len(statFields)
		}
		row := NewKV()
		for i := 0; i < n; i++ {
			row.Set(statFields[i], strings.TrimSpace(parts[i]))
		}
		rows = append(rows, row)
	}
	return rows
}

// ---- ls -la 长格式 / find -ls（_parsers.py:378-424, 546-579）----

// lsTypeMap `_LS_TYPE_MAP` 原文：权限首字符 → 类型名。
var lsTypeMap = map[string]string{
	"d": "directory",
	"-": "file",
	"l": "symlink",
	"b": "block device",
	"c": "character device",
	"p": "named pipe",
	"s": "socket",
}

// lsTypeName `_LS_TYPE_MAP.get(首字符, "unknown")`。首字符按 rune 取（Python
// perms[0] 为首字符；权限列 ASCII 为主，rune 切分保多字节安全）。default
// "unknown"：调用方已限首字符 ∈ d-lbcps 时不可达，find -ls 路径可达。
func lsTypeName(perms string) string {
	prefix := perms
	for _, r := range perms { // 取首 rune
		prefix = string(r)
		break
	}
	if t, ok := lsTypeMap[prefix]; ok {
		return t
	}
	return "unknown"
}

// ParseLSLong `ls -la` 长格式 → 条目列表（_parsers.py:389-424）。basePath 非
// 空（Python falsy 语义）时尾附 path/type/mtime；skipDots 剔除 . 与 ..。
// split(None, 8) → 9 列：权限首字符须 ∈ "d-lbcps" 否则整行跳过（total 头、
// 短行同此）；name = parts[8] 尾段全文——symlink 箭头「bin -> /usr/bin」整体
// 并入 name（Python 实跑同）；日期 = parts[5:8] 三列单空格拼接；path =
// rstrip('/') 后的 basePath + "/" + name（尾斜杠去全部，"/" → "/name"）。
func ParseLSLong(output, basePath string, skipDots bool) []*KV {
	entries := []*KV{}
	for _, line := range splitLines(output) {
		parts := pySplitN(line, 8)
		if len(parts) < 9 || !strings.Contains("d-lbcps", firstRune(parts[0])) {
			continue
		}
		perms, name := parts[0], parts[8]
		if skipDots && (name == "." || name == "..") {
			continue
		}
		date := strings.Join(parts[5:8], " ")
		entry := NewKV()
		entry.Set("name", name)
		entry.Set("permissions", perms)
		entry.Set("links", parts[1])
		entry.Set("owner", parts[2])
		entry.Set("group", parts[3])
		entry.Set("size", parts[4])
		entry.Set("date", date)
		if basePath != "" {
			entry.Set("path", strings.TrimRight(basePath, "/")+"/"+name)
			entry.Set("type", lsTypeName(perms))
			entry.Set("mtime", date) // Python 同为 parts[5:8] 拼接
		}
		entries = append(entries, entry)
	}
	return entries
}

// firstRune 字符串首 rune（空串 → ""；Python s[:1] 语义）。
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}

// ---- find -printf（_parsers.py:427-443）----

// FindPrintfRow `find -printf '%m %u %g %s %p'` 单行（键序 = Python dict 构
// 造序）。
type FindPrintfRow struct {
	Permissions string `json:"permissions"`
	Owner       string `json:"owner"`
	Group       string `json:"group"`
	Size        string `json:"size"`
	Path        string `json:"path"`
}

// ParseFindPrintf `find -printf '%m %u %g %s %p'` 输出（_parsers.py:427-443）：
// split(None, 4) → 5 列，尾列 path 含空格整体保留；不足 5 列跳过。
func ParseFindPrintf(output string) []FindPrintfRow {
	rows := []FindPrintfRow{}
	for _, line := range splitLines(output) {
		parts := pySplitN(line, 4)
		if len(parts) < 5 {
			continue
		}
		rows = append(rows, FindPrintfRow{parts[0], parts[1], parts[2], parts[3], parts[4]})
	}
	return rows
}

// ---- find -ls（_parsers.py:546-579）----

// FindLSEntry `find -ls`（= ls -dils）单行 11 列 → 8 键（inode/blocks 按规格
// 不返回；键序 = Python dict 构造序）。
type FindLSEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Type       string `json:"type"`
	Size       string `json:"size"`
	Owner      string `json:"owner"`
	Group      string `json:"group"`
	Permission string `json:"permission"`
	Mtime      string `json:"mtime"`
}

// ParseFindLS `find -ls` 输出（_parsers.py:546-579）：split(None, 10) → 11 列；
// name = path 末段（rsplit('/', 1)），无斜杠取原值；mtime = parts[7:10] 三列
// （月日时）拼接。
func ParseFindLS(output string) []FindLSEntry {
	entries := []FindLSEntry{}
	for _, line := range splitLines(output) {
		parts := pySplitN(line, 10)
		if len(parts) < 11 {
			continue
		}
		perms, fullPath := parts[2], parts[10]
		name := fullPath
		if i := strings.LastIndexByte(fullPath, '/'); i >= 0 {
			name = fullPath[i+1:] // rsplit('/', 1)[-1]；"/x/" → ""
		}
		entries = append(entries, FindLSEntry{
			Name:       name,
			Path:       fullPath,
			Type:       lsTypeName(perms),
			Size:       parts[6],
			Owner:      parts[4],
			Group:      parts[5],
			Permission: perms,
			Mtime:      strings.Join(parts[7:10], " "),
		})
	}
	return entries
}

// ---- file -b 分类（_parsers.py:450-473）----

// textFileKeywords/binaryFileKeywords `_TEXT_FILE_KEYWORDS`/`_BINARY_FILE_KEYWORDS`
// 原文（表序保留供比对；语义为「任一子串命中」与表序无关）。
var textFileKeywords = [...]string{
	"text", "ascii", "unicode", "utf-8", "utf8", "json", "yaml",
	"xml", "ini", "script", "configuration", "log", "csv", "html",
	"empty", "source",
}

var binaryFileKeywords = [...]string{
	"elf", "binary", "sqlite", "database", "image", "archive",
	"compressed", "device", "socket", "pipe", "bytecode", "wasm",
	"data",
}

// IsTextFileType `file -b` 描述串 → 是否文本（_parsers.py:465-473）。文本关键
// 词优先：命中即真（"JSON data" 含 data 仍为文本；"Minix filesystem" 因 mi-ni-x
// 含子串 ini 判文本——Python 实跑钉死）；二进制关键词命中即假；未知默认非文
// 本。既知差异：str.lower 与 strings.ToLower 的特殊 Unicode 大小写（如 İ）
// 归一不同——描述串 ASCII 为主，不钉。
func IsTextFileType(fileDesc string) bool {
	desc := strings.ToLower(fileDesc)
	for _, kw := range textFileKeywords {
		if strings.Contains(desc, kw) {
			return true
		}
	}
	for _, kw := range binaryFileKeywords {
		if strings.Contains(desc, kw) {
			return false
		}
	}
	return false
}

// ---- grep -n -C 上下文解析（_parsers.py:480-539）----

// grepGroupSepRe 组分隔符 `^--$`（Python re.split MULTILINE 原文 → Go (?m)；
// 两侧均「行首行尾恰为 --」：四连横线不命中、"--x"/"x--" 不命中）。RE2 兼容。
var grepGroupSepRe = regexp.MustCompile(`(?m)^--$`)

// grepLineRe 匹配/上下文行 `^(\d+)([:-])(.*)$`（re.match 起锚 + 行内 $；输入
// 为 splitLines 切分后的行、无尾随 \n，Python $ 的尾随换行豁免不可达）。RE2
// 兼容。
var grepLineRe = regexp.MustCompile(`^(\d+)([:-])(.*)$`)

// grepLineRe 捕获组下标（行号=1 分隔符=2 内容=3）。
const (
	glNum  = 1
	glSep  = 2
	glText = 3
)

// GrepMatch 单个匹配项（键序 = Python dict 构造序）。context_before/after 恒
// 非 nil（Python 恒为 list，空列表序列化为 [] 非 null）。
type GrepMatch struct {
	LineNumber    int      `json:"line_number"`
	Content       string   `json:"content"`
	ContextBefore []string `json:"context_before"`
	ContextAfter  []string `json:"context_after"`
}

// grepLine 组内单行解析态（parsed 元组 (行号, 是否匹配行, 内容)）。
type grepLine struct {
	ln      int
	isMatch bool
	content string
}

// ParseGrepContext `grep -n -C` 输出 → 结构化匹配列表（_parsers.py:480-539）。
// 流程：`(?m)^--$` 切组 → 组内逐行跳过空白行、正则解析为 (行号, 是否匹配,
// 内容) → 组内匹配行各自归属前后文：before = 组内上一匹配（无则组首）之后到
// 本匹配间的上下文行，after = 本匹配到组内下一匹配（无则组尾）间的上下文行
// ——相邻匹配的边界上下文行双侧共享（同时出现在前者的 after 与后者的 before，
// 实跑钉死）。max_matches 截断为「先追加后判界」：max <= 0 时仍返回 1 条
// （Python 实跑同款语义）；截断即时返回、后续组不再扫描。
func ParseGrepContext(output string, maxMatches int) []GrepMatch {
	results := []GrepMatch{}
	for _, group := range grepGroupSepRe.Split(output, -1) {
		var parsed []grepLine
		for _, line := range splitLines(group) {
			if strings.TrimSpace(line) == "" {
				continue
			}
			m := grepLineRe.FindStringSubmatch(line)
			if m == nil {
				continue // 二进制提示行 / 无行号行 / 纯数字行等整行丢弃
			}
			parsed = append(parsed, grepLine{groupInt(m[glNum]), m[glSep] == ":", m[glText]})
		}

		matchIndices := []int{}
		for i, p := range parsed {
			if p.isMatch {
				matchIndices = append(matchIndices, i)
			}
		}
		for idxPos, matchIdx := range matchIndices {
			prev := -1
			if idxPos > 0 {
				prev = matchIndices[idxPos-1]
			}
			before := []string{}
			for j := prev + 1; j < matchIdx; j++ {
				if !parsed[j].isMatch {
					before = append(before, parsed[j].content)
				}
			}
			nxt := len(parsed)
			if idxPos+1 < len(matchIndices) {
				nxt = matchIndices[idxPos+1]
			}
			after := []string{}
			for j := matchIdx + 1; j < nxt; j++ {
				if !parsed[j].isMatch {
					after = append(after, parsed[j].content)
				}
			}
			results = append(results, GrepMatch{
				LineNumber:    parsed[matchIdx].ln,
				Content:       parsed[matchIdx].content,
				ContextBefore: before,
				ContextAfter:  after,
			})
			if len(results) >= maxMatches {
				return results
			}
		}
	}
	return results
}
