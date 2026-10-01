package scheduler

import "git.enjoye.top/enjoydream/agentkit/textutil"

// token 估算单源：CJK 感知口径（Han/Hangul/Kana/全角计 2 单位、units/3+1、非空
// 下限 1）自 agentkit v0.11.1 起单源 textutil.EstTokensCJK——纯 rune 计数对中文
// 系统性低估，中文为主的会话历史/报告用本口径。用途：跨轮压缩的压力触发判定
// （foldHistoryOnOverwrite）——不追求精确，只需与 provider usage 同数量级；真值
// 仍以 llm_usage 事件为准（预算结算用真值，本函数只做「要不要压缩」的廉价预判）。
func EstimateTokens(s string) int {
	return textutil.EstTokensCJK(s)
}
