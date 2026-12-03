// Package policyver 授权策略指纹（批次五百一十八）：把「谁能让我干活」的
// 授权面折成一个可追的版本号。
//
// # 为什么需要它
//
// 本仓有 policy_mode（**用什么档跑**），但没有「**凭什么被允许跑**」的版本面。
// 规则改过之后，无法回答「这个会话的授权今天还成立吗」——方案 §3.3 把这条记成
// 「现在的真空」。有了指纹：历史会话行能回答「它是按哪一版策略放行的」，诊断面
// 能回答「两台机器的授权面是不是同一版」，策略漂移从「靠人记得」变成「可查」。
//
// # 只哈希授权相关面（方案 §9 红线）
//
// 把整份 conf 丢进哈希是最省事也最没用的一种：改一条日志保留天数就换一次授权
// 版本 ⇒ 版本号被噪声淹没，重校验面会把整库会话都判成「需重验」。故 Surface
// **只有四块显式清单**（角色矩阵 / 准入矩阵 / 租户策略 / 授权档位），
// FromConf 逐项白名单取数，其余配置段**物理上进不来**（结构体里没有字段可放）。
//
// Guards 每一项的纳入判据是同一句话：**它是否改变「某个身份能执行的动作集合」**。
// 按此判据排除的（并有用例钉住）：password_policy（口令多长不改变谁能做什么）、
// force_password_change（前置条件不是能力）、identity_guard（执行完整性）、
// otel / events.retention_days / generalist 等纯运行面。
//
// # 归一化：同语义必须同版本
//
// 三种写法语义等价、版本**必须**相同，否则「版本变了」这条信号会被自己的写法
// 差异污染（方案红线「policy_version 抖动」）：
//
//   - 角色/能力词顺序（map 遍历序与 slice 排列）
//   - 准入三格「未配置」与「显式写成缺省」（admission.Effective 折算）
//   - 租户策略登记顺序（按表名排序）
//
// # 边界：本包不算「授权是什么」
//
// 它只**测量**已声明的授权面，不产生判定：角色能力单源在 auth.MatrixSnapshot，
// 准入缺省单源在 admission，租户策略单源在 tenantpolicy，conf 归一单源在 conf。
// 本包若自己判一遍「谁能做什么」，就是第二个事实源——那正是本仓反复记录的
// 「声明面 ≠ 执行面」族。
package policyver

import (
	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// Surface 授权相关面的显式清单（四块，别的不进来）。
type Surface struct {
	// Roles 角色 → 能力词（来自 auth.MatrixSnapshot，单源）。
	Roles map[string][]auth.Permission
	// Admission 准入三格（来自 conf 的 intake 面；当前 §3.2 未接线 ⇒ 零值 =
	// admission 缺省。接线时只需在这里填值，指纹自动带上）。
	Admission admission.Config
	// Tenancy 租户可见性策略（来自 tenantpolicy.Policies，单源）。
	Tenancy []tenantpolicy.Policy
	// Guards 授权档位（conf 里与授权相关的归一取值）。
	Guards Guards
}

// Guards 授权档位：conf 里**改变身份动作集合**的那些开关与额度。
//
// ⚠️ 每一项都是**归一后的有效值**（bool/int/string），不是指针、不是原始配置值：
// nil 与显式缺省在语义上是同一件事，留着指针会让「配置整形」变成假漂移。
type Guards struct {
	// AuthEnabled 鉴权总闸：关闭时任何身份都能做任何事（授权面整个消失）。
	AuthEnabled bool
	// IsolationEnabled 会话数据隔离：决定谁能读到谁的会话。
	IsolationEnabled bool
	// RegisterDisabled 注册面关闭：决定谁能自助进入系统。
	RegisterDisabled bool

	// 额度面：都是「同一身份能做多少」的上限，改一条即改变动作集合。
	AnonDailyQuestions    int
	AnonIPDaily           int
	UserDailyQuestions    int
	UserTokenBudget       int
	RegIPDaily            int
	TeamDailySessionQuota int

	// 审批面：决定谁能批准、什么档位能跑、什么能提审。
	ApprovalSeparateApprover bool
	ApprovalDefaultMode      string
	ApprovalCuratedOnly      bool
	FastTrackEnabled         bool
	FastTrackMaxRisk         int
}
