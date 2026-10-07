// 文件工具簇 payload 构建：
// read_file / tail_file / grep_file / list_directory 与共享预检 _precheck_text_file。
//
// 预检（test -f → file -b → stat -c %s）失败即返回完整 SError 信封串
// （"" = 通过），错误串逐字；tail_file 以 allow_large 豁免 100MB 限制。
// file 命令缺失（本地 ENOENT、远端 rc 127——Alpine/BusyBox 最小镜像常态）
// 时类型判定降级：head -c 8192 探头 NUL 扫描，读取命令面（sed/tail/grep）不变；
// 其余 file 失败形态维持原 SError 契约。grep 的 rc==1/空输出不是失败
// （matched=false 仍 SOK）；list_directory 递归 find 60s、非递归 ls 默认
// 20s；depth 非递归恒 1。
//
// _MAX_READABLE_FILE_SIZE = 100*1024*1024。
package securityx

import (
	"fmt"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/servers/securityx/parsers"
)

// maxReadableFileSize _MAX_READABLE_FILE_SIZE。
const maxReadableFileSize = 100 * 1024 * 1024

// precheckTextFile _precheck_text_file：存在性/类型/大小
// 三连校验，失败返回完整错误信封（"" = 可安全读取）。allowLarge 供 tail_file
// 跳过 100MB 限制（tail 只读末尾少量行）。
//
// file 命令缺失降级（见文件头注释）：head -c 探头只看文件头，read/tail 的
// 整读内容另有 NUL 复扫兜底，grep 仅依赖本探头。head 在 BusyBox/GNU 均内建
// 支持 -c（Alpine 3.19 实测），不引入新依赖。
func precheckTextFile(host, path string, allowLarge bool) string {
	// 1. 存在性 / 常规文件检查。
	testRes := runFn(host, []string{"test", "-f", path}, defaultTimeout)
	if !resOK(testRes) {
		return SError("file not found or not a regular file", fmt.Sprintf("path: %s", path))
	}
	// 2. 文件类型检查（text vs binary）；file 缺失走降级探头。
	fileRes := runFn(host, []string{"file", "-b", path}, defaultTimeout)
	fileDesc := fileRes.Stdout // run 层已 strip
	switch {
	case resOK(fileRes) && fileDesc != "":
		if !parsers.IsTextFileType(fileDesc) {
			return SError("Binary file not supported", fmt.Sprintf("path: %s, type: %s", path, fileDesc))
		}
	case fileCmdMissing(fileRes):
		if err := probeBinaryHead(host, path); err != "" {
			return err
		}
	default:
		return SError("cannot determine file type", fmt.Sprintf("path: %s, file command failed", path))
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

// headProbeBytes 降级类型探头的读取上限（字节）：只探文件头，不整读。
const headProbeBytes = 8192

// fileCmdMissing file 命令缺失判定（降级触发条件）：本地 exec ENOENT
// （runtime.go 钉点 rc=None + stderr "command not found: ..." 前缀）与远端
// shell rc 127。其余失败（rc 1、探测/传输错误）不视为缺失，维持原 SError。
func fileCmdMissing(res RunResult) bool {
	if res.ReturnCode == nil {
		return strings.HasPrefix(res.Stderr, "command not found")
	}
	return *res.ReturnCode == 127
}

// probeBinaryHead file 缺失降级探头：head -c 截取文件头做 NUL 扫描——含 NUL
// 判二进制；head 失败视为探头不可用，不静默放行。
func probeBinaryHead(host, path string) string {
	res := runFn(host, []string{"head", "-c", strconv.Itoa(headProbeBytes), path}, defaultTimeout)
	if !resOK(res) {
		return SError("cannot determine file type",
			fmt.Sprintf("path: %s, head probe failed (file command unavailable)", path))
	}
	if looksBinary(res.Stdout) {
		return SError("Binary file not supported",
			fmt.Sprintf("path: %s, type: binary (NUL byte in first %d bytes; file command unavailable)",
				path, headProbeBytes))
	}
	return ""
}

// looksBinary 内容二进制判定：NUL 字节即二进制（降级探头与读取后复扫共用）。
func looksBinary(s string) bool { return strings.ContainsRune(s, 0) }

// pathInvalidErr path 校验失败的统一信封（server.py 四处同款）。
func pathInvalidErr(path string) string {
	return SError("path 参数非法", fmt.Sprintf("path 必须为绝对路径，实际: %s", pyQuote(path)))
}

// ---- Collect Tool 8：read_file----

// lineRange 行号区间。
type lineRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// readData 键序 = Python 插入序。
type readData struct {
	Path          string    `json:"path"`
	Exists        bool      `json:"exists"`
	LineRange     lineRange `json:"line_range"`
	TotalReturned int       `json:"total_returned"`
	Truncated     bool      `json:"truncated"`
	Content       string    `json:"content"`
}

// readFileJSON read_file 主体。startLine/endLine 传 0
// 等价 Python None（ValidateInt 对 <minimum 的入参本就回落 default，两路同归）。
// 行号归一：el = min(el, sl+ml-1)；`sed -n "{sl},{el}p" path`，绝不 cat。
func readFileJSON(host, path string, startLine, endLine, maxLines int) string {
	p := ValidatePath(path)
	if p == "" {
		return pathInvalidErr(path)
	}
	ml := ValidateInt(maxLines, 200, 1, 500)

	// 行号归一。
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
	// file 缺失降级路径的兜底：探头只看头部，整读内容复扫一次 NUL
	// （file 可用路径下文本类描述不可能含 NUL，该守卫对既有契约无感）。
	if looksBinary(content) {
		return SError("Binary file not supported",
			fmt.Sprintf("path: %s, type: binary (NUL byte in content; file command unavailable)", path))
	}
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

// ---- Collect Tool 9：tail_file----

// tailData 键序 = Python 插入序。
type tailData struct {
	Path      string `json:"path"`
	Lines     int    `json:"lines"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
}

// tailFileJSON tail_file 主体：allow_large 豁免 100MB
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
	// 降级路径兜底 NUL 复扫（同 read_file）。
	if looksBinary(content) {
		return SError("Binary file not supported",
			fmt.Sprintf("path: %s, type: binary (NUL byte in content; file command unavailable)", path))
	}
	totalReturned := len(splitList(content))
	truncated := totalReturned >= n

	data := tailData{Path: p, Lines: totalReturned, Truncated: truncated, Content: content}
	return SOK("file tail read", data)
}

// ---- Collect Tool 10：grep_file----

// grepData 键序 = Python 插入序。
type grepData struct {
	Path       string              `json:"path"`
	Keyword    string              `json:"keyword"`
	Matched    bool                `json:"matched"`
	MatchCount int                 `json:"match_count"`
	Results    []parsers.GrepMatch `json:"results"`
}

// grepFileJSON grep_file 主体：`grep -m {mm} -n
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

// ---- Collect Tool 11：list_directory----

// listData 键序 = Python 插入序。
type listData struct {
	Path       string `json:"path"`
	Recursive  bool   `json:"recursive"`
	Depth      int    `json:"depth"`
	EntryCount int    `json:"entry_count"`
	Truncated  bool   `json:"truncated"`
	Entries    []any  `json:"entries"`
}

// listDirectoryJSON list_directory 主体：递归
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
