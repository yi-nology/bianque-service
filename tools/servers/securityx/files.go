// 文件工具簇 payload 构建（server.py:561-619 预检 + :1192-1512 四工具逐字移植）：
// read_file / tail_file / grep_file / list_directory 与共享预检 _precheck_text_file。
//
// 预检三连（test -f → file -b → stat -c %s）失败即返回完整 SError 信封串
// （"" = 通过），四种错误串逐字；tail_file 以 allow_large 豁免 100MB 限制。
// grep 的 rc==1/空输出不是失败（matched=false 仍 SOK）；list_directory 递归
// find 60s、非递归 ls 默认 20s；depth 非递归恒 1。
//
// 真相源：security-assistant/server.py:561-619、:1192-1512；
// _MAX_READABLE_FILE_SIZE = 100*1024*1024（server.py:135）。
package securityx

import (
	"fmt"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/servers/securityx/parsers"
)

// maxReadableFileSize _MAX_READABLE_FILE_SIZE（server.py:135）。
const maxReadableFileSize = 100 * 1024 * 1024

// precheckTextFile _precheck_text_file（server.py:561-619）：存在性/类型/大小
// 三连校验，失败返回完整错误信封（"" = 可安全读取）。allowLarge 供 tail_file
// 跳过 100MB 限制（tail 只读末尾少量行）。
func precheckTextFile(host, path string, allowLarge bool) string {
	// 1. 存在性 / 常规文件检查。
	testRes := runFn(host, []string{"test", "-f", path}, defaultTimeout)
	if !resOK(testRes) {
		return SError("file not found or not a regular file", fmt.Sprintf("path: %s", path))
	}
	// 2. 文件类型检查（text vs binary）。
	fileRes := runFn(host, []string{"file", "-b", path}, defaultTimeout)
	fileDesc := fileRes.Stdout // run 层已 strip
	if !resOK(fileRes) || fileDesc == "" {
		return SError("cannot determine file type", fmt.Sprintf("path: %s, file command failed", path))
	}
	if !parsers.IsTextFileType(fileDesc) {
		return SError("Binary file not supported", fmt.Sprintf("path: %s, type: %s", path, fileDesc))
	}
	// 3. 文件大小检查。
	statRes := runFn(host, []string{"stat", "-c", "%s", path}, defaultTimeout)
	sizeStr := statRes.Stdout
	size, err := strconv.Atoi(sizeStr)
	if err != nil {
		return SError("cannot determine file size",
			fmt.Sprintf("path: %s, stat output: %s", path, pyQuote(sizeStr)))
	}
	if size > maxReadableFileSize && !allowLarge {
		return SError("File too large",
			fmt.Sprintf("path: %s, size: %d bytes, limit: %d bytes", path, size, maxReadableFileSize))
	}
	return ""
}

// pathInvalidErr path 校验失败的统一信封（server.py 四处同款）。
func pathInvalidErr(path string) string {
	return SError("path 参数非法", fmt.Sprintf("path 必须为绝对路径，实际: %s", pyQuote(path)))
}

// ---- Collect Tool 8：read_file（server.py:1192-1266）----

// lineRange 行号区间（server.py:1261：end = sl + total_returned - 1）。
type lineRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// readData 键序 = Python 插入序（server.py:1258-1265）。
type readData struct {
	Path          string    `json:"path"`
	Exists        bool      `json:"exists"`
	LineRange     lineRange `json:"line_range"`
	TotalReturned int       `json:"total_returned"`
	Truncated     bool      `json:"truncated"`
	Content       string    `json:"content"`
}

// readFileJSON read_file 主体（server.py:1192-1266）。startLine/endLine 传 0
// 等价 Python None（ValidateInt 对 <minimum 的入参本就回落 default，两路同归）。
// 行号归一：el = min(el, sl+ml-1)；`sed -n "{sl},{el}p" path`，绝不 cat。
func readFileJSON(host, path string, startLine, endLine, maxLines int) string {
	p := ValidatePath(path)
	if p == "" {
		return pathInvalidErr(path)
	}
	ml := ValidateInt(maxLines, 200, 1, 500)

	// 行号归一（server.py:1225-1241）。
	sl := 1
	if startLine != 0 {
		sl = ValidateInt(startLine, 1, 1, 10_000_000)
	}
	el := sl + ml - 1
	if endLine != 0 {
		el = ValidateInt(endLine, sl+ml-1, sl, 10_000_000)
	}
	el = min(el, sl+ml-1) // 钳位到 max_lines

	// 预检：存在性、文件类型、文件大小。
	if err := precheckTextFile(host, p, false); err != "" {
		return err
	}

	// 经 sed -n 读取（绝不 cat）。
	res := runFn(host, []string{"sed", "-n", fmt.Sprintf("%d,%dp", sl, el), p}, defaultTimeout)
	if !resOK(res) {
		return SError("failed to read file", res.Stderr)
	}

	content := res.Stdout
	totalReturned := len(splitList(content))
	truncated := totalReturned >= ml

	data := readData{
		Path:          p,
		Exists:        true,
		LineRange:     lineRange{Start: sl, End: sl + totalReturned - 1},
		TotalReturned: totalReturned,
		Truncated:     truncated,
		Content:       content,
	}
	return SOK("file content read", data)
}

// ---- Collect Tool 9：tail_file（server.py:1276-1324）----

