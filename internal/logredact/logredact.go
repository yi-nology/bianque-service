// Package logredact 日志脱敏（PHASE3_PLAN WP-E2 / DONE_CHECKLIST §3.7）：
// 连接串/URL/头中的凭据在落日志前模式化打码——URL 内嵌账号口令、
// token/secret/password/api_key 查询与键值对、Bearer 头。
package logredact

import "regexp"

type rule struct {
	re   *regexp.Regexp
	repl string
}

var rules = []rule{
	// URL 内嵌凭据：nats://user:pass@host、postgres://bianque:pw@db…（scheme 不区分大小写）
	{regexp.MustCompile(`(?i)\b(nats|postgres|postgresql|mysql|mongodb|http|https|redis|amqp)://([^\s:@/]+):([^\s@/]+)@`), "$1://$2:****@"},
	// 键值对：token=xxx / api_key:xxx / …webhook/send?key=xxx（值截到 & 或空白）
	{regexp.MustCompile(`(?i)\b(token|secret|password|passwd|api_?key|access_?key|key)[=:]["']?([^\s&'"]+)`), "$1=****"},
	// Authorization 头
	{regexp.MustCompile(`(?i)(authorization|www-authenticate)\s*[:=]\s*\S+`), "$1=****"},
	{regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]+`), "Bearer ****"},
}

// Redact 返回打码后的文本（无命中原样返回）。
func Redact(s string) string {
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	return s
}
