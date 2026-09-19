// ShellQuote：CPython shlex.quote 的 Go 等价物。security-assistant _run_remote
// 把 argv 逐个 shlex.quote 后空格连接（server.py:496），askops observe 亦有同构
// 私有实现（internal/askops/observe.go shellQuote）——按任务裁决 askops 保持不动，
// 本包为 securityx 提供导出版本，实现与 CPython shlex.py 逐字对齐：
//
//	_find_unsafe = re.compile(r'[^\w@%+=:,./-]', re.ASCII)
//	若无不安全字符原样返回；空串返回 "''"；否则单引号包裹并把内嵌单引号
//	按 '"'"' 拼接（关引号+转义引号+重开引号）。
//
// 注：Go 的 \w 天然 ASCII（[0-9A-Za-z_]），与 re.ASCII 语义一致；非 ASCII
// 字符（中文等）同样判为不安全 → 加引号（shlex.quote 同）。
package sshx

import (
	"regexp"
	"strings"
)

// shlexUnsafe shlex.quote 的不安全字符判定（CPython shlex.py 逐字）。
var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// ShellQuote shlex.quote 等价：空串返回空引用（连续两个 ASCII 单引号字符）；
// 无不安全字符原样返回；否则单引号包裹，内嵌单引号按 shlex 语义拼 '"'"'。
// 测试对照 CPython 逐一核对（internal/sshx/shellquote_test.go）。
func ShellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