// tailData 键序 = Python 插入序（server.py:1318-1323；lines = 实际返回行数）。
type tailData struct {
	Path      string `json:"path"`
	Lines     int    `json:"lines"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
}

// tailFileJSON tail_file 主体（server.py:1276-1324）：allow_large 豁免 100MB
// （tail 只读末尾），lines 钳 1..1000。
func tailFileJSON(host, path string, lines int) string {
	p := ValidatePath(path)
	if p == "" {
		return pathInvalidErr(path)
	}
	n := ValidateInt(lines, 200, 1, 1000)

	// 预检：存在性、文件类型、文件大小（允许大文件）。
	if err := precheckTextFile(host, p, true); err != "" {
		return err
	}

	res := runFn(host, []string{"tail", "-n", strconv.Itoa(n), p}, defaultTimeout)
	if !resOK(res) {
		return SError("failed to read file", res.Stderr)
	}

	content := res.Stdout
	totalReturned := len(splitList(content))
	truncated := totalReturned >= n

	data := tailData{Path: p, Lines: totalReturned, Truncated: truncated, Content: content}
	return SOK("file tail read", data)
}

// ---- Collect Tool 10：grep_file（server.py:1334-1426）----

// grepData 键序 = Python 插入序（server.py:1405-1410/1419-1425）。
type grepData struct {
	Path       string              `json:"path"`
	Keyword    string              `json:"keyword"`
	Matched    bool                `json:"matched"`
	MatchCount int                 `json:"match_count"`
	Results    []parsers.GrepMatch `json:"results"`
}

// grepFileJSON grep_file 主体（server.py:1334-1426）：`grep -m {mm} -n
// [-C {ctx}] [-i] -- {kw} {path}` 60s；rc>1 → SError；rc==1/空输出 →
// matched=false 仍 SOK（未找到匹配不视为失败）。
func grepFileJSON(host, path, keyword string, ignoreCase bool, context, maxMatches int) string {
	p := ValidatePath(path)
	if p == "" {
		return pathInvalidErr(path)
	}

	kw := ValidateStr(keyword, 512)
	if kw == "" {
		return SError("keyword 参数非法", "keyword 不能为空")
	}

	ctx := ValidateInt(context, 3, 0, 10)
	mm := ValidateInt(maxMatches, 100, 1, 500)

	// 预检：存在性、文件类型、文件大小。
	if err := precheckTextFile(host, p, false); err != "" {
		return err
	}

	// 组装 grep：-m（上限）、-n（行号）、-C（上下文）、可选 -i（忽略大小写）。
	cmd := []string{"grep", "-m", strconv.Itoa(mm), "-n"}
	if ctx > 0 {
		cmd = append(cmd, "-C", strconv.Itoa(ctx))
	}
	if ignoreCase {
		cmd = append(cmd, "-i")
	}
	cmd = append(cmd, "--", kw, p)

	res := runFn(host, cmd, 60)
	rc := res.ReturnCode

	// grep 返回码：0=有匹配 1=无匹配 2+=错误。
	if rc != nil && *rc > 1 {
		return SError("grep failed", res.Stderr)
	}

	if (rc != nil && *rc == 1) || strings.TrimSpace(res.Stdout) == "" {
		// 无匹配 — 不是错误。
		data := grepData{Path: p, Keyword: kw, Matched: false, MatchCount: 0,
			Results: []parsers.GrepMatch{}}
		return SOK("grep completed, no matches", data)
	}

	// 带上下文解析匹配。
	results := parsers.ParseGrepContext(res.Stdout, mm)
	data := grepData{Path: p, Keyword: kw, Matched: true,
		MatchCount: len(results), Results: results}
	return SOK("grep completed", data)
}

// ---- Collect Tool 11：list_directory（server.py:1436-1512）----

// listData 键序 = Python 插入序（server.py:1504-1511；depth 非递归恒 1）。
type listData struct {
	Path       string `json:"path"`
	Recursive  bool   `json:"recursive"`
	Depth      int    `json:"depth"`
	EntryCount int    `json:"entry_count"`
	Truncated  bool   `json:"truncated"`
	Entries    []any  `json:"entries"`
}

// listDirectoryJSON list_directory 主体（server.py:1436-1512）：递归
// `find -maxdepth {d} -ls`（60s → ParseFindLS）；非递归 `ls -la`（→
// ParseLSLong base_path=p skip_dots）。
func listDirectoryJSON(host, path string, recursive bool, depth, maxEntries int) string {
	p := ValidatePath(path)
	if p == "" {
		return pathInvalidErr(path)
	}

	d := ValidateInt(depth, 2, 1, 5)
	me := ValidateInt(maxEntries, 500, 1, 1000)

	// 目录存在性。
	testRes := runFn(host, []string{"test", "-d", p}, defaultTimeout)
	if !resOK(testRes) {
		return SError("directory not found", fmt.Sprintf("path: %s", p))
	}

	var entries []any
	if recursive {
		res := runFn(host, []string{"find", p, "-maxdepth", strconv.Itoa(d), "-ls"}, 60)
		if !resOK(res) {
			return SError("failed to list directory", res.Stderr)
		}
		entries = anySlice(parsers.ParseFindLS(res.Stdout))
	} else {
		res := runFn(host, []string{"ls", "-la", p}, defaultTimeout)
		if !resOK(res) {
			return SError("failed to list directory", res.Stderr)
		}
		entries = anySlice(parsers.ParseLSLong(res.Stdout, p, true))
	}

	truncated := len(entries) > me
	if truncated {
		entries = entries[:me]
	}

	depthOut := d
	if !recursive {
		depthOut = 1
	}
	data := listData{
		Path:       p,
		Recursive:  recursive,
		Depth:      depthOut,
		EntryCount: len(entries),
		Truncated:  truncated,
		Entries:    entries,
	}
	return SOK("directory listed", data)
}
