// reason_text.go — 拒绝原因的人话映射（批次五百二十五）。
//
// 为什么需要这一层：原因码是**枚举**（台账/分桶按码），但闸拒绝时那句话是回投给
// 用户的。直接把码投回去（「未接单：listed_inferred」）会让用户看到内部词汇，而且
// listed_inferred 在「被拒」语境下读起来像「放行了」——用户据此判断会完全错。
//
// 三条纪律：
//
//	这是**显示层**，不参与任何判定：判定只认 admission.Decide 的 Disposition。
//	码必须原样附在后面（人话会改，码不会；支持侧要能 grep）。
//	每个 Reason 常量都必须有映射（用例钉住穷尽）——漏一个就是一次「用户看到英文码」。
package intake

import "git.enjoye.top/enjoydream/bianque/internal/admission"

// RefuseText 拒绝原因的人话 + 码。未知码回落到码本身（不伪造原因）。
func RefuseText(dec admission.Decision) string {
	txt, ok := refuseTexts[dec.Reason]
	if !ok {
		txt = string(dec.Reason)
	}
	if dec.Reason == "" {
		return txt
	}
	return txt + "（" + string(dec.Reason) + "）"
}

var refuseTexts = map[admission.Reason]string{
	admission.ReasonListedInferred:      "该来源未点名（只在点名时接单）",
	admission.ReasonUnlistedAddressed:   "该来源不在白名单",
	admission.ReasonUnlistedUnaddressed: "该来源不在白名单且未点名",
	admission.ReasonScopeDirectOnly:     "该来源只接指派",
	admission.ReasonBotNeverAccepts:     "机器人触发不接单",
	admission.ReasonNoSenderAddressOnly: "该来源没有发送者，需先点名",
	admission.ReasonInvalidConfig:       "准入配置写坏了，已按不接单处理",
	// 这两条在 enforce 档不会走到（explicit 恒放行），但映射表必须与枚举同宽：
	// 「现在走不到」不等于「以后走不到」，缺映射时用户看到的是英文码。
	admission.ReasonAddressedExplicit: "已按点名接单",
}

// AllReasons 原因码全集（用例用它钉「映射表与枚举同宽」）。
func AllReasons() []admission.Reason {
	return []admission.Reason{
		admission.ReasonAddressedExplicit,
		admission.ReasonListedInferred,
		admission.ReasonScopeDirectOnly,
		admission.ReasonUnlistedAddressed,
		admission.ReasonUnlistedUnaddressed,
		admission.ReasonBotNeverAccepts,
		admission.ReasonNoSenderAddressOnly,
		admission.ReasonInvalidConfig,
	}
}
