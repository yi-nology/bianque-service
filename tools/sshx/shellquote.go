// ShellQuote：POSIX shell 词法引用（对含 shell 元字符的串加单引号，内嵌单引号
// 按 '"'"' 拼接；空串 → ”）。askops observe 有同构私有实现（按任务裁决保持
// 不动），本包为 securityx 提供导出版本。判定正则：
//
//	_find_unsafe = re.compile(r'[^\w@%+=:,./-]', re.ASCII)
//	若无不安全字符原样返回；空串返回 "''"；否则单引号包裹并把内嵌单引号
//	按 '"'"' 拼接（关引号+转义引号+重开引号）。
//
// 注：Go 的 \w 天然 ASCII（[0-9A-Za-z_]），与 re.ASCII 语义一致；非 ASCII
// 字符（中文等）同样判为不安全 → 加引号。
package sshx

import (
	"regexp"
	"strings"
)

// shlexUnsafe shlex.quote 的不安全字符判定。
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// ShellQuote shlex.quote 等价：空串返回空引用（连续两个 ASCII 单引号字符）；
// 无不安全字符原样返回；否则单引号包裹，内嵌单引号按 shlex 语义拼 '"'"'。
// 测试逐例核对（shellquote_test.go）。
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ReprQuote Python repr 的字符串引号子集（跨工具面单源，2026-10-03 复用批——
// askops errQuote 与 securityx pyQuote 此前的逐字同构副本收敛）：默认单引号；
// 含 ' 且不含 " 时改双引号；两者皆有回单引号并转义 '。入参是短 token——控制
// 字符/反斜杠转义不处理（协议外输入由上游按原样拒绝）。
func ReprQuote(s string) string {
	switch {
	case strings.Contains(s, "'") && !strings.Contains(s, `"`):
		return `"` + s + `"`
	case strings.Contains(s, "'") && strings.Contains(s, `"`):
		return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
	default:
		return "'" + s + "'"
	}
}
