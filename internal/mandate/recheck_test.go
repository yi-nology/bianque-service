// 授权快照重校验核（批次五百二十六，方案 §3.3）。
//
// 判据面全部是「不报错但结论错」的类型：该拦没拦（规则收紧后照样续跑）、
// 不该拦拦了（改别的面就全量失效，重校验随即被关掉）、坏数据静默放行。
package mandate

import (
	"encoding/json"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
)

func surface(roleWords ...string) policyver.Surface {
	return policyver.Surface{Roles: map[string][]auth.Permission{"scheduler": toPerms(roleWords)}}
}

func toPerms(in []string) []auth.Permission {
	out := make([]auth.Permission, 0, len(in))
	for _, w := range in {
		out = append(out, auth.Permission(w))
	}
	return out
}

// admissionCfg 只动准入面（用于「变的是别的面」那条用例）。
func admissionCfg(c admission.Config) admission.Config {
	c.ListedUnaddressed = admission.DispositionIgnore
	return c
}

func granted(m *model.Mandate, s policyver.Surface) *model.Mandate {
	m.PolicyVersion = s.Version().String()
	m.FacetsJSON = FacetJSON(s)
	return m
}

// TestNoMandateIsAbsentNotBlocked 没有快照不得拦（存量会话/非接单入口）——但必须显形。
func TestNoMandateIsAbsentNotBlocked(t *testing.T) {
	dec := Recheck(nil, surface("read"))
	if !dec.Allow || dec.Outcome != OutcomeAbsent {
		t.Fatalf("缺快照应放行且显形 absent，got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
}

// TestRevokedAlwaysDenies 吊销是既成事实，与策略版本无关。
func TestRevokedAlwaysDenies(t *testing.T) {
	now := time.Now()
	m := granted(&model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "explicit"},
		surface("read"))
	dec := Recheck(m, surface("read"))
	if !dec.Allow {
		t.Fatalf("未吊销且同版应放行，got %q", dec.Outcome)
	}
	m.RevokedAt, m.RevokeReason = &now, model.MandateRevokeHuman
	dec = Recheck(m, surface("read"))
	if dec.Allow || dec.Outcome != OutcomeRevoked {
		t.Fatalf("已吊销必须拒，got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
}

// TestAdmissionIgnoreStrengthIsVisibleNotBlocked observe 档接下的单：显形但不拦。
// （在这一点拦下来等于把 observe 变成事实上的 enforce，observe 就没有存在理由了。）
func TestAdmissionIgnoreStrengthIsVisibleNotBlocked(t *testing.T) {
	m := granted(&model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "ignore"},
		surface("read"))
	dec := Recheck(m, surface("read", "write")) // 策略面已经变了
	if !dec.Allow || dec.Outcome != OutcomeAdmissionIgnore {
		t.Fatalf("observe 档的单应放行且显形，got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
}

// TestSameVersionShortCircuits 总版本相同时**不得解析面指纹**：
// 短路是有意的（省一次解析），故用坏 JSON 证明它真的短路了——否则这段是死代码。
func TestSameVersionShortCircuits(t *testing.T) {
	s := surface("read")
	m := &model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "explicit",
		PolicyVersion: s.Version().String(), FacetsJSON: "{坏的不合法"}
	if dec := Recheck(m, s); !dec.Allow || dec.Outcome != OutcomeOK {
		t.Fatalf("同版必须短路放行（不解析面指纹），got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
}

// TestOnlyAffectedFacetRevokes 只吊销受影响的：授权依赖 roles，变的是 admission ⇒ 仍成立。
func TestOnlyAffectedFacetRevokes(t *testing.T) {
	grantedSurface := surface("read")
	m := &model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "explicit",
		PolicyVersion: grantedSurface.Version().String(),
		// 只登记 roles 这一面 ⇒ 本授权不依赖准入矩阵
		FacetsJSON: mustJSON(t, map[string]string{"roles": grantedSurface.FacetVersions()[policyver.FacetRoles].String()}),
	}
	today := grantedSurface
	today.Admission = admissionCfg(today.Admission) // 只动准入面
	if today.Version() == grantedSurface.Version() {
		t.Fatal("用例前提不成立：改准入面后总版本没变")
	}
	dec := Recheck(m, today)
	if !dec.Allow {
		t.Fatalf("变的不是本授权依赖的面，不该吊销，got %q %v", dec.Outcome, dec.Changed)
	}
}

// TestAffectedFacetRevokes 依赖的面变了 ⇒ 拒，且能说出变的是哪块。
func TestAffectedFacetRevokes(t *testing.T) {
	grantedSurface := surface("read")
	m := granted(&model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "explicit"}, grantedSurface)
	today := surface("read", "write")
	dec := Recheck(m, today)
	if dec.Allow || dec.Outcome != OutcomePolicyChanged {
		t.Fatalf("依赖面变了必须拒，got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
	if len(dec.Changed) != 1 || dec.Changed[0] != policyver.FacetRoles {
		t.Fatalf("影响面应恰为 roles，got %v", dec.Changed)
	}
}

// TestCorruptFacetsFailsClosed 坏快照不猜：宁可拒唤醒（并显形），也不静默放行。
func TestCorruptFacetsFailsClosed(t *testing.T) {
	grantedSurface := surface("read")
	m := &model.Mandate{SubjectKind: "session", SubjectID: "s1", Strength: "explicit",
		PolicyVersion: "aaaaaaaaaaaa", FacetsJSON: "{坏的不合法"}
	dec := Recheck(m, grantedSurface)
	if dec.Allow || dec.Outcome != OutcomeCorrupt {
		t.Fatalf("坏快照必须 fail-closed，got allow=%v outcome=%q", dec.Allow, dec.Outcome)
	}
}

// TestFacetJSONMatchesSurface FacetJSON 与 Surface.FacetVersions 必须逐字一致
// （两处各写一份序列化就是两个事实源）。
func TestFacetJSONMatchesSurface(t *testing.T) {
	s := surface("read", "write")
	var got map[string]string
	if err := json.Unmarshal([]byte(FacetJSON(s)), &got); err != nil {
		t.Fatalf("FacetJSON 不可解析: %v", err)
	}
	want := s.FacetVersions()
	if len(got) != len(want) {
		t.Fatalf("面数不一致：got %d want %d", len(got), len(want))
	}
	for f, v := range want {
		if got[string(f)] != v.String() {
			t.Fatalf("面 %s 指纹不一致：got %q want %q", f, got[string(f)], v)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	return string(b)
}
