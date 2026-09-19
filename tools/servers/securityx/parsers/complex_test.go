package parsers

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// 批次二解析器（_parsers.py:348-579）golden 测试。期望值全部经 python3 实跑
// 取证：
//
//	python3 -c "import sys; sys.path.insert(0,'security-assistant'); \
//	  import _parsers; print(json.dumps(_parsers._parse_xxx(...), \
//	  ensure_ascii=False, separators=(',',':')))"
//
// 与 result.Marshal（ensure_ascii=False 等价）逐字节比对。可变键 dict
// （stat 部分键、ls_long 的 base_path 分支）用 KV 承载——部分行省键的 wire
// 形态与 Python 完全一致（struct 会多出零值键）；固定键 dict 用有序 struct。

// TestParseStatLines stat -c 自定义格式（%n|%U|%G|%s|%A|%F|%x|%y|%z）按 `|`
// 切分；空行跳过；字段两侧空白 strip；多于 9 列（文件名含 |）多余列丢弃；
// 少于 9 列 → 尾部键整个缺席（非空串）。
func TestParseStatLines(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"9 字段全量", "/etc/passwd|root|root|1234|644|regular file|2024-06-01 12:00:00.000000000 +0800|2024-05-01 09:00:00.000000000 +0800|2024-05-01 09:00:01.000000000 +0800",
			`[{"name":"/etc/passwd","owner":"root","group":"root","size":"1234","permissions":"644","file_type":"regular file","access_time":"2024-06-01 12:00:00.000000000 +0800","modify_time":"2024-05-01 09:00:00.000000000 +0800","change_time":"2024-05-01 09:00:01.000000000 +0800"}]`},
		{"多行+空行跳过+11 列多余列丢弃", "/etc/passwd|root|root|1234|644|regular file|2024-06-01 12:00:00.000 +0800|2024-05-01 09:00:00.000 +0800|2024-05-01 09:00:01.000 +0800\n\n/etc/sha|1|2|3|4|5|6|7|8|9|EXTRA\n",
			`[{"name":"/etc/passwd","owner":"root","group":"root","size":"1234","permissions":"644","file_type":"regular file","access_time":"2024-06-01 12:00:00.000 +0800","modify_time":"2024-05-01 09:00:00.000 +0800","change_time":"2024-05-01 09:00:01.000 +0800"},{"name":"/etc/sha","owner":"1","group":"2","size":"3","permissions":"4","file_type":"5","access_time":"6","modify_time":"7","change_time":"8"}]`},
		{"6 列 → 尾部键缺席（非空串）", "/etc/hosts|root|root|188|644|regular file",
			`[{"name":"/etc/hosts","owner":"root","group":"root","size":"188","permissions":"644","file_type":"regular file"}]`},
		{"字段两侧空白 strip", "/etc/passwd| root |root|1234|644|regular file|a|b|c",
			`[{"name":"/etc/passwd","owner":"root","group":"root","size":"1234","permissions":"644","file_type":"regular file","access_time":"a","modify_time":"b","change_time":"c"}]`},
		{"空输出 → []", "", `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := result.Marshal(ParseStatLines(c.in)); got != c.want {
				t.Fatalf("ParseStatLines golden 不符:\n got  %s\n want %s", got, c.want)
			}
		})
	}
}

// TestParseLSLong ls -la 长格式：split(None, 8) → 9 列、权限首字符限 d-lbcps、
// 日期 3 列拼接；symlink 箭头整体并入 name（parts[8] 为尾段全文，Python 实跑
// 同）；base_path 非空 → 尾附 path/type/mtime（rstrip('/') 去全部尾斜杠）；
// skip_dots 剔除 . 与 ..。
func TestParseLSLong(t *testing.T) {
	lsSample := "total 24\n" +
		"drwxr-xr-x  2 root root 4096 Jun  1 12:00 .\n" +
		"drwxr-xr-x 13 root root 4096 May 20 09:30 ..\n" +
		"-rw-r-----  1 root shadow 1234 Jun  3 08:15 shadow\n" +
		"lrwxrwxrwx  1 root root 7 Jun  1 12:00 bin -> /usr/bin\n" +
		"short line\n"
	cases := []struct {
		name     string
		in       string
		basePath string
		skipDots bool
		want     string
	}{
		{"无 base_path：7 键 + symlink 尾段并入 name + total 行跳过", lsSample, "", false,
			`[{"name":".","permissions":"drwxr-xr-x","links":"2","owner":"root","group":"root","size":"4096","date":"Jun 1 12:00"},{"name":"..","permissions":"drwxr-xr-x","links":"13","owner":"root","group":"root","size":"4096","date":"May 20 09:30"},{"name":"shadow","permissions":"-rw-r-----","links":"1","owner":"root","group":"shadow","size":"1234","date":"Jun 3 08:15"},{"name":"bin -> /usr/bin","permissions":"lrwxrwxrwx","links":"1","owner":"root","group":"root","size":"7","date":"Jun 1 12:00"}]`},
		{"base_path + skip_dots：10 键 + 点目录剔除", lsSample, "/etc", true,
			`[{"name":"shadow","permissions":"-rw-r-----","links":"1","owner":"root","group":"shadow","size":"1234","date":"Jun 3 08:15","path":"/etc/shadow","type":"file","mtime":"Jun 3 08:15"},{"name":"bin -> /usr/bin","permissions":"lrwxrwxrwx","links":"1","owner":"root","group":"root","size":"7","date":"Jun 1 12:00","path":"/etc/bin -> /usr/bin","type":"symlink","mtime":"Jun 1 12:00"}]`},
		{"base_path 尾斜杠 rstrip + name 含空格", "drwx------ 2 root root 4096 Jan 2 03:04 my dir with spaces\n", "/var/log/", false,
			`[{"name":"my dir with spaces","permissions":"drwx------","links":"2","owner":"root","group":"root","size":"4096","date":"Jan 2 03:04","path":"/var/log/my dir with spaces","type":"directory","mtime":"Jan 2 03:04"}]`},
		{"空输出 → []", "", "/etc", false, `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := result.Marshal(ParseLSLong(c.in, c.basePath, c.skipDots)); got != c.want {
				t.Fatalf("ParseLSLong golden 不符:\n got  %s\n want %s", got, c.want)
			}
		})
	}
}

