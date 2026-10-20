// 归属维度的用例（内核 v0.6.0 的 types.Scope ↔ 宿主 team_id）。
//
// 钉的是**行为**：内核的归属语义要在适配层**真的生效**，且两条取数路
// （列表路 / 检索路）同一口径。
//
// 为什么重要：归属的失效形态是**内容泄漏**——别队的事实进了候选池，
// 而内容看着完全正常（就是一条说得通的事实），调用方分辨不出来。
package memstore

import (
	"context"
	"strconv"
	"testing"

	"github.com/yi-nology/agent-memory/store"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// mkAtom 落一张带归属的事实卡，返回它的标识。
func mkAtom(t *testing.T, db *gorm.DB, subject, teamID, assertion string) uint64 {
	t.Helper()
	row := &model.MemoryAtom{SubjectKind: model.MemorySubjectHost, Subject: subject,
		Assertion: assertion, Kind: model.MemoryAtomKindFact, Importance: "medium",
		Status: model.MemoryAtomActive, CreatedBy: "user", TeamID: teamID}
	saved, _, err := repo.CreateMemoryAtom(context.Background(), db, row)
	if err != nil {
		t.Fatalf("落卡失败: %v", err)
	}
	return saved.ID
}

// TestScopeFilterOnBothReadPaths 归属过滤在列表路与检索路都生效。
func TestScopeFilterOnBothReadPaths(t *testing.T) {
	db := newTestDB(t)
	s := New(db, "default")
	ctx := context.Background()
	mkAtom(t, db, "web-03", "", "磁盘长期偏小")
	mkAtom(t, db, "web-03", "team-a", "内存占用偏高")
	mkAtom(t, db, "web-03", "team-b", "内核版本 5.15")

	// 列表路：读者 team-a 只看到 global + 本队。
	atoms, err := s.ListAtoms(ctx, "default", store.AtomFilter{Scope: "team-a", Limit: 100})
	if err != nil {
		t.Fatalf("列卡失败: %v", err)
	}
	if len(atoms) != 2 {
		t.Fatalf("读者 team-a 应看到 2 条（global + 本队），实得 %d: %+v", len(atoms), atoms)
	}
	for _, a := range atoms {
		if a.Scope == "team-b" {
			t.Fatalf("别队的卡进了候选池: %+v", a)
		}
	}

	// 检索路：同一口径（两条独立的取数路，漏一条就是泄漏）。
	found, err := s.SearchAtoms(ctx, "default", "占用", store.AtomFilter{Scope: "team-a", Limit: 10})
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(found) != 1 || found[0].Scope != "team-a" {
		t.Fatalf("检索路应只命中本队那条，实得 %+v", found)
	}

	// 空归属 = **不过滤**（内核契约语义，见 store.AtomFilter.Scope）。
	all, err := s.ListAtoms(ctx, "default", store.AtomFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("不隔离时应得 3 条，实得 %d", len(all))
	}
}

// TestCardScopeRoundTrip 卡的归属与行上的 team_id 往返一致。
//
// 读出来丢归属的后果：内核侧拿到一张「无归属」的卡，
// 而它其实带着某一队的可见性——于是内核算出来「全局可见」。
func TestCardScopeRoundTrip(t *testing.T) {
	db := newTestDB(t)
	s := New(db, "default")
	ctx := context.Background()
	id := mkAtom(t, db, "web-03", "team-a", "内存占用偏高")

	got, err := s.GetAtom(ctx, "default", formatUint(id))
	if err != nil {
		t.Fatalf("读卡失败: %v", err)
	}
	if got.Scope != "team-a" {
		t.Fatalf("读出的卡丢了归属: %q", got.Scope)
	}
}

// formatUint 自增标识转字符串（内核的卡标识是字符串）。
func formatUint(v uint64) string {
	return strconv.FormatUint(v, 10)
}
