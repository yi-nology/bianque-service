// 分面指纹（批次五百二十六，方案 §3.3 判据 1 的前提）。
//
// 判据面两条，互为反向：**改哪块只有哪块变**（否则重校验会全量失效）与
// **与 Diff 同向**（两处各写一份归一 = 两个事实源，Diff 说变了而指纹说没变时没人知道信谁）。
package policyver

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

func base(roles map[string][]auth.Permission) Surface {
	return Surface{
		Roles:     roles,
		Admission: admission.Config{},
		Guards:    Guards{AuthEnabled: true, IsolationEnabled: true},
	}
}

// TestFacetVersionsCoversEveryFacet 四块必须都给指纹（漏一块 ⇒ 该块的变更永远判不出）。
func TestFacetVersionsCoversEveryFacet(t *testing.T) {
	vs := base(map[string][]auth.Permission{"scheduler": {"session:read"}}).FacetVersions()
	if len(vs) != len(Facets()) {
		t.Fatalf("面数不一致：got %d want %d", len(vs), len(Facets()))
	}
	for _, f := range Facets() {
		if vs[f].IsZero() {
			t.Fatalf("面 %s 指纹为空", f)
		}
	}
}

// TestFacetVersionsOnlyChangesAffected 改一块 ⇒ 只有该块指纹变，且 Diff 只报该块。
func TestFacetVersionsOnlyChangesAffected(t *testing.T) {
	before := base(map[string][]auth.Permission{"scheduler": {"session:read"}})
	cases := []struct {
		name  string
		mut   func(*Surface)
		facet Facet
	}{
		{"roles", func(s *Surface) { s.Roles = map[string][]auth.Permission{"scheduler": {"session:write"}} }, FacetRoles},
		{"admission", func(s *Surface) { s.Admission = admission.Config{ListedUnaddressed: admission.DispositionIgnore} }, FacetAdmission},
		{"guards", func(s *Surface) { s.Guards = Guards{AuthEnabled: false, IsolationEnabled: true} }, FacetGuards},
	}
	for _, c := range cases {
		after := before
		c.mut(&after)
		if after.Version() == before.Version() {
			t.Fatalf("%s: 用例前提不成立（改完总版本没变）", c.name)
		}
		diffs := Diff(before, after)
		if len(diffs) != 1 || diffs[0] != c.facet {
			t.Fatalf("%s: Diff 应恰报该面，got %v", c.name, diffs)
		}
		bv, av := before.FacetVersions(), after.FacetVersions()
		for _, f := range Facets() {
			changed := bv[f] != av[f]
			if changed != (f == c.facet) {
				t.Fatalf("%s: 面 %s 指纹变化=%v，但只有 %s 该变（与 Diff 不同向就是第二套归一）",
					c.name, f, changed, c.facet)
			}
		}
	}
}

// TestFacetVersionsOrderInsensitive 顺序/重复不是语义：与总版本同一条归一纪律。
func TestFacetVersionsOrderInsensitive(t *testing.T) {
	a := base(map[string][]auth.Permission{"scheduler": {"b", "a"}})
	b := base(map[string][]auth.Permission{"scheduler": {"a", "b", "b"}})
	va, vb := a.FacetVersions(), b.FacetVersions()
	for _, f := range Facets() {
		if va[f] != vb[f] {
			t.Fatalf("面 %s：排序/去重后应同指纹，got %q vs %q", f, va[f], vb[f])
		}
	}
	if a.Version() != b.Version() {
		t.Fatal("总版本也应一致（同一条归一）")
	}
}
