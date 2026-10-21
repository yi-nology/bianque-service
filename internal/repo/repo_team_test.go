package repo

// 团队域数据访问的行为判定（覆盖率补齐批次）：
//
// 钉的是**判定面的语义**，不是「插删改查能跑通」：
//  1. GetTeam 无行 ⇒ 域内哨兵 ErrTeamNotFound（服务层翻 404，不是裸 gorm 错）；
//  2. DeleteTeam 连成员关系一起清（不留孤儿成员行），且不存在时返回 false；
//  3. IsTeamMember 空参数 ⇒ false（可见性闸热路径不许空串当通配）；
//  4. TeamSlugsOf / TeamSlugsOwnedBy 空用户名 ⇒ (nil, nil)（不查库）；
//  5. MemberRole 不在队 ⇒ 报错（不是空串——空串会被当「member」误读）；
//  6. TeamOwners 只取 role=owner 行；TeamSlugsOwnedBy 取「建团者」而非成员表
//     （建团即插 owner 行，但存量团队 CreatedBy 才是兜底锚点，两个口径都须成立）；
//  7. UpdateTeamCreatedBy 改建团者锚点（所有权转让的锚）。

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedTeam(t *testing.T, db *gorm.DB, slug, name, createdBy string) {
	t.Helper()
	if err := CreateTeam(t.Context(), db, &model.Team{Slug: slug, Name: name, CreatedBy: createdBy}); err != nil {
		t.Fatalf("建团队 %s 失败: %v", slug, err)
	}
}

func seedMember(t *testing.T, db *gorm.DB, slug, username, role string) {
	t.Helper()
	if err := AddTeamMemberRole(t.Context(), db, slug, username, role, "manual"); err != nil {
		t.Fatalf("加成员 %s@%s 失败: %v", username, slug, err)
	}
}

// 判据 1：无团队 ⇒ ErrTeamNotFound 哨兵（errors.Is 可判）。
func TestGetTeamNotFoundReturnsSentinel(t *testing.T) {
	db, _ := repoFixture(t)
	_, err := GetTeam(t.Context(), db, "nope")
	if err == nil {
		t.Fatal("不存在的团队应报错")
	}
	if !errors.Is(err, ErrTeamNotFound) {
		t.Fatalf("应返回域内哨兵 ErrTeamNotFound: %v", err)
	}
	seedTeam(t, db, "t1", "队伍一", "alice")
	got, err := GetTeam(t.Context(), db, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "队伍一" || got.CreatedBy != "alice" {
		t.Fatalf("团队内容应如实返回: %+v", got)
	}
}

// 判据 2：删团队连带清成员关系；不存在时返回 false。
func TestDeleteTeamCascadesMembers(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t1", "队伍一", "alice")
	seedMember(t, db, "t1", "alice", model.TeamRoleOwner)
	seedMember(t, db, "t1", "bob", model.TeamRoleMember)

	ok, err := DeleteTeam(ctx, db, "t1")
	if err != nil || !ok {
		t.Fatalf("删团队应命中: ok=%v err=%v", ok, err)
	}
	if _, err := GetTeam(ctx, db, "t1"); !errors.Is(err, ErrTeamNotFound) {
		t.Fatalf("团队应已删除: %v", err)
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.TeamMember{}).Where("team_slug = ?", "t1").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("成员关系应随团队删除（残留 %d 行）", n)
	}
	// 不存在 ⇒ false
	if ok, err := DeleteTeam(ctx, db, "ghost"); err != nil || ok {
		t.Fatalf("删不存在团队应返回 false: ok=%v err=%v", ok, err)
	}
}

// 判据 3：IsTeamMember 空参数 ⇒ false（空串不得当通配命中）。
func TestIsTeamMemberGuardsEmptyArgs(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t1", "队伍一", "alice")
	seedMember(t, db, "t1", "alice", model.TeamRoleOwner)

	if IsTeamMember(ctx, db, "t1", "alice") != true {
		t.Fatal("在队成员应判定为成员")
	}
	if IsTeamMember(ctx, db, "t1", "bob") != false {
		t.Fatal("不在队者不得判定为成员")
	}
	if IsTeamMember(ctx, db, "", "alice") != false {
		t.Fatal("空 team_slug 不得判定为成员")
	}
	if IsTeamMember(ctx, db, "t1", "") != false {
		t.Fatal("空 username 不得判定为成员")
	}
}

