// team_visibility_test.go — 团队可见性谓词单测（本仓 P0 租户隔离面）：
// 读面行过滤（TeamRowVisible/TeamRowsVisible）、写面归属判定
// （EntryTeamWriteAllowed/EntryTeamClaimable）、本队 slug 集（MineTeamsOf）。
// 全部钉「谁看得见谁」的行为判定，不钉实现细节。
package identity

import (
	"context"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestTeamRowVisible 读面单行谓词：全局行（空 team）恒可见；挂团行仅本队成员可见。
func TestTeamRowVisible(t *testing.T) {
	mine := map[string]bool{"alpha": true}
	if !TeamRowVisible("", mine) {
		t.Fatal("全局行（空 team）应恒可见")
	}
	if !TeamRowVisible("", nil) {
		t.Fatal("全局行在无本队集合时也应恒可见")
	}
	if !TeamRowVisible("alpha", mine) {
		t.Fatal("本队行应可见")
	}
	if TeamRowVisible("beta", mine) {
		t.Fatal("他队行应不可见")
	}
	if TeamRowVisible("alpha", map[string]bool{}) {
		t.Fatal("本队集合为空时挂团行应不可见")
	}
	if TeamRowVisible("alpha", nil) {
		t.Fatal("本队集合为 nil 时挂团行应不可见")
	}
}

// TestTeamRowsVisible 读面切片谓词：逐行套用单行谓词，全局行保留、他队行剔除。
func TestTeamRowsVisible(t *testing.T) {
	type row struct {
		id   string
		team string
	}
	rows := []row{{"1", ""}, {"2", "alpha"}, {"3", "beta"}}
	out := TeamRowsVisible(rows, map[string]bool{"alpha": true}, func(r row) string { return r.team })
	if len(out) != 2 {
		t.Fatalf("应保留全局行 + 本队行, got %d", len(out))
	}
	if out[0].id != "1" || out[1].id != "2" {
		t.Fatalf("保留顺序/集合不符: %+v", out)
	}
	// 空集合 → 只剩全局行。
	out2 := TeamRowsVisible(rows, map[string]bool{}, func(r row) string { return r.team })
	if len(out2) != 1 || out2[0].id != "1" {
		t.Fatalf("空本队集合应只剩全局行: %+v", out2)
	}
	// 空输入 → 空输出（不返 nil 之外的东西）。
	if got := TeamRowsVisible([]row{}, map[string]bool{"alpha": true}, func(r row) string { return r.team }); len(got) != 0 {
		t.Fatalf("空输入应空输出: %+v", got)
	}
}

// TestEntryTeamWriteAllowed 入站平面写权限：admin 恒真；登录成员=目标行挂本队；
// 全局行（空 team）仅 admin；匿名一律拒。
func TestEntryTeamWriteAllowed(t *testing.T) {
	mine := map[string]bool{"alpha": true}
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	userV := Viewer{Identity: "bob", Role: bianqueauth.RoleUser}
	anonV := Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous}

	if !EntryTeamWriteAllowed(adminV, "beta", mine) {
		t.Fatal("admin 应恒可写（即便非本队）")
	}
	if !EntryTeamWriteAllowed(adminV, "", mine) {
		t.Fatal("admin 应恒可写全局行")
	}
	if !EntryTeamWriteAllowed(userV, "alpha", mine) {
		t.Fatal("本队成员写本队行应放行")
	}
	if EntryTeamWriteAllowed(userV, "beta", mine) {
		t.Fatal("非本队成员写他队行应拒")
	}
	if EntryTeamWriteAllowed(userV, "", mine) {
		t.Fatal("全局行仅 admin 可写")
	}
	if EntryTeamWriteAllowed(anonV, "alpha", mine) {
		t.Fatal("匿名写应拒")
	}
	if EntryTeamWriteAllowed(anonV, "", mine) {
		t.Fatal("匿名写全局行应拒")
	}
}