// TestParseFindPrintf find -printf '%m %u %g %s %p'：split(None, 4) → 5 列，
// 尾列 path 含空格整体保留；不足 5 列跳过。
func TestParseFindPrintf(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"常规+空行+短行跳过+含空格路径", "644 root root 1024 /etc/passwd\n0755 root root 4096 /etc\n\nshort\n600 root daemon 88 /var/tmp/my file.txt\n",
			`[{"permissions":"644","owner":"root","group":"root","size":"1024","path":"/etc/passwd"},{"permissions":"0755","owner":"root","group":"root","size":"4096","path":"/etc"},{"permissions":"600","owner":"root","group":"daemon","size":"88","path":"/var/tmp/my file.txt"}]`},
		{"空输出 → []", "", `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := result.Marshal(ParseFindPrintf(c.in)); got != c.want {
				t.Fatalf("ParseFindPrintf golden 不符:\n got  %s\n want %s", got, c.want)
			}
		})
	}
}

// TestParseFindLS find -ls（= ls -dils）11 列 → 8 键（inode/blocks 不返回）；
// name 取 path 末段（rsplit('/', 1)），无斜杠取原值；mtime = 月日时 3 列拼接。
func TestParseFindLS(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"11 列常规+symlink 末段+mtime 两列时间", "131074    4 drwxr-xr-x 123 root root 4096 Jun  1 12:00 /etc/pam.d\n131075    4 -rw-r-----  1 root shadow 1234 Jun  3 08:15 /etc/shadow\n   917517    4 lrwxrwxrwx   1 root root     7 Jun  1  2023 /etc/bin -> /usr/b\nshort\n",
			`[{"name":"pam.d","path":"/etc/pam.d","type":"directory","size":"4096","owner":"root","group":"root","permission":"drwxr-xr-x","mtime":"Jun 1 12:00"},{"name":"shadow","path":"/etc/shadow","type":"file","size":"1234","owner":"root","group":"shadow","permission":"-rw-r-----","mtime":"Jun 3 08:15"},{"name":"b","path":"/etc/bin -> /usr/b","type":"symlink","size":"7","owner":"root","group":"root","permission":"lrwxrwxrwx","mtime":"Jun 1 2023"}]`},
		{"path 无斜杠 → name=path", "5 1 -rw-r--r-- 1 root root 10 Jun 1 12:00 noslash.txt\n",
			`[{"name":"noslash.txt","path":"noslash.txt","type":"file","size":"10","owner":"root","group":"root","permission":"-rw-r--r--","mtime":"Jun 1 12:00"}]`},
		{"空输出 → []", "", `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := result.Marshal(ParseFindLS(c.in)); got != c.want {
				t.Fatalf("ParseFindLS golden 不符:\n got  %s\n want %s", got, c.want)
			}
		})
	}
}

