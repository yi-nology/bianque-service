// ShellQuote：POSIX shell 词法引用（对含 shell 元字符的串加单引号；空串 → "”"）。
// 内核 = oekit/pkg/shellx.QuoteMinimal（批次五百八十二收编；pkg v0.51.0 按本仓
// 下沉提案 pkg#515 补的最小引用变体）：
//
//	IsSafeWord 为真原样返回；空串返回 "''"；其余走 shellx.Quote 单引号包裹。
//	安全字符集 = shlex.quote 的 `[^\w@%+=:,./-]`（ASCII \w），非 ASCII 一律不安全。
//
// 此前「安全词原样」这条**策略**在本包自造（一条正则 + 三元判断），而策略与转义
// 内核分居两仓 ⇒ 上游一旦调字符集，本包静默不同步。现两者同源，本包只剩一行转发。
package sshx

import (
	"strings"

	"github.com/oekit/pkg/shellx"
)

// ShellQuote shlex.quote 等价（策略与转义同为上游单源）。测试逐例核对
// （shellquote_test.go：黄金用例覆盖安全词/空串/内嵌单引号/非 ASCII）。
func ShellQuote(s string) string {
	return shellx.QuoteMinimal(s)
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
