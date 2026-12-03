// 诊断包授权快照段（批次五百二十六，方案 §3.3）：快照数 / 已吊销 / **受影响**数。
//
// 核心判据是最后一条：**「版本落后」不能当「受影响」卖**。落后是候选集；是否失效要按
// 快照登记的面逐条重校验。把两者混为一谈，这个数字就会在「改了角色矩阵」时虚高——
// 而虚高的告警等于没有告警。
package hostdiag

import (
	"context"
	"encoding/json"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// mandateFixture 装配一版策略面并返回它（用例改面后重新 Set 即可模拟策略演进）。
func mandateFixture(t *testing.T, words ...string) policyver.Surface {
	t.Helper()
	perms := make([]auth.Permission, 0, len(words))
	for _, w := range words {
		perms = append(perms, auth.Permission(w))
	}
	s := policyver.Surface{
		Roles:     map[string][]auth.Permission{"scheduler": perms},
		Guards:    policyver.Guards{AuthEnabled: true, IsolationEnabled: true},
		Admission: admission.Config{},
	}
	policyver.Set(s)
	t.Cleanup(policyver.Reset)
	return s
}

func facetsOnly(t *testing.T, s policyver.Surface, fs ...policyver.Facet) string {
	t.Helper()
	vs := s.FacetVersions()
	out := map[string]string{}
	for _, f := range fs {
		out[string(f)] = vs[f].String()
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	return string(b)
}

// TestMandateSectionCountsAffectedNotStale 落后但不受影响 ⇒ affected 必须为 0。
func TestMandateSectionCountsAffectedNotStale(t *testing.T) {
	granted := mandateFixture(t, "session:read")
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Mandate{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// 只依赖准入面 ⇒ 角色矩阵变更不影响它。
	if err := repo.GrantMandate(ctx, db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s-ok", Strength: "explicit",
		PolicyVersion: granted.Version().String(),
		FacetsJSON:    facetsOnly(t, granted, policyver.FacetAdmission),
	}); err != nil {
		t.Fatal(err)
	}
	// 依赖角色面 ⇒ 角色矩阵一变就不成立。
	if err := repo.GrantMandate(ctx, db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s-bad", Strength: "explicit",
		PolicyVersion: granted.Version().String(),
		FacetsJSON:    facetsOnly(t, granted, policyver.FacetRoles),
	}); err != nil {
		t.Fatal(err)
	}
	// 演进：只改角色矩阵。
	next := granted
	next.Roles = map[string][]auth.Permission{"scheduler": {"session:read", "session:write"}}
	policyver.Set(next)

	sec := NewDiagSvc(db, "v").mandateSection(ctx)
	total, _ := sec["total"].(int64)
	cand, _ := sec["stale_candidates"].(int64)
	affected, _ := sec["affected"].(int)
	if total != 2 || cand != 2 {
		t.Fatalf("total/candidates 应为 2/2，got %v/%v", total, cand)
	}
	if affected != 1 {
		t.Fatalf("affected 必须只数真正受影响的（1），got %v —— 把落后当受影响就是假告警", affected)
	}
	if v, _ := sec["policy_version"].(string); v != next.Version().String() {
		t.Fatalf("policy_version 应为当前版本，got %q", v)
	}
}

// TestMandateSectionUnassignedDoesNotFakeStale 未装配策略面：不伪造落后/受影响。
func TestMandateSectionUnassignedDoesNotFakeStale(t *testing.T) {
	policyver.Reset()
	t.Cleanup(policyver.Reset)
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Mandate{}); err != nil {
		t.Fatal(err)
	}
	if err := repo.GrantMandate(context.Background(), db, &model.Mandate{
		SubjectKind: "session", SubjectID: "s1", Strength: "explicit",
		PolicyVersion: "aaaa11112222", FacetsJSON: `{"admission":"bb"}`,
	}); err != nil {
		t.Fatal(err)
	}
	sec := NewDiagSvc(db, "v").mandateSection(context.Background())
	if assigned, _ := sec["assigned"].(bool); assigned {
		t.Fatal("未装配时 assigned 必须为 false")
	}
	if cand, _ := sec["stale_candidates"].(int64); cand != 0 {
		t.Fatalf("未装配时不得把「没有可比的版本」算成落后，got %v", cand)
	}
	if affected, _ := sec["affected"].(int); affected != 0 {
		t.Fatalf("未装配时 affected 应为 0，got %v", affected)
	}
}
