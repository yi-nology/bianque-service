// sanitizeTo —— 三份同名异义 sanitize（harvest.sanitizeName / zip.sanitizeSkillName /
// a2aimport.sanitizeSlug）的单源骨架：逐 rune 白名单清洗。keep(r)=true 原样保留；
// repl(r) 返回替换字节（返回 0 = 直接丢弃）；结果按 trimCut 裁边；空串回退 fallback。
// 各调用方的保留集/替换符/裁剪/兜底差异全部参数化，行为与原实现逐字节一致。
package markettool

import "strings"

func sanitizeTo(s string, keep func(rune) bool, repl func(rune) byte, trimCut, fallback string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case keep(r):
			b.WriteRune(r)
		case repl != nil && repl(r) != 0:
			b.WriteByte(repl(r))
		}
	}
	out := strings.Trim(b.String(), trimCut)
	if out == "" {
		return fallback
	}
	return out
}

func isASCIILetterDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
