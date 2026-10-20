package tenantcheck

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fixtureRepo 造一个最小仓（internal/model + internal/service），供夹具判据测试用。
//
// 判定是**纯语法**的（go/ast），不编译 ⇒ 夹具代码不必能编译通过。
func fixtureRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, "internal/model/m.go", `package model

// Session 带团队维度的会话模型（租户类型的判据：含 TeamID 字段）。
type Session struct {
	SessionID string
	TeamID    string
}

// Plain 不带团队维度，不是租户类型。
type Plain struct {
	ID string
}
`)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Leaky 漏拼：返回租户数据却无任何隔离判定证据。
func Leaky(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	return repo.ListSessions(ctx)
}
`)
	return root
}

// writeStubSurfaces 造出全部登记共享判定面的桩（让判据 3 在夹具里默认干净）。
func writeStubSurfaces(t *testing.T, root string) {
	t.Helper()
	byDir := map[string][]string{}
	for _, s := range sharedSurfaces {
		byDir[s.Dir] = append(byDir[s.Dir], s.Name)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		var b strings.Builder
		b.WriteString("package " + path.Base(dir) + "\n\n")
		for _, n := range byDir[dir] {
			b.WriteString("func " + n + "() {}\n")
		}
		writeFixture(t, root, dir+"/stub.go", b.String())
	}
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rulesOf 取报告里的规则号集合。
func rulesOf(rep Report) []string {
	out := make([]string, 0, len(rep.Violations))
	for _, v := range rep.Violations {
		out = append(out, v.Rule)
	}
	return out
}

func hasRule(rep Report, rule string) bool {
	for _, r := range rulesOf(rep) {
		if r == rule {
			return true
		}
	}
	return false
}

// TestCheckFlagsMissingEvidence 漏拼即红：租户读面既无共享判定面、也无 team_id
// 过滤、也无显式声明 ⇒ 报 RuleSurfaceMissing。
func TestCheckFlagsMissingEvidence(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("漏拼的租户读面应报 %s，实际 %v", RuleSurfaceMissing, rulesOf(rep))
	}
}

// TestCheckAcceptsSharedSurface 走共享判定面 ⇒ 放行。
func TestCheckAcceptsSharedSurface(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func Leaky(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	rows, err := repo.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	return identity.TeamRowsVisible(rows), nil
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("走共享判定面的读面应放行，实际 %v", rulesOf(rep))
	}
}

// TestCheckAcceptsTeamIDFilter 查询条件含 team_id ⇒ 放行。
func TestCheckAcceptsTeamIDFilter(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func Leaky(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	rows, err := repo.ListSessions(ctx, db.Where("team_id = ?", teamOf(v)))
	if err != nil {
		return nil, err
	}
	return rows, nil
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("查询条件含 team_id 的读面应放行，实际 %v", rulesOf(rep))
	}
}

// TestCheckAcceptsIsoDeclaration 显式声明隔离点 ⇒ 放行。
func TestCheckAcceptsIsoDeclaration(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Leaky 漏拼函数。
//
// tenant:iso 隔离在 handler manageGuard（会话属主或 admin）。
func Leaky(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	return repo.ListSessions(ctx)
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("已声明隔离点的读面应放行，实际 %v", rulesOf(rep))
	}
}

// TestCheckRejectsBareIsoTag 裸标签（无理由）不算声明——否则「隔离在哪」无人可查。
func TestCheckRejectsBareIsoTag(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Leaky 漏拼函数。
//
// tenant:iso
func Leaky(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	return repo.ListSessions(ctx)
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("裸 tenant:iso 标签不应算声明，实际 %v", rulesOf(rep))
	}
}

// TestCheckFlagsDroppedViewer 收了 Viewer 却不用 ⇒ 报 RuleViewerDropped。
func TestCheckFlagsDroppedViewer(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func DropsViewer(ctx context.Context, v identity.Viewer) ([]*model.Session, error) {
	return repo.ListSessions(ctx)
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleViewerDropped) {
		t.Fatalf("丢弃 Viewer 的函数应报 %s，实际 %v", RuleViewerDropped, rulesOf(rep))
	}
}

// TestCheckIgnoresNonTenantSurface 非租户返回类型不纳入判据（否则假红）。
func TestCheckIgnoresNonTenantSurface(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func PlainRead(ctx context.Context, v identity.Viewer) ([]*model.Plain, error) {
	return repo.ListPlain(ctx)
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("非租户返回类型不应纳入判据，实际 %v", rulesOf(rep))
	}
}

// TestCheckIgnoresFunctionsWithoutViewer 无 Viewer 形参（机器面/内部面）不纳入判据。
func TestCheckIgnoresFunctionsWithoutViewer(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	writeFixture(t, root, "internal/service/svc/svc.go", `package svc

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func MachinePath(ctx context.Context) ([]*model.Session, error) {
	return repo.ListSessions(ctx)
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSurfaceMissing) {
		t.Fatalf("无 Viewer 形参的函数不应纳入租户读面判据，实际 %v", rulesOf(rep))
	}
}

// TestCheckFlagsSurfaceDrift 登记的共享判定面在代码里不存在 ⇒ 报 RuleSurfaceDrift
// （登记项失效等于没有登记）。
func TestCheckFlagsSurfaceDrift(t *testing.T) {
	root := fixtureRepo(t)
	writeStubSurfaces(t, root)
	// 抹掉一个登记面的桩：模拟「面被改名/迁走但清单没同步」。
	stub := filepath.Join(root, "internal/service/identity/stub.go")
	data, err := os.ReadFile(stub)
	if err != nil {
		t.Fatal(err)
	}
	shrunk := strings.ReplaceAll(string(data), "func TeamRowsVisible() {}\n", "")
	if err := os.WriteFile(stub, []byte(shrunk), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleSurfaceDrift) {
		t.Fatalf("登记面缺失应报 %s，实际 %v", RuleSurfaceDrift, rulesOf(rep))
	}
}
