package policyver

import (
	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// FromConf 构造当前授权面：四块各取各的单源。
//
// 单源清单（改这里之前先改那边的单源，本包不持有第二份）：
//
//	Roles     ← auth.MatrixSnapshot()
//	Admission ← conf 的入口准入段（§3.2 接线后；当前无该段 ⇒ 零值=admission 缺省）
//	Tenancy   ← tenantpolicy.Policies()
//	Guards    ← conf 的授权相关开关与额度（逐项，白名单）
//
// 入参按 conf.Load 的产物使用（defaults 已折算）；本函数对两个「就地填值型」
// 缺省（approval.default_mode / fast_track.max_risk）改用 conf 的归一方法，
// 这样未过 defaults 的构造也不会算出另一个版本。
func FromConf(c *conf.Config) Surface {
	if c == nil {
		return Surface{}
	}
	return Surface{
		Roles: auth.MatrixSnapshot(),
		// 入口准入三格（批次五百二十五接线）：只取**矩阵**，不取 mode。
		//
		// 为什么 mode 不进指纹：矩阵回答「哪些身份允许做什么」（策略），mode 回答
		// 「这道闸开不开」（行为开关）。把开关塞进策略版本会让运维每翻一次开关就
		// 让全部存量会话的版本对不上——那是版本抖动，不是可追。
		Admission: admission.Config{
			ListedUnaddressed:   admission.Disposition(c.Intake.Matrix.ListedUnaddressed),
			UnlistedAddressed:   admission.Disposition(c.Intake.Matrix.UnlistedAddressed),
			UnlistedUnaddressed: admission.Disposition(c.Intake.Matrix.UnlistedUnaddressed),
		},
		Tenancy: tenantpolicy.Policies(),
		Guards:  guardsFrom(c),
	}
}

// guardsFrom conf → Guards（**只取授权相关项**，见 policyver 包文档的纳入判据）。
func guardsFrom(c *conf.Config) Guards {
	return Guards{
		AuthEnabled:      c.AuthEnabled(),
		IsolationEnabled: c.IsolationEnabled(),
		RegisterDisabled: c.Auth.RegisterDisabled,

		AnonDailyQuestions:    c.AnonDailyQuota(),
		AnonIPDaily:           c.AnonIPQuota(),
		UserDailyQuestions:    c.UserDailyQuota(),
		UserTokenBudget:       c.Auth.UserTokenBudget,
		RegIPDaily:            c.RegIPDailyQuota(),
		TeamDailySessionQuota: c.Teams.DailySessionQuota,

		ApprovalSeparateApprover: c.Approval.RequireSeparateApprover,
		ApprovalDefaultMode:      c.ApprovalMode(),
		ApprovalCuratedOnly:      c.Approval.CuratedOnly,
		FastTrackEnabled:         c.Approval.FastTrack.Enabled,
		FastTrackMaxRisk:         c.FastTrackRiskCap(),
	}
}
