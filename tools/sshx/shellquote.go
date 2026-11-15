// ShellQuote：POSIX shell 词法引用（对含 shell 元字符的串加单引号；空串 → ”）。
// 转义内核 = oekit/pkg/shellx.Quote（批次五百七十九）：单引号内唯一特殊的字符
// 是单引号本身，关引号+转义+重开由上游单源；本包只保留 **shlex.quote 的
// 「安全词原样」策略**（shellx 明确只做转义、不决定策略——是否省引号是宿主
// 口径）。判定正则：
//
//	_find_unsafe = re.compile(r'[^\w@%+=:,./-]', re.ASCII)
//	若无不安全字符原样返回；空串返回 "''"；否则交 shellx.Quote 包裹。
//
// 注：Go 的 \w 天然 ASCII（[0-9A-Za-z_]），与 re.ASCII 语义一致；非 ASCII
// 字符（中文等）同样判为不安全 → 加引号。
package sshx

import (
	"regexp"
	"strings"

	"github.com/oekit/pkg/shellx"
)

// shlexUnsafe shlex.quote 的不安全字符判定（安全词省引号的**策略**面）。
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// ShellQuote shlex.quote 等价：空串返回空引用；无不安全字符原样返回；否则单引号
// 包裹（内嵌单引号的转义形态随 shellx 单源：`'\”`，与 shlex 的 `'"'"'` 语义等
// 价——都是关引号、转义、重开）。测试逐例核对（shellquote_test.go）。
func ShellQuote(s string) string {
	if s != "" && !shlexUnsafe.MatchString(s) {
		return s
	}
	return shellx.Quote(s)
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
