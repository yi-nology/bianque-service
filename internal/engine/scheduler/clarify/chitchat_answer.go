// chitchat_answer.go 平台寒暄客套短路（批次二百六十一）：问候/感谢/道别等社交客套不进
// 诊断与巡检编排，也不落 P5 概念类兜底引导话术——确定性直答（回礼+能力引导），零环节
// 零 LLM。实弹 sess-1010-akyekwwv：一句「你好啊」七层决策树全落空掉进 P5 自答，用户收到
// 配置键（websearch.base_url/SearXNG）与「P5 自答：引导话术」等内部行话的机械报告，会话还
// 挂「目标待确认」向道好的人索要主机。判定槽位同 metaQuestionDecision（pre-mode 第三面，
// 判定次序即正确性）：explore/quick/deep 的模式短路对输入零判定，插进 intent.ClassifyAll 任何一层
// 都够不着模式短路——寒暄会被巡检语义碾过（元问题实弹 sess-1008-3gfvw7ed 同根源）。
package clarify

import (
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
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
	// chitchatBanterRe 玩笑族（批次二百六十二）：讲笑话/来段子类轻松请求。非首锚定
	// ——前置语境常见（「工作干完了，给我讲个程序员笑话放松一下」实弹曾落 P5 概念
	// 守卫冷拒）；动词+量词+笑话/段子构式收窄词面（「报告像笑话一样离谱」无讲述
	// 动词不命中），≤20 字上限+诉求尾缀排除双保险照旧。
	chitchatBanterRe = regexp.MustCompile(
		`(讲|说|来|发)(个|一个|俩|两个)?(冷|程序[员猿])?(笑话|段子)`)
)

// chitchatJokes 玩笑族轮换段子（按输入 rune 和取模确定性轮换，免状态；平台自我
// 表达单源在平台代码，同三族话术纪律）。
var chitchatJokes = []string{
	"程序员为什么总把万圣节和圣诞节搞混？因为 OCT 31 == DEC 25。",
	"程序员的老婆让他「买一个面包，如果看到鸡蛋，买十个」——他抱着十个面包回来了：我看到了鸡蛋。",
	"运维最动听的一句话是「已回滚」，最惊悚的一句是「我就改了个小配置」。",
}

// chitchatBanterReply 玩笑族直答：轮换段子+切回正题引导。
func chitchatBanterReply(lower string) string {
	sum := 0
	for _, r := range lower {
		sum += int(r)
	}
	return "来个应景的：" + chitchatJokes[sum%len(chitchatJokes)] + " 放松完毕——有主机或集群问题随时说，我马上切回正经模式。"
}

// chitchatReplies 三族直答话术（平台自我表达，同 meta 直答单源在平台代码，不走 hub 内容
// 资产）：问候=回礼+自我介绍+能力引导+示例问句；感谢/道别=短客套+再来引导。
var chitchatReplies = map[string]string{
	"greet":  "你好！我是扁鹊 智能平台。可以帮你做：主机故障排查、巡检与安全审计，也可以做研发评审、产品分析、工作流编排和知识问答。直接描述问题即可，例如「web-01 负载飙到 8，接口大量超时，帮忙排查」。",
	"thanks": "不客气！有其他问题，随时在本会话继续，或发起新会话。",
	"bye":    "再见！需要排查、巡检、评审或咨询时，随时发起新会话。",
	// banter 族直答在 chitchatDecision 内经 chitchatBanterReply 轮换生成，不落静态表。
}

var chitchatFamilyLabel = map[string]string{
	"greet":  "问候",
	"thanks": "感谢",
	"bye":    "道别",
	"banter": "玩笑",
}

// chitchatFamily 寒暄族判定：返回族名（greet/thanks/bye/banter），非寒暄返回空串。
func chitchatFamily(lower string) string {
	switch {
	case chitchatGreetRe.MatchString(lower):
		return "greet"
	case chitchatThanksRe.MatchString(lower):
		return "thanks"
	case chitchatByeRe.MatchString(lower):
		return "bye"
	case chitchatBanterRe.MatchString(lower):
		return "banter"
	default:
		return ""
	}
}

// chitchatDecision 寒暄客套短路判定（HandleTask pre-mode 第三面调用，meta 判定之后）。
// 命中返回 contract.TargetSelf 决策（Chitchat 卡随 intent_routed payload 下发）；未命中返回零值
// contract.Decision，调用方按原样回落模式/路由语义。
func (cl *Clarifier) ChitchatDecision(input string) contract.Decision {
	lower := strings.ToLower(strings.TrimSpace(input))
	if lower == "" || utf8.RuneCountInString(lower) > chitchatMaxRunes {
		return contract.Decision{}
	}
	family := chitchatFamily(lower)
	if family == "" {
		return contract.Decision{}
	}
	for _, w := range metaTailExclude {
		if strings.Contains(lower, w) {
			return contract.Decision{}
		}
	}
	answer := chitchatReplies[family]
	if family == "banter" {
		answer = chitchatBanterReply(lower)
	}
	return contract.Decision{
		Priority: "P5", Target: contract.TargetSelf, Source: "chitchat",
		Reason:   "寒暄客套直答：社交客套不进诊断与巡检编排",
		Chitchat: &contract.MetaAnswer{Question: input, Answer: answer},
		Trace: []contract.TraceNode{{Layer: "self", Label: "寒暄客套直答", Hit: true, Winner: true,
			Detail: chitchatFamilyLabel[family] + "族构式命中，零环节零 LLM 直答"}}}
}
