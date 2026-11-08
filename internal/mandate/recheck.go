// Package mandate 授权快照的重校验核（批次五百二十六，方案 §3.3）。
//
// 本包只做**判定**：给一条快照 + 今天的策略面，回答「这个授权今天还成立吗」。
// 零 I/O、零状态；落库与事件由调用方（repo / service）负责——判定与副作用分开，
// 才能在用例里把每条规则单独钉住。
//
// 三条设计取舍（都与「不要伪造授权」有关）：
//
//	没有快照 ⇒ 不拦但**显形**（Reason=absent）。存量会话与非接单入口没有快照，
//	凭「没有快照」拒唤醒会把大量正常会话一起废掉；而拒绝把它们拦下来也不是保守，
//	是把新机制当成既有行为的开关。故放行 + 让调用方落一条事件记账。
//
//	strength=ignore ⇒ 不拦但**显形**（Reason=admission_was_ignore）。这只可能来自
//	observe 档（enforce 档这种入站根本不会被接单），而 observe 的定义就是「判定但
//	不改行为」——在这里拦下来等于把 observe 变成事实上的 enforce。
//
//	授权面变了 ⇒ **只吊销受影响的**（按快照登记的面比）。这里的方向是保守的
//	（受影响的不放行），不是宽松的。
package mandate

import (
	"encoding/json"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
)

// Outcome 重校验结论（枚举而非文案：消费方按码分桶）。
type Outcome string

const (
	// OutcomeOK 授权仍成立。
	OutcomeOK Outcome = "ok"
	// OutcomeAbsent 没有快照（存量会话/非接单入口）——放行但显形。
	OutcomeAbsent Outcome = "absent"
	// OutcomeAdmissionIgnore 授权强度是 ignore（observe 档接下的单）——放行但显形。
	OutcomeAdmissionIgnore Outcome = "admission_was_ignore"
	// OutcomeRevoked 已被吊销（人或前次重校验）。
	OutcomeRevoked Outcome = "revoked"
	// OutcomePolicyChanged 授权面变了且本授权依赖该面。
	OutcomePolicyChanged Outcome = "policy_changed"
	// OutcomeCorrupt 快照不可解析——fail-closed（宁可不唤醒，也不猜）。
	OutcomeCorrupt Outcome = "corrupt_snapshot"
)

// Decision 重校验结论 + 影响面（给人看：变的是哪几块）。
type Decision struct {
	Allow   bool
	Outcome Outcome
	// Changed 变化的授权面（仅 OutcomePolicyChanged 非空），用于日志/事件。
	Changed []policyver.Facet
	// Note 一句人话（回投给用户或进事件载荷），不参与判定。
	Note string
}

// Recheck 重校验一条授权快照。
//
// 顺序即优先级：吊销是既成事实 ⇒ 强度缺陷 ⇒ 总版本相同（短路）⇒ 逐面比较。
func Recheck(m *model.Mandate, today policyver.Surface) Decision {
	if m == nil {
		return Decision{Allow: true, Outcome: OutcomeAbsent,
			Note: "该会话没有授权快照（本机制上线前创建或非接单入口），无法重校验"}
	}
	if m.IsRevoked() {
		return Decision{Allow: false, Outcome: OutcomeRevoked,
			Note: "授权已于 " + m.RevokedAt.Format("2006-01-02 15:04") + " 被吊销（" + m.RevokeReason + "）"}
	}
	if m.Strength == "ignore" {
		return Decision{Allow: true, Outcome: OutcomeAdmissionIgnore,
			Note: "该会话是在准入闸仅观测（observe）时接下的，当时判定为不接单"}
	}
	if today.Version().IsZero() {
		// 没有策略面（未装配）：没有可比的授权面，就不能伪造「变了」。
		return Decision{Allow: true, Outcome: OutcomeOK, Note: "未装配策略面，无可比对象"}
	}
	if m.PolicyVersion != "" && m.PolicyVersion == today.Version().String() {
		return Decision{Allow: true, Outcome: OutcomeOK}
	}
	// 总版本不同才会走到这里；再按**快照登记的面**逐块比。
	var want map[string]string
	if m.FacetsJSON != "" {
		if err := json.Unmarshal([]byte(m.FacetsJSON), &want); err != nil {
			return Decision{Allow: false, Outcome: OutcomeCorrupt,
				Note: "授权快照的面指纹不可解析，按不成立处理"}
		}
	}
	tv := today.FacetVersions()
	var changed []policyver.Facet
	for _, f := range policyver.Facets() {
		got, ok := want[string(f)]
		if !ok {
			// 快照没登记该面 ⇒ 本授权不依赖它 ⇒ 不因它变更而失效。
			continue
		}
		if got != tv[f].String() {
			changed = append(changed, f)
		}
	}
	if len(changed) == 0 {
		return Decision{Allow: true, Outcome: OutcomeOK,
			Note: "授权面变过，但变的不影响本授权"}
	}
	return Decision{Allow: false, Outcome: OutcomePolicyChanged, Changed: changed,
		Note: fmt.Sprintf("授权面已变更（%v），按今天的规则该授权不成立", changed)}
}

// FacetJSON 授权时点的面指纹 → 落库形式（供授权方在 Grant 时调用，单源）。
func FacetJSON(s policyver.Surface) string {
	vs := s.FacetVersions()
	out := make(map[string]string, len(vs))
	for f, v := range vs {
		out[string(f)] = v.String()
	}
	b, err := json.Marshal(out)
	if err != nil {
		// map[string]string 不会序列化失败；真失败说明类型被改坏。
		panic("mandate: facet json: " + err.Error())
	}
	return string(b)
}
