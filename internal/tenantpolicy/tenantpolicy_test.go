package tenantpolicy

import (
	"strings"
	"testing"
)

// 契约：注册表里的每张表都能渲染出策略表达式（闭集不许拼错）。
func TestUsingExprRendersForEveryRegisteredTable(t *testing.T) {
	for _, p := range Policies() {
		expr, err := UsingExpr(p.Table, p.Shape)
		if err != nil {
			t.Fatalf("表 %s（形状 %s）渲染失败: %v", p.Table, p.Shape, err)
		}
		if expr == "" {
			t.Fatalf("表 %s 渲染出空表达式", p.Table)
		}
	}
}

// 契约：注册表无重复表名（重复 ⇒ 后者覆盖前者 ⇒ 静默丢保护）。
func TestRegistryHasNoDuplicateTables(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Policies() {
		if seen[p.Table] {
			t.Fatalf("注册表重复登记表 %s", p.Table)
		}
		seen[p.Table] = true
	}
}

// 契约：**闭集**——未定义形状必须报错（防止手写 SQL 拼出更宽松的策略）。
func TestUsingExprRejectsUnknownShape(t *testing.T) {
	if _, err := UsingExpr("bq_session", Shape(0)); err == nil {
		t.Fatal("未定义形状必须报错（闭集被破坏）")
	}
	if _, err := UsingExpr("bq_session", Shape(999)); err == nil {
		t.Fatal("未定义形状必须报错（闭集被破坏）")
	}
}

// 契约（**本包存在的理由**）：bq_session 的读面策略**不得**出现「team_id = ”」分支。
//
// 个人会话的 team_id 恒为空 ⇒ 写上该分支 = 全体用户的个人会话互相可见。
// 这条契约把「均匀策略是灾难性的」这个盘点结论钉成可执行断言——
// 将来有人"顺手"把 session 也套上全局分支，门禁立刻红。
func TestSessionShapeNeverExposesEmptyTeamRows(t *testing.T) {
	expr, err := UsingExpr("bq_session", ShapeSession)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if strings.Contains(expr, "team_id = ''") {
		t.Fatalf("bq_session 策略出现 team_id = '' 分支——个人私有面会被全局化：%s", expr)
	}
	// 空串字面量只允许出现在 **NULLIF 归一**里（那是"无上下文"归一，不是空团队分支）；
	// 归一之外再出现空串 ⇒ 某处把「空团队」当成了可见条件。
	stripped := expr
	for _, guc := range []string{GUCTeam, GUCUser, GUCAdmin, GUCShareToken} {
		stripped = strings.ReplaceAll(stripped,
			"NULLIF(current_setting('"+guc+"', true), '')", "GUC")
	}
	if strings.Contains(stripped, "''") {
		t.Fatalf("bq_session 策略在归一之外出现空串字面量——个人私有面会被全局化：%s", stripped)
	}
	// 必须含「本人恒可见」（否则本人也读不到自己的会话）。
	if !strings.Contains(expr, "creator =") {
		t.Fatalf("bq_session 策略缺 creator 分支（本人恒可见）：%s", expr)
	}
}

// 契约：bq_memory_atom 的团队维度来自**会话**（sess.TeamID），不是查看者所属团队。
//
// 记忆召回的应用层过滤是 `team_id IN (”, sess.TeamID)`——若 RLS 按「用户所属团队」
// 判定，跨队召回就挡不住（team_id 非空但不属于查看者的团队）。
func TestMemoryShapeUsesSessionTeamNotMembership(t *testing.T) {
	expr, err := UsingExpr("bq_memory_atom", ShapeSessionTeam)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(expr, GUCTeam) {
		t.Fatalf("bq_memory_atom 策略未用会话团队 GUC(%s)：%s", GUCTeam, expr)
	}
	if strings.Contains(expr, "bq_team_member") {
		t.Fatalf("bq_memory_atom 策略用了成员关系——记忆面的团队维度来自会话：%s", expr)
	}
}

// 契约：bq_credential 的可见性主判据是 **scope 三档**，不是 team_id。
func TestCredentialShapeBranchesOnScope(t *testing.T) {
	expr, err := UsingExpr("bq_credential", ShapeCredentialScope)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	for _, want := range []string{"scope = 'global'", "scope = 'team'", "scope = 'user'"} {
		if !strings.Contains(expr, want) {
			t.Fatalf("bq_credential 策略缺分支 %q：%s", want, expr)
		}
	}
}

// 契约：成员关系子查询走 bq_team_member（应用层 mine[teamID] 的同一张表）。
func TestMemberExistsUsesTeamMemberTable(t *testing.T) {
	expr, err := UsingExpr("bq_chain_template", ShapeMemberOrGlobal)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(expr, "bq_team_member") {
		t.Fatalf("成员关系子查询未走 bq_team_member：%s", expr)
	}
	if !strings.Contains(expr, "m.team_slug = bq_chain_template.team_id") {
		t.Fatalf("成员关系子查询未按本表 team_id 限定：%s", expr)
	}
}

