package scheduler

import "unicode"

// token 估算单源（批次三十六，对标 ZCode compact/manual.ts 本地估算：字符数÷3、中文按
// 2 倍字符计）。用途：跨轮压缩的压力触发判定（foldHistoryOnOverwrite）——不追求精确，
// 只需与 provider usage 同数量级；真值仍以 llm_usage 事件为准（预算结算用真值，本函数
// 只做「要不要压缩」的廉价预判）。
//
// 口径：CJK/全角/Kana/Hangul 计 2 单位，其余计 1 单位；tokens ≈ units/3。经验上中文
// 文本 ≈ 1 字 0.67 token、英文 ≈ 4 字符 1 token，与主流分词器的量级一致。

// EstimateTokens 估算文本 token 数（非空文本下限 1）。
func EstimateTokens(s string) int {
	if s == "" {
		return 0
	}
	units := 0
	for _, r := range s {
		units += runeUnits(r)
	}
	return units/3 + 1
}

func runeUnits(r rune) int {
	if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) ||
		unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		(r >= 0x3000 && r <= 0x303F) || // CJK 标点
		(r >= 0xFF00 && r <= 0xFFEF) { // 全角形式
		return 2
	}
	return 1
}