// TestIsTextFileType file -b 描述分类：文本关键词优先命中即真（"JSON data" 含
// data 仍为文本；"Python script, ASCII text executable" 含 executable 仍为文
// 本）；"Minix filesystem" 命中 ini（mi-ni-x 含子串 ini）→ 文本（Python 实跑
// 钉死）；二进制关键词命中即假；未知默认非文本；大小写不敏感。
func TestIsTextFileType(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"ASCII text", "ASCII text", true},
		{"script+executable 仍为文本", "Python script, ASCII text executable", true},
		{"JSON data：文本关键词优先", "JSON data", true},
		{"UTF-8 Unicode text", "Unicode text, UTF-8 Unicode text", true},
		{"empty", "empty", true},
		{"shadow script text executable", "a /etc/shadow script text executable", true},
		{"ELF executable", "ELF 64-bit LSB executable, x86-64", false},
		{"SQLite database", "SQLite 3.x database", false},
		{"gzip compressed data", "gzip compressed data", false},
		{"Minix 命中 ini 子串 → 文本", "Minix filesystem, version 2", true},
		{"block special 未知 → 非文本", "/dev/zero: block special", false},
		{"大写命中小写关键词", "ASCII TEXT", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsTextFileType(c.in); got != c.want {
				t.Fatalf("IsTextFileType(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// TestParseGrepContext grep -n -C 输出解析（全项目最复杂状态机）：
// `(?m)^--$` 分组、`^(\d+)([:-])(.*)$` 匹配/上下文区分、组内前后文归属
// （相邻匹配共享边界行）、max_matches 截断（含 max<=0 仍返回 1 条的先斩后奏
// 语义）、不可解析行（二进制提示、无行号行、纯数字行）整行跳过。
func TestParseGrepContext(t *testing.T) {
	cases := []struct {
		name string
		in   string
		mm   int
		want string
	}{
		{"单组：前后文 + 组内首个匹配 prev=-1 分支", "1-before1\n2-before2\n3:match line\n4-after1\n5-after2\n", 100,
			`[{"line_number":3,"content":"match line","context_before":["before1","before2"],"context_after":["after1","after2"]}]`},
		{"多组：-- 分隔、各组独立归属", "1:root hit\n2-ctx\n--\n5-pre\n6:second hit\n7-post\n", 100,
			`[{"line_number":1,"content":"root hit","context_before":[],"context_after":["ctx"]},{"line_number":6,"content":"second hit","context_before":["pre"],"context_after":["post"]}]`},
		{"跨界重叠：相邻匹配共享边界行（mid 双侧归属）", "10:a\n11:shared-high\n12-mid\n13:shared-low\n14:b\n", 100,
			`[{"line_number":10,"content":"a","context_before":[],"context_after":[]},{"line_number":11,"content":"shared-high","context_before":[],"context_after":["mid"]},{"line_number":13,"content":"shared-low","context_before":["mid"],"context_after":[]},{"line_number":14,"content":"b","context_before":[],"context_after":[]}]`},
		{"max_matches=2 组内截断", "1:a\n2:x1\n3-m\n4:x2\n5:b\n--\n6:c\n7:x3\n8:d\n", 2,
			`[{"line_number":1,"content":"a","context_before":[],"context_after":[]},{"line_number":2,"content":"x1","context_before":[],"context_after":["m"]}]`},
		{"max_matches=1", "1:a\n2:x1\n3-m\n4:x2\n5:b\n--\n6:c\n7:x3\n8:d\n", 1,
			`[{"line_number":1,"content":"a","context_before":[],"context_after":[]}]`},
		{"max_matches=0：先追加后判界 → 仍返回 1 条", "1:a\n2:x1\n3-m\n4:x2\n5:b\n--\n6:c\n7:x3\n8:d\n", 0,
			`[{"line_number":1,"content":"a","context_before":[],"context_after":[]}]`},
		{"无匹配 → []", "plain line\nanother\n", 100, `[]`},
		{"空输出 → []", "", 100, `[]`},
		{"仅分隔线 → []", "--\n--\n", 100, `[]`},
		{"冒号匹配/横杠上下文 + 二进制提示行与无行号行跳过", "1-ctx\n2:hit\nBinary file /var/log/auth.log matches\n3-ctx\nno-number line\n4:tail hit\n", 100,
			`[{"line_number":2,"content":"hit","context_before":["ctx"],"context_after":["ctx"]},{"line_number":4,"content":"tail hit","context_before":["ctx"],"context_after":[]}]`},
		{"组内空行跳过 + 空内容匹配 + 纯数字行跳过", "1:first\n\n2:\n99\n8-ctx\n9:last\n", 100,
			`[{"line_number":1,"content":"first","context_before":[],"context_after":[]},{"line_number":2,"content":"","context_before":[],"context_after":["ctx"]},{"line_number":9,"content":"last","context_before":["ctx"],"context_after":[]}]`},
		{"前导 -- → 首组为空", "--\n1:hit\n2-after\n", 100,
			`[{"line_number":1,"content":"hit","context_before":[],"context_after":["after"]}]`},
		{"四连横线非分隔符（^--$ 不命中），整行按不可解析跳过", "1:x\n----\n2:y\n", 100,
			`[{"line_number":1,"content":"x","context_before":[],"context_after":[]},{"line_number":2,"content":"y","context_before":[],"context_after":[]}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := result.Marshal(ParseGrepContext(c.in, c.mm)); got != c.want {
				t.Fatalf("ParseGrepContext golden 不符:\n got  %s\n want %s", got, c.want)
			}
		})
	}
}
