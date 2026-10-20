package contract

// 会话对话模式（批次四十，对标 ZCode runtime_mode / 计划-执行分流）：用户在创建或
// 会话中显式选择「这类问题走什么流程」，模式本身就是分诊答案——quick/deep 轮跳过词表
// 与意图分类 LLM，直接构造确定性 Decision。模式只改流程选择，审批闸门/执行策略/预算
// 闸均不受影响。
//
//   - auto（空值缺省）：智能分诊，现状不变（RouteInput 全流程）；
//   - quick：快速咨询——跳过分诊直派 platform/ask-ops 单环节应答（1 次 LLM 秒级），
//     适用概念咨询/报告解读/追问；
//   - deep：深度诊断——绑定链 > 绑定专家 > 强制故障链，适用明确事故但怕分诊轻判。
//
// 为什么模式词表与模式提醒进契约包：模式**词表**（有哪些模式）是编排面（handle.go
// 读会话模式决定是否下发提醒）与澄清面（模式分诊）共同的语言；**模式提醒**（声明给
// 模型的那段话）是跨簇共享的提示词载体——放任一簇都会让另一簇反向依赖它。
// 模式的**分诊决策**（哪个模式派哪个落点）仍属澄清簇私有，不进契约。

import (
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

const (
	// ConvModeAuto 智能分诊（缺省）。
	ConvModeAuto = "auto"
	// ConvModeQuick 快速咨询：跳过分诊直派问答专家。
	ConvModeQuick = "quick"
	// ConvModeDeep 深度诊断：绑定链 > 绑定专家 > 强制故障链。
	ConvModeDeep = "deep"
	// ConvModeGeneral 通用任务：锁通用轨只读顾问（域词不劫持——显式选择优先于词表仲裁）。
	ConvModeGeneral = "general"
	// ConvModeExplore 探索巡检：多域只读体检（patrol 编排），出口接沉淀建议。
	ConvModeExplore = "explore"
)

// SessionConvMode 归一会话模式（空串/未知值回落 auto——旧会话行无该列值）。
func SessionConvMode(sess *model.Session) string {
	switch sess.ConvMode {
	case ConvModeQuick, ConvModeDeep, ConvModeGeneral, ConvModeExplore:
		return sess.ConvMode
	default:
		return ConvModeAuto
	}
}

// ConversationModeReminder 模式声明进 LLM 面（quick/deep/general/explore 才有；auto
// 不声明——分诊流的上下文已足够）。复用 SystemReminder 单源：来源声明 + 嵌套伪造标签转义。
func ConversationModeReminder(mode string) string {
	switch mode {
	case ConvModeQuick:
		return SystemReminder("conversation_mode",
			"当前会话处于「快速咨询」模式：用户要的是解释与建议，不是全面编排。请直接基于已有上下文简明作答，不要发起大规模采集。")
	case ConvModeDeep:
		return SystemReminder("conversation_mode",
			"当前会话处于「深度诊断」模式：用户需要完整深诊。请穷尽证据链再下结论，不满足于表面答案。")
	case ConvModeGeneral:
		return SystemReminder("conversation_mode",
			"当前会话处于「通用任务」模式：用户的诉求是跨域任务（平台配置/内容生产/可行性评估）而非主机定点诊断。以只读顾问身份给出评估与方案草稿，不要发起针对主机的采集编排。")
	case ConvModeExplore:
		return SystemReminder("conversation_mode",
			"当前会话处于「探索巡检」模式：用户要环境整体体检而非定点排障。做多域只读采集与风险清单，不做变更动作。")
	}
	return ""
}
