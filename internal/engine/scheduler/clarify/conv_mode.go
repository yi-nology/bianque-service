package clarify

// 会话对话模式（批次四十，对标 ZCode runtime_mode / 计划-执行分流）：用户在创建或
// 会话中显式选择「这类问题走什么流程」，模式本身就是分诊答案——quick/deep 轮跳过词表
// 与意图分类 LLM，直接构造确定性 contract.Decision。模式只改流程选择，审批闸门/执行策略/预算
// 闸均不受影响。
//
//   - auto（空值缺省）：智能分诊，现状不变（routeInput 全流程）；
//   - quick：快速咨询——跳过分诊直派 platform/ask-ops 单环节应答（1 次 LLM 秒级），
//     适用概念咨询/报告解读/追问；
//   - deep：深度诊断——绑定链 > 绑定专家 > 强制故障链，适用明确事故但怕分诊轻判。
//
// LLM 面以 contract.SystemReminder（批次三十六单源，对标 ZCode runtime_mode 通道）声明当前
// 模式，让模型知道自己在什么模式下被提问。

import (
	"context"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ModeDecision 模式分诊：quick/deep 返回确定性 contract.Decision；auto 返回零值（Target 空）
// 由调用方回落既有 RouteInput。
// deep 的目标优先级：绑定链（粘性链是更明确的用户意图）> 绑定专家（直派不改道）>
// 故障链（无绑定时强制深诊）。
func (cl *Clarifier) ModeDecision(ctx context.Context, sess *model.Session) contract.Decision {
	switch contract.SessionConvMode(sess) {
	case contract.ConvModeQuick:
		return contract.Decision{Priority: "mode", Target: agents.AskOpsSlug, Source: "mode",
			Reason: "快速咨询模式：跳过分诊直派问答专家",
			Trace:  []contract.TraceNode{{Layer: "mode", Label: "会话模式", Detail: "quick 快速咨询：单环节直派问答专家"}}}
	case contract.ConvModeDeep:
		dec := contract.Decision{Priority: "mode", Target: contract.TargetFault, Source: "mode",
			Reason: "深度诊断模式：强制故障链",
			Trace:  []contract.TraceNode{{Layer: "mode", Label: "会话模式", Detail: "deep 深度诊断：强制故障链"}}}
		if pin := strings.TrimSpace(sess.PinnedExpert); pin != "" {
			dec.Target = pin
			dec.Reason = "深度诊断模式：粘性专家直派"
			if cl.Deps().Chains != nil && cl.Deps().Chains[pin] != nil {
				dec.Reason = "深度诊断模式：粘性链直派"
			}
		}
		return dec
	case contract.ConvModeGeneral:
		// 显性化守卫（spec §6.2）：通用顾问未在册/被插拔停用 → 温和回落 auto 分诊
		//（与路由层同判据同行为，管理员停用时零漂移；写入侧不拦——service 不得上溯 engine）。
		if cl.Deps().Intent != nil && cl.Deps().Intent.GeneralistRoutable(func(slug string) bool {
			return contract.ExpertEnabled(ctx, cl.Deps(), slug)
		}) {
			return contract.Decision{Priority: "mode", Target: contract.TargetGeneralist, Source: "mode",
				Reason: "通用任务模式：只读通用顾问承接（跨域配置/内容/评估，域词不劫持）",
				Trace:  []contract.TraceNode{{Layer: "mode", Label: "会话模式", Detail: "general 通用任务：锁通用轨只读顾问"}}}
		}
		return contract.Decision{}
	case contract.ConvModeExplore:
		return contract.Decision{Priority: "mode", Target: contract.TargetPatrol, Source: "mode",
			Reason: "探索巡检模式：并行多域只读体检",
			Trace:  []contract.TraceNode{{Layer: "mode", Label: "会话模式", Detail: "explore 探索巡检：多域只读采集"}}}
	}
	return contract.Decision{}
}
