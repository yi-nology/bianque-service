// 增量 UTF-8 解码器（批次四百五十五）。
//
// ⭐ 为什么不能「每块独立解码」：PTY 输出是**字节流**，一个 3 字节的 CJK 字符
// 可能被读边界切成两半。逐块 `decode("utf-8", errors="replace")` 会把半截字符
// 变成 `U+FFFD` 替换符 ⇒ **中文输出在高频/大输出下出现乱码**。
// （这是 octop 服务端的实际做法——`terminal.py:360` 逐块独立解码、全仓无增量
// 解码器——本仓不抄这个缺陷，见台账 §8.97.1。）
//
// 本实现保留**不完整的尾字节**等下一块补齐；只有真正非法的字节才吐替换符。
package terminal

import (
	"strings"
	"unicode/utf8"
)

// utf8Stream 增量解码器状态（**每会话一个**：解码状态不可跨会话共享）。
type utf8Stream struct {
	pending []byte
}

// decode 喂入一块原始字节，返回本块可安全解码的文本。
//
// 语义：
//
//	· 完整 rune → 原样输出；
//	· 尾部不完整 rune（多字节被切断）→ **保留等下一块**，本块不输出；
//	· 非法字节（非完整 rune 且解码失败）→ 输出 `U+FFFD` 并消费 1 字节（防死循环）。
func (s *utf8Stream) decode(chunk []byte) string {
	if len(chunk) == 0 {
		return ""
	}
	s.pending = append(s.pending, chunk...)
	var b strings.Builder
	for len(s.pending) > 0 {
		if !utf8.FullRune(s.pending) {
			// 尾部是不完整的多字节序列：等下一块。
			break
		}
		r, size := utf8.DecodeRune(s.pending)
		if r == utf8.RuneError && size <= 1 {
			// 非法字节：吐替换符并消费 1 字节。
			b.WriteRune(utf8.RuneError)
			s.pending = s.pending[1:]
			continue
		}
		b.Write(s.pending[:size])
		s.pending = s.pending[size:]
	}
	return b.String()
}

// flush 强制把残余字节吐出（会话结束时的收尾，避免最后半个字符永久滞留）。
func (s *utf8Stream) flush() string {
	if len(s.pending) == 0 {
		return ""
	}
	var b strings.Builder
	for len(s.pending) > 0 {
		b.WriteRune(utf8.RuneError)
		s.pending = s.pending[1:]
	}
	return b.String()
}
