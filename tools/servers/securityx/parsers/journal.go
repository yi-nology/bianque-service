package parsers

import (
	"regexp"
	"strings"
)

// journalRe 正则原文（_parsers.py:18-24，双时间戳分支：ISO「T/空格分隔 +
// 可选 +HHMM」| syslog「缩写月 + 空格补位日」）。RE2 兼容（无回溯专有结构）。
// 既知差异：\d/\s Unicode 类 vs ASCII（入参 ASCII 日志行，不钉）；Python `$`
// 的尾随换行豁免——本包输入为 splitLines 切分后的行、无尾随 \n，不可达
// （直接以带尾随 \n 的整段调用本函数属超契约用法，Python/Go 结果不同不钉）。
var journalRe = regexp.MustCompile(
	`^(?P<ts>\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\+\d{4})?` +
		`|[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2})\s+` +
		`(?P<host>\S+)\s+` +
		`(?P<ident>[^:\[]+?)(?:\[(?P<pid>\d+)\])?:\s+` +
		`(?P<msg>.*)$`)

// journalRe 捕获组下标（ts=1 host=2 ident=3 pid=4 msg=5）。
const (
	jrTs    = 1
	jrHost  = 2
	jrIdent = 3
	jrPid   = 4
	jrMsg   = 5
)

// JournalLine 单条 journalctl/syslog 行解析结果（_parse_journal_line 返回
// dict，键序即字段序）。PID 用 *string 承载 Python None（无 [pid] → JSON
// null）。
type JournalLine struct {
	Timestamp string  `json:"timestamp"`
	Host      string  `json:"host"`
	Program   string  `json:"program"`
	PID       *string `json:"pid"`
	Message   string  `json:"message"`
}

// ParseJournalLine 解析单条 journalctl/syslog 行（_parsers.py:27-38）；无法
// 解析返回 nil（Python None）。
func ParseJournalLine(line string) *JournalLine {
	m := journalRe.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	var pid *string
	if p := m[jrPid]; p != "" { // \d+ 不可能匹配空串：空 ⇔ 组未参与（Python None）
		pid = &p
	}
	return &JournalLine{
		Timestamp: m[jrTs],
		Host:      m[jrHost],
		Program:   m[jrIdent],
		PID:       pid,
		Message:   m[jrMsg],
	}
}

// JournalLogEntry ParseLogLines 命中解析的条目（parsed 键在前、source/type
// 尾附，键序 = Python dict 构造序）。
type JournalLogEntry struct {
	JournalLine
	Source string `json:"source"`
	Type   string `json:"type"`
}

// RawLogEntry 解析失败行的回退条目（{"raw": line} + source/type 尾附）。
type RawLogEntry struct {
	RawEntry
	Source string `json:"source"`
	Type   string `json:"type"`
}

// ParseLogLines 日志原始输出 → 结构化条目列表（_parsers.py:41-62）：空行跳过；
// keyword 非空时按大小写不敏感子串过滤（空串 = Python falsy → 不过滤）；解析
// 失败行回退 {"raw": line}；每条尾附 source/type。
func ParseLogLines(output, source, logType, keyword string) []any {
	var kw string
	if keyword != "" {
		kw = strings.ToLower(keyword)
	}
	entries := []any{}
	for _, line := range splitLines(output) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(line), kw) {
			continue
		}
		if jl := ParseJournalLine(line); jl != nil {
			entries = append(entries, JournalLogEntry{JournalLine: *jl, Source: source, Type: logType})
			continue
		}
		entries = append(entries, RawLogEntry{RawEntry: RawEntry{Raw: line}, Source: source, Type: logType})
	}
	return entries
}
