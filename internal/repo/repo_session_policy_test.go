package repo

// 会话诞生点的授权策略版本快照（批次五百一十八）。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
)

// TestCreateSessionStampsPolicyVersion 三条事实：
//
//  1. 装配后且未给值 ⇒ 落**当前登记版本**（不是空）；
//  2. 显式给了值 ⇒ **不覆盖**（调用方已知那一版时用得上：将来的重校验/复制路径）；
//  3. 未装配 ⇒ 落空串（诚实：没有策略面登记过），而不是伪造一个版本。
func TestCreateSessionStampsPolicyVersion(t *testing.T) {
	policyver.Reset()
	t.Cleanup(policyver.Reset)

	db, ctx := repoFixture(t)

	if err := CreateSession(ctx, db, &model.Session{SessionID: "s-nopolicy"}); err != nil {
		t.Fatal(err)
	}
	got, err := GetSession(ctx, db, "s-nopolicy")
	if err != nil {
		t.Fatal(err)
	}
	if got.PolicyVersion != "" {
		t.Fatalf("未装配应落空串（伪造版本会让「两机同版」的对比假绿）, got %q", got.PolicyVersion)
	}

	cur := policyver.Set(policyver.Surface{Roles: map[string][]auth.Permission{
		"admin": {auth.PermAdminManage},
	}})
	if err := CreateSession(ctx, db, &model.Session{SessionID: "s-stamped"}); err != nil {
		t.Fatal(err)
	}
	if got, err = GetSession(ctx, db, "s-stamped"); err != nil {
		t.Fatal(err)
	}
	if got.PolicyVersion != cur.String() {
		t.Fatalf("诞生点应落当前版本 %s, got %q", cur, got.PolicyVersion)
	}

	if err := CreateSession(ctx, db, &model.Session{SessionID: "s-explicit", PolicyVersion: "given0000001"}); err != nil {
		t.Fatal(err)
	}
	if got, err = GetSession(ctx, db, "s-explicit"); err != nil {
		t.Fatal(err)
	}
	if got.PolicyVersion != "given0000001" {
		t.Fatalf("显式版本不得被覆盖, got %q", got.PolicyVersion)
	}
}
