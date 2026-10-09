// chitchat_answer.go 平台寒暄客套短路（批次二百六十一）：问候/感谢/道别等社交客套不进
// 诊断与巡检编排，也不落 P5 概念类兜底引导话术——确定性直答（回礼+能力引导），零环节
// 零 LLM。实弹 sess-1010-akyekwwv：一句「你好啊」七层决策树全落空掉进 P5 自答，用户收到
// 配置键（websearch.base_url/SearXNG）与「P5 自答：引导话术」等内部行话的机械报告，会话还
// 挂「目标待确认」向道好的人索要主机。判定槽位同 metaQuestionDecision（pre-mode 第三面，
// 判定次序即正确性）：explore/quick/deep 的模式短路对输入零判定，插进 classifyAll 任何一层
// 都够不着模式短路——寒暄会被巡检语义碾过（元问题实弹 sess-1008-3gfvw7ed 同根源）。
package scheduler

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// chitchatMaxRunes 寒暄长度上限：客套本质短句；长句即使带问候头也是带真诉求的复合句
// （「你好，想问下 K8s Pod 频繁重启原因」），交正常路由——与诉求尾缀排除双保险。
const chitchatMaxRunes = 20

// 寒暄客套词面三族。设计纪律同 metaQuestionFace（宁可放过不可错杀）：首锚定纯客套构式，
// 普通运维输入（「检查内存」「配置 nginx」）单侧不命中；命中后再过 metaTailExclude 诉求
// 尾缀排除（「你好，顺便检查内存」整句按既有路由走，问候诉求随正常流程带过）。
var (
	// chitchatGreetRe 问候族：你好/哈喽/早上好/在吗等开场客套（含可选程度前缀）。
	chitchatGreetRe = regexp.MustCompile(
		`^(你好|您好|哈喽|哈罗|hello|hi|hey|早上好|中午好|下午好|晚上好|早安|午安|好久不见|幸会|在吗|在不在|有人吗|有人在吗)`)
	// chitchatThanksRe 感谢族：谢谢/感谢/辛苦了等致谢客套（含可选程度前缀）。
	chitchatThanksRe = regexp.MustCompile(
		`^(非常|十分|太|真)?(谢谢|多谢|感谢|辛苦了|辛苦你|劳驾|费心了|thank you|thanks|thx)`)
	// chitchatByeRe 道别族：再见/拜拜/晚安/先走了等收尾客套。
	chitchatByeRe = regexp.MustCompile(
		`^(再见|拜拜|bye|goodbye|告辞|回见|下次见|晚安|先走了|我先撤|撤了|回聊)`)
)

// chitchatReplies 三族直答话术（平台自我表达，同 meta 直答单源在平台代码，不走 hub 内容
// 资产）：问候=回礼+自我介绍+能力引导+示例问句；感谢/道别=短客套+再来引导。
var chitchatReplies = map[string]string{
	"greet":  "你好！我是扁鹊智能运维平台。可以帮你做：主机故障排查、变更前巡检、安全基线审计、运维问答与通用任务。直接描述问题即可，例如「web-01 负载飙到 8，接口大量超时，帮忙排查」。",
	"thanks": "不客气！有其他主机或集群问题，随时在本会话继续，或发起新会话。",
	"bye":    "再见！需要排查、巡检或审计时，随时发起新会话。",
}

var chitchatFamilyLabel = map[string]string{
	"greet":  "问候",
	"thanks": "感谢",
	"bye":    "道别",
}

// chitchatFamily 寒暄族判定：返回族名（greet/thanks/bye），非寒暄返回空串。
func chitchatFamily(lower string) string {
	switch {
	case chitchatGreetRe.MatchString(lower):
		return "greet"
	case chitchatThanksRe.MatchString(lower):
		return "thanks"
	case chitchatByeRe.MatchString(lower):
		return "bye"
	default:
		return ""
	}
}

// chitchatDecision 寒暄客套短路判定（HandleTask pre-mode 第三面调用，meta 判定之后）。
// 命中返回 TargetSelf 决策（Chitchat 卡随 intent_routed payload 下发）；未命中返回零值
// Decision，调用方按原样回落模式/路由语义。
func (s *Scheduler) chitchatDecision(input string) Decision {
	lower := strings.ToLower(strings.TrimSpace(input))
	if lower == "" || utf8.RuneCountInString(lower) > chitchatMaxRunes {
		return Decision{}
	}
	family := chitchatFamily(lower)
	if family == "" {
		return Decision{}
	}
	for _, w := range metaTailExclude {
		if strings.Contains(lower, w) {
			return Decision{}
		}
	}
	return Decision{
		Priority: "P5", Target: TargetSelf, Source: "chitchat",
		Reason:   "寒暄客套直答：社交客套不进诊断与巡检编排",
		Chitchat: &MetaAnswer{Question: input, Answer: chitchatReplies[family]},
		Trace: []TraceNode{{Layer: "self", Label: "寒暄客套直答", Hit: true, Winner: true,
			Detail: chitchatFamilyLabel[family] + "族构式命中，零环节零 LLM 直答"}}}
}
