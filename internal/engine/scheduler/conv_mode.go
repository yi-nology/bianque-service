package scheduler

// 会话对话模式（批次四十，对标 ZCode runtime_mode / 计划-执行分流）：用户在创建或
// 会话中显式选择「这类问题走什么流程」，模式本身就是分诊答案——quick/deep 轮跳过词表
// 与意图分类 LLM，直接构造确定性 Decision。模式只改流程选择，审批闸门/执行策略/预算
// 闸均不受影响。
//
//   - auto（空值缺省）：智能分诊，现状不变（routeInput 全流程）；
//   - quick：快速咨询——跳过分诊直派 platform/ask-ops 单环节应答（1 次 LLM 秒级），
//     适用概念咨询/报告解读/追问；
//   - deep：深度诊断——绑定链 > 绑定专家 > 强制故障链，适用明确事故但怕分诊轻判。
//
// LLM 面以 SystemReminder（批次三十六单源，对标 ZCode runtime_mode 通道）声明当前
// 模式，让模型知道自己在什么模式下被提问。

import (
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

const (
	ConvModeAuto  = "auto"
	ConvModeQuick = "quick"
	ConvModeDeep  = "deep"
)

// sessionConvMode 归一会话模式（空串/未知值回落 auto——旧会话行无该列值）。
func sessionConvMode(sess *model.Session) string {
	switch sess.ConvMode {
	case ConvModeQuick, ConvModeDeep:
		return sess.ConvMode
	default:
		return ConvModeAuto
	}
}

// modeDecision 模式分诊：quick/deep 返回确定性 Decision；auto 返回零值（Target 空）
// 由调用方回落既有 routeInput。
// deep 的目标优先级：绑定链（粘性链是更明确的用户意图）> 绑定专家（直派不改道）>
// 故障链（无绑定时强制深诊）。
func (s *Scheduler) modeDecision(sess *model.Session) Decision {
	switch sessionConvMode(sess) {
	case ConvModeQuick:
		return Decision{Priority: "mode", Target: agents.AskOpsSlug, Source: "mode",
			Reason: "快速咨询模式：跳过分诊直派问答专家",
			Trace:  []TraceNode{{Layer: "mode", Label: "会话模式", Detail: "quick 快速咨询：单环节直派问答专家"}}}
	case ConvModeDeep:
		dec := Decision{Priority: "mode", Target: TargetFault, Source: "mode",
			Reason: "深度诊断模式：强制故障链",
			Trace:  []TraceNode{{Layer: "mode", Label: "会话模式", Detail: "deep 深度诊断：强制故障链"}}}
		if pin := strings.TrimSpace(sess.PinnedExpert); pin != "" {
			dec.Target = pin
			dec.Reason = "深度诊断模式：粘性专家直派"
			if s.d().Chains != nil && s.d().Chains[pin] != nil {
				dec.Reason = "深度诊断模式：粘性链直派"
			}
		}
		return dec
	}
	return Decision{}
}

// conversationModeReminder 模式声明进 LLM 面（quick/deep 才有；auto 不声明——分诊流
// 的上下文已足够）。复用 SystemReminder 单源：来源声明 + 嵌套伪造标签转义。
func conversationModeReminder(mode string) string {
	switch mode {
	case ConvModeQuick:
		return SystemReminder("conversation_mode",
			"当前会话处于「快速咨询」模式：用户要的是解释与建议，不是全面编排。请直接基于已有上下文简明作答，不要发起大规模采集。")
	case ConvModeDeep:
		return SystemReminder("conversation_mode",
			"当前会话处于「深度诊断」模式：用户需要完整深诊。请穷尽证据链再下结论，不满足于表面答案。")
	}
	return ""
}
