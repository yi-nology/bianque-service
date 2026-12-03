package policyver_test

import (
	"bytes"
	"slices"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/tenantpolicy"
)

// T1 同语义同版本：能力词顺序、重复词、租户策略登记顺序都不改变版本。
//
// 判据面：Version() 读的是 canonical()。变异「不做 slices.Sort」「不做 Compact」
// 「不排序 Tenancy」各自会让本用例红——这正是「版本抖动的写法面来源」。
func TestEquivalentShapesShareVersion(t *testing.T) {
	base := policyver.Surface{
		Roles: map[string][]auth.Permission{
			"admin": {auth.PermPlatformRead, auth.PermAuditRead},
			"user":  {auth.PermSessionWrite},
		},
		Tenancy: []tenantpolicy.Policy{
			{Table: "bq_session", Shape: tenantpolicy.ShapeSession},
			{Table: "bq_credential", Shape: tenantpolicy.ShapeCredentialScope},
		},
	}
	reordered := policyver.Surface{
		Roles: map[string][]auth.Permission{
			// 顺序倒过来 + 重复一遍 audit.read
			"admin": {auth.PermAuditRead, auth.PermPlatformRead, auth.PermAuditRead},
			"user":  {auth.PermSessionWrite},
		},
		// 登记顺序倒过来（策略集是集合，顺序不是语义）
		Tenancy: []tenantpolicy.Policy{
			{Table: "bq_credential", Shape: tenantpolicy.ShapeCredentialScope},
			{Table: "bq_session", Shape: tenantpolicy.ShapeSession},
		},
	}
	if got, want := reordered.Version(), base.Version(); got != want {
		t.Fatalf("等价形状版本应相同（顺序/重复不是语义）: got %s want %s", got, want)
	}
}

// T2 准入三格「未配置」与「显式写缺省」必须同版（方案 §9 红线的最小形态）。
//
// 变异「canonical 不走 admission.Effective」⇒ 本用例红。
func TestAdmissionZeroEqualsExplicitDefault(t *testing.T) {
	zero := policyver.Surface{}
	explicit := policyver.Surface{Admission: admission.Config{
		ListedUnaddressed:   admission.DefaultListedUnaddressed,
		UnlistedAddressed:   admission.DefaultUnlistedAddressed,
		UnlistedUnaddressed: admission.DefaultUnlistedUnaddressed,
	}}
	if zero.Version() != explicit.Version() {
		t.Fatalf("未配置与显式缺省应同版: %s vs %s", zero.Version(), explicit.Version())
	}
	// 反向：真的偏离缺省 ⇒ 版本必须变（否则归一化把语义也抹平了）。
	deviated := policyver.Surface{Admission: admission.Config{
		ListedUnaddressed: admission.DispositionIgnore,
	}}
	if deviated.Version() == zero.Version() {
		t.Fatal("偏离缺省必须换版本——归一化只该抹平写法差异，不该抹平语义差异")
	}
}

// T3 无关配置不动版本（方案红线：只哈希授权相关面）。
//
// 变异「FromConf 里把整个 conf 序列化进哈希」⇒ 本用例红。
func TestIrrelevantConfDoesNotChangeVersion(t *testing.T) {
	base := &conf.Config{}
	want := policyver.FromConf(base).Version()

	off := false
	tweak := func(name string, mutate func(*conf.Config)) {
		t.Helper()
		c := &conf.Config{}
		mutate(c)
		if got := policyver.FromConf(c).Version(); got != want {
			t.Errorf("%s 不属于授权面，改它不该换版本: got %s want %s", name, got, want)
		}
	}
	tweak("otel.enable", func(c *conf.Config) { c.OTel.Enable = true })
	tweak("events.retention_days", func(c *conf.Config) { c.Events.RetentionDays = 7 })
	tweak("generalist.iterative_explore", func(c *conf.Config) { c.Generalist.IterativeExplore = true })
	tweak("patrol.analyzer_first", func(c *conf.Config) { c.Patrol.AnalyzerFirst = true })
	tweak("identity_guard.enable", func(c *conf.Config) { c.IdentityGuard.Enable = &off })
	tweak("auth.password_policy.min_length", func(c *conf.Config) { c.Auth.PasswordPolicy.MinLength = 12 })
	tweak("auth.force_password_change", func(c *conf.Config) { c.Auth.ForcePasswordChange = true })
	tweak("server.port", func(c *conf.Config) { c.Server.Port = 9999 })
}