// TestEntryTeamClaimable 建/改时挂团队合法性：空=回全局（放行）；团队须存在；
// 非 admin 须本队。
func TestEntryTeamClaimable(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	bobV := Viewer{Identity: "bob", Role: bianqueauth.RoleUser}
	carolV := Viewer{Identity: "carol", Role: bianqueauth.RoleUser}
	mine := map[string]bool{"alpha": true}

	// 空 slug → 回全局，放行（不查库）。
	if err := EntryTeamClaimable(ctx, db, svc, bobV, "", "", mine); err != nil {
		t.Fatalf("空 slug 应放行: %v", err)
	}
	// 降级闸（2026-10-23 安全评测 P0）：非 admin 不得把 team 行降为全局
	// （此前「空=回全局仅 admin 达此分支」只写在注释里，Update 路径没保证 ⇒
	//  成员能把本队资产改成全局，全体登录用户可读）。
	if err := EntryTeamClaimable(ctx, db, svc, bobV, "alpha", "", mine); err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("成员把 team 行降为全局应 403, got %v", err)
	}
	// admin 降级放行（全局面是 admin 的特权）
	if err := EntryTeamClaimable(ctx, db, svc, adminV, "alpha", "", mine); err != nil {
		t.Fatalf("admin 降级应放行: %v", err)
	}
	// 团队不存在 → 400（不是 403——先判存在性）。
	err := EntryTeamClaimable(ctx, db, svc, bobV, "", "ghost", mine)
	if err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("不存在的团队应 400, got %v", err)
	}
	// 非本队成员 → 403（mine 集不含该队：mine 是调用方按身份算好的本队集）。
	err = EntryTeamClaimable(ctx, db, svc, carolV, "", "alpha", map[string]bool{})
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("非本队成员挂团应 403, got %v", err)
	}
	// 本队成员 → 放行。
	if err := EntryTeamClaimable(ctx, db, svc, bobV, "", "alpha", mine); err != nil {
		t.Fatalf("本队成员挂本队应放行: %v", err)
	}
	// admin 挂任意存在的队 → 放行（即便不是成员）。
	if err := EntryTeamClaimable(ctx, db, svc, adminV, "", "alpha", mine); err != nil {
		t.Fatalf("admin 挂团应放行: %v", err)
	}
	// 匿名挂团 → 403（mine 空集）。
	anonV := Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous}
	err = EntryTeamClaimable(ctx, db, svc, anonV, "", "alpha", map[string]bool{})
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("匿名挂团应 403, got %v", err)
	}
}

// TestMineTeamsOf 本队 slug 集：登录身份取成员行集合；匿名/机器路径恒空集。
func TestMineTeamsOf(t *testing.T) {
	svc, db := newTeamSvc(t)
	ctx := context.Background()
	seedTeamUsers(t, db, "alice", "bob")
	if _, err := svc.Create(ctx, "alpha", "A", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, "alpha", "bob", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	mine := MineTeamsOf(ctx, svc, Viewer{Identity: "bob", Role: bianqueauth.RoleUser})
	if !mine["alpha"] {
		t.Fatalf("登录成员应得本队集合: %v", mine)
	}
	if len(mine) != 1 {
		t.Fatalf("本队集合应恰含 1 队, got %v", mine)
	}
	// viewer 档也是登录身份（读面同权）。
	mineV := MineTeamsOf(ctx, svc, Viewer{Identity: "bob", Role: bianqueauth.RoleViewer})
	if !mineV["alpha"] {
		t.Fatalf("viewer 档应同样得本队集合: %v", mineV)
	}
	// 匿名 → 空集。
	if got := MineTeamsOf(ctx, svc, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous}); len(got) != 0 {
		t.Fatalf("匿名应得空集, got %v", got)
	}
	// 机器路径（零值 Viewer）→ 空集。
	if got := MineTeamsOf(ctx, svc, Viewer{}); len(got) != 0 {
		t.Fatalf("零值 Viewer 应得空集, got %v", got)
	}
	// nil 服务 → 空集（不 panic）。
	if got := MineTeamsOf(ctx, nil, Viewer{Identity: "bob", Role: bianqueauth.RoleUser}); len(got) != 0 {
		t.Fatalf("nil 服务应得空集, got %v", got)
	}
}