// 判据 4：空用户名 ⇒ (nil, nil)（不查库，不返回空切片）。
func TestTeamSlugQueriesShortCircuitOnEmptyUser(t *testing.T) {
	db, ctx := repoFixture(t)
	slugs, err := TeamSlugsOf(ctx, db, "")
	if err != nil || slugs != nil {
		t.Fatalf("空用户名应短路返回 (nil, nil): %v %v", slugs, err)
	}
	owned, err := TeamSlugsOwnedBy(ctx, db, "")
	if err != nil || owned != nil {
		t.Fatalf("空用户名应短路返回 (nil, nil): %v %v", owned, err)
	}
}

// 判据 5：MemberRole 在队返回角色；不在队 ⇒ 报错（不得回落空串）。
func TestMemberRoleInAndOutOfTeam(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t1", "队伍一", "alice")
	seedMember(t, db, "t1", "bob", model.TeamRoleAdmin)

	role, err := MemberRole(ctx, db, "t1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if role != model.TeamRoleAdmin {
		t.Fatalf("角色应如实返回: %q", role)
	}
	if _, err := MemberRole(ctx, db, "t1", "ghost"); err == nil {
		t.Fatal("不在队应报错（空串会被当 member 误读）")
	}
}

// 判据 6：TeamOwners 只取 owner 行；TeamSlugsOwnedBy 取建团者口径。
func TestTeamOwnersAndOwnedBy(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t-owned", "自建队", "alice")
	seedTeam(t, db, "t-join", "加入队", "carol")
	seedMember(t, db, "t-join", "bob", model.TeamRoleOwner)
	seedMember(t, db, "t-join", "dave", model.TeamRoleMember)

	owners, err := TeamOwners(ctx, db, "t-join")
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) != 1 || owners[0] != "bob" {
		t.Fatalf("只应取 owner 行: %v", owners)
	}
	// 自建队：建团者锚点在 Team.CreatedBy（成员表可无行）
	owned, err := TeamSlugsOwnedBy(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(owned) != 1 || owned[0] != "t-owned" {
		t.Fatalf("自建队口径应取 created_by: %v", owned)
	}
	// 成员口径：alice 未入任何成员表 ⇒ 空
	mine, err := TeamSlugsOf(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 0 {
		t.Fatalf("成员口径应为空: %v", mine)
	}
	slugs, err := TeamSlugsOf(ctx, db, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(slugs) != 1 || slugs[0] != "t-join" {
		t.Fatalf("成员口径应取所属队: %v", slugs)
	}
}

// 判据 7：角色变更与成员移除；改建团者锚点（所有权转让）。
func TestSetRoleRemoveMemberAndTransferOwnership(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t1", "队伍一", "alice")
	seedMember(t, db, "t1", "bob", model.TeamRoleMember)

	if err := SetTeamMemberRole(ctx, db, "t1", "bob", model.TeamRoleAdmin); err != nil {
		t.Fatal(err)
	}
	role, err := MemberRole(ctx, db, "t1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	if role != model.TeamRoleAdmin {
		t.Fatalf("角色应被改写: %q", role)
	}

	ok, err := RemoveTeamMember(ctx, db, "t1", "bob")
	if err != nil || !ok {
		t.Fatalf("移除成员应命中: ok=%v err=%v", ok, err)
	}
	if ok, err := RemoveTeamMember(ctx, db, "t1", "bob"); err != nil || ok {
		t.Fatalf("重复移除应返回 false: ok=%v err=%v", ok, err)
	}
	if IsTeamMember(ctx, db, "t1", "bob") {
		t.Fatal("移除后不得仍是成员")
	}

	if err := UpdateTeamCreatedBy(ctx, db, "t1", "bob"); err != nil {
		t.Fatal(err)
	}
	owned, err := TeamSlugsOwnedBy(ctx, db, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(owned) != 1 || owned[0] != "t1" {
		t.Fatalf("建团者锚点应随迁: %v", owned)
	}
}

// 判据 8：成员清单按 id 序；列成员按用户维度返回全部关系。
func TestListTeamMembersOrdering(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTeam(t, db, "t1", "队伍一", "alice")
	seedMember(t, db, "t1", "alice", model.TeamRoleOwner)
	seedMember(t, db, "t1", "bob", model.TeamRoleMember)

	members, err := ListTeamMembers(ctx, db, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(members) != 2 || members[0].Username != "alice" {
		t.Fatalf("成员清单应按 id 升序: %+v", members)
	}
	of, err := ListTeamMembersOfUser(ctx, db, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if len(of) != 1 || of[0].TeamSlug != "t1" {
		t.Fatalf("按用户列关系应只返本人所在队: %+v", of)
	}
}