// T4 每一个授权项变化都必须换版本——逐项钉住，少一项就等于「那一项改了没人知道」。
//
// 变异「Guards 某项不参与哈希」（改成常量/漏赋值）⇒ 对应用例红。
func TestEveryAuthorizationSwitchChangesVersion(t *testing.T) {
	want := policyver.FromConf(&conf.Config{}).Version()
	on := true
	off := false
	nine, thirtyOne, six := 9, 31, 6

	cases := []struct {
		name   string
		mutate func(*conf.Config)
	}{
		{"auth.enabled", func(c *conf.Config) { c.Auth.Enabled = &off }},
		{"auth.isolation", func(c *conf.Config) { c.Auth.Isolation = &off }},
		{"auth.register_disabled", func(c *conf.Config) { c.Auth.RegisterDisabled = true }},
		{"auth.anon_quota.daily_questions", func(c *conf.Config) { c.Auth.AnonQuota.DailyQuestions = &nine }},
		{"auth.anon_quota.ip_daily", func(c *conf.Config) { c.Auth.AnonQuota.IPDaily = &thirtyOne }},
		{"auth.user_quota.daily", func(c *conf.Config) { c.Auth.UserQuota.Daily = &nine }},
		{"auth.user_token_budget", func(c *conf.Config) { c.Auth.UserTokenBudget = 1 }},
		{"auth.reg_ip_daily", func(c *conf.Config) { c.Auth.RegIPDaily = &six }},
		{"teams.daily_session_quota", func(c *conf.Config) { c.Teams.DailySessionQuota = 1 }},
		{"approval.require_separate_approver", func(c *conf.Config) { c.Approval.RequireSeparateApprover = true }},
		{"approval.default_mode", func(c *conf.Config) { c.Approval.DefaultMode = "auto" }},
		{"approval.curated_only", func(c *conf.Config) { c.Approval.CuratedOnly = true }},
		{"approval.fast_track.enabled", func(c *conf.Config) { c.Approval.FastTrack.Enabled = on }},
		{"approval.fast_track.max_risk", func(c *conf.Config) { c.Approval.FastTrack.MaxRisk = 2 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &conf.Config{}
			tc.mutate(c)
			if got := policyver.FromConf(c).Version(); got == want {
				t.Fatalf("%s 改变授权面却没换版本（%s）——这一项没有被哈希", tc.name, got)
			}
		})
	}

	// 另外三块（角色/准入/租户）直接构造 Surface 钉住。
	base := policyver.Surface{}
	t.Run("roles", func(t *testing.T) {
		s := policyver.Surface{Roles: map[string][]auth.Permission{"viewer": {auth.PermPlatformRead}}}
		if s.Version() == base.Version() {
			t.Fatal("角色能力矩阵变化必须换版本")
		}
	})
	t.Run("admission", func(t *testing.T) {
		s := policyver.Surface{Admission: admission.Config{UnlistedAddressed: admission.DispositionInferred}}
		if s.Version() == base.Version() {
			t.Fatal("准入格变化必须换版本")
		}
	})
	t.Run("tenancy", func(t *testing.T) {
		s := policyver.Surface{Tenancy: []tenantpolicy.Policy{{Table: "bq_session", Shape: tenantpolicy.ShapeMemberOrGlobal}}}
		if s.Version() == base.Version() {
			t.Fatal("租户策略变化必须换版本")
		}
	})
}

// T5 Diff 必须指名变了哪一块（「只影响受影响的」的前提）。
func TestDiffNamesChangedFacets(t *testing.T) {
	base := policyver.Surface{Roles: map[string][]auth.Permission{"user": {auth.PermSessionWrite}}}
	if got := policyver.Diff(base, base); len(got) != 0 {
		t.Fatalf("同版不应有差异面: %v", got)
	}

	guardsChanged := base
	guardsChanged.Guards.AuthEnabled = true
	if got := policyver.Diff(base, guardsChanged); !slices.Equal(got, []policyver.Facet{policyver.FacetGuards}) {
		t.Fatalf("应只报 guards: %v", got)
	}

	multi := guardsChanged
	multi.Tenancy = []tenantpolicy.Policy{{Table: "bq_session", Shape: tenantpolicy.ShapeSession}}
	if got := policyver.Diff(base, multi); !slices.Equal(got, []policyver.Facet{policyver.FacetTenancy, policyver.FacetGuards}) {
		t.Fatalf("应按 Facets 固定顺序报 tenancy+guards: %v", got)
	}
}

// T6 运行时快照：未装配为空版本（不是某一版策略），Set 后可读且版本自洽。
func TestRuntimeSnapshot(t *testing.T) {
	policyver.Reset()
	t.Cleanup(policyver.Reset)

	if v := policyver.Current().Version; !v.IsZero() {
		t.Fatalf("未装配应为空版本，got %q", v)
	}

	s := policyver.Surface{Roles: map[string][]auth.Permission{"admin": {auth.PermAdminManage}}}
	got := policyver.Set(s)
	if got != s.Version() {
		t.Fatalf("Set 返回版本应与 Surface 自算一致: %s vs %s", got, s.Version())
	}
	snap := policyver.Current()
	if snap.Version != got {
		t.Fatalf("Current 版本不符: %s vs %s", snap.Version, got)
	}
	if !slices.Equal(snap.Surface.Roles["admin"], s.Roles["admin"]) {
		t.Fatal("快照应带回产生它的策略面（诊断面要展示四块摘要）")
	}
}

// T7 规范形确定性：两次逐字节相同，且带 schema（结构变更必须升 schema）。
func TestCanonicalDeterministic(t *testing.T) {
	s := policyver.FromConf(&conf.Config{})
	a := s.Canonical()
	b := s.Canonical()
	if !bytes.Equal(a, b) {
		t.Fatal("规范形必须逐字节确定（map 序不得泄进来）")
	}
	if !bytes.Contains(a, []byte(policyver.Schema)) {
		t.Fatalf("规范形必须带 schema %q", policyver.Schema)
	}
}