// 契约：外层列一律用表名限定（策略里的 EXISTS 子查询也有 team_id，
// 不限定会按名字解析先绑内层表 ⇒ 取错列）。
func TestOuterColumnsAreTableQualified(t *testing.T) {
	for _, p := range Policies() {
		expr, err := UsingExpr(p.Table, p.Shape)
		if err != nil {
			t.Fatalf("表 %s 渲染失败: %v", p.Table, err)
		}
		if p.Shape == ShapeSessionTeam {
			continue // 该形状的两个 team_id 引用已限定，见专用契约
		}
		if strings.Contains(expr, ".team_id = ") && !strings.Contains(expr, p.Table+".team_id") {
			t.Fatalf("表 %s 的 team_id 引用未限定：%s", p.Table, expr)
		}
	}
}

// 契约：标识符引号防注入（表名来自登记常量，仍走引号转义）。
func TestQuoteIdentEscapesQuotes(t *testing.T) {
	if got := QuoteIdent("bq_session"); got != `"bq_session"` {
		t.Fatalf("引号结果不对: %s", got)
	}
	if got := QuoteIdent(`a"b`); got != `"a""b"` {
		t.Fatalf("引号转义不对: %s", got)
	}
}

// 契约：形状的可读名稳定（CLI 报告与门禁报错靠它定位；改名会打断历史排查）。
func TestShapeStringIsStable(t *testing.T) {
	want := map[Shape]string{
		ShapeMemberOrGlobal:  "member-or-global",
		ShapeSessionTeam:     "session-team",
		ShapeCredentialScope: "credential-scope",
	}
	for s, name := range want {
		if got := s.String(); got != name {
			t.Fatalf("形状 %d 的可读名=%q，期望 %q", int(s), got, name)
		}
	}
	if got := Shape(0).String(); got != "unknown(0)" {
		t.Fatalf("未定义形状的可读名=%q", got)
	}
}

// 契约：注册表的副本语义——调用方改副本不得影响注册表（否则一次误改就改掉了全仓策略）。
func TestPoliciesReturnsCopy(t *testing.T) {
	ps := Policies()
	if len(ps) == 0 {
		t.Fatal("注册表为空")
	}
	ps[0].Table = "mutated"
	ps[0].Shape = Shape(999)
	if again := Policies(); again[0].Table == "mutated" {
		t.Fatal("Policies() 返回的不是副本——调用方改副本会改掉注册表")
	}
}

// 契约：表清单与策略名派生（repo 层靠它们装策略；名字漂移 = 装到别的策略上）。
func TestTablesAndPolicyNames(t *testing.T) {
	tables := Tables()
	if len(tables) != len(Policies()) {
		t.Fatalf("表清单长度 %d ≠ 策略条数 %d", len(tables), len(Policies()))
	}
	for _, tbl := range tables {
		if tbl == "" {
			t.Fatal("表清单含空表名")
		}
		if PolicyName(tbl) == PolicyNameInsert(tbl) ||
			PolicyName(tbl) == PolicyNameUpdate(tbl) ||
			PolicyName(tbl) == PolicyNameDelete(tbl) {
			t.Fatalf("表 %s 的策略名冲突（读面与写面策略必须异名）", tbl)
		}
	}
	if PolicyName("bq_session") != "bq_session_tenant_isolation" {
		t.Fatalf("读面策略名不对: %s", PolicyName("bq_session"))
	}
	if PolicyNameInsert("bq_session") != "bq_session_tenant_insert_open" {
		t.Fatalf("INSERT 策略名不对: %s", PolicyNameInsert("bq_session"))
	}
	if PolicyNameUpdate("bq_session") != "bq_session_tenant_update_open" {
		t.Fatalf("UPDATE 策略名不对: %s", PolicyNameUpdate("bq_session"))
	}
	if PolicyNameDelete("bq_session") != "bq_session_tenant_delete_open" {
		t.Fatalf("DELETE 策略名不对: %s", PolicyNameDelete("bq_session"))
	}
}

// 契约：admin-only 形状只放管理员，不得泄漏给普通身份（M3-A 执行机器首住户）。
func TestAdminOnlyShapeGatesOnAdmin(t *testing.T) {
	expr, err := UsingExpr("bq_runner", ShapeAdminOnly)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(expr, sqlAdmin) || strings.Contains(expr, sqlUser) {
		t.Fatalf("admin-only 表达式应只引用 admin GUC，实得 %q", expr)
	}
}

// TestShapeString 形状可读名逐项（CLI 报告与门禁报错用）+ default 分支。
func TestShapeString(t *testing.T) {
	cases := map[Shape]string{
		ShapeMemberOrGlobal:  "member-or-global",
		ShapeSession:         "session",
		ShapeSessionTeam:     "session-team",
		ShapeCredentialScope: "credential-scope",
		ShapeOwnerOrTeam:     "owner-or-team",
		ShapeAdminOnly:       "admin-only",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Fatalf("Shape(%d).String=%q want %q", s, got, want)
		}
	}
	if got := Shape(99).String(); got == "" || got == "member-or-global" {
		t.Fatalf("词表外形状应走 default 分支: %q", got)
	}
}
