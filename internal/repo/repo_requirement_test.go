package repo

import (
	"fmt"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/dialect"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"
)

// seedReq 落一条需求行（updated_at 显式落库走 UpdateColumn：GORM autoUpdateTime
// 会把普通 Update 的显式值覆盖成当前时间——repo_session_test 同款教训）。
func seedReq(t *testing.T, db *gorm.DB, creator, status, teamID string) *model.Requirement {
	t.Helper()
	r := &model.Requirement{
		Title: "需求-" + creator, Status: status, Priority: model.ReqPriorityMedium,
		SourceType: model.ReqSourceManual, Creator: creator, TeamID: teamID,
	}
	if err := db.Create(r).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return r
}

// TestRequirementKeysetPage filtered-set pagination, no duplicates, full drain.
func TestRequirementKeysetPage(t *testing.T) {
	db, ctx := repoFixture(t)
	for i := 0; i < 5; i++ {
		r := seedReq(t, db, "alice", model.ReqStatusOpen, "")
		if err := db.Model(&model.Requirement{}).Where("id = ?", r.ID).
			UpdateColumn("updated_at", time.Now().Add(time.Duration(i)*time.Minute)).Error; err != nil {
			t.Fatal(err)
		}
	}
	seen := map[uint]bool{}
	var got []model.Requirement
	cursor := ""
	pages := 0
	for {
		opts := RequirementListOpts{Limit: 2, Owner: "alice"}
		if cursor != "" {
			c, err := DecodeRequirementCursor(cursor)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			opts.Cursor = &c
		}
		items, hasMore, err := ListRequirementsPage(ctx, db, opts)
		if err != nil {
			t.Fatalf("page: %v", err)
		}
		pages++
		for _, it := range items {
			if seen[it.ID] {
				t.Fatalf("duplicate row across pages: %d", it.ID)
			}
			seen[it.ID] = true
		}
		got = append(got, items...)
		if !hasMore {
			break
		}
		last := items[len(items)-1]
		cursor = EncodeRequirementCursor(RequirementCursor{UpdatedAt: last.UpdatedAt, ID: uint64(last.ID)})
	}
	if len(got) != 5 || pages != 3 {
		t.Fatalf("want 5 items in 3 pages, got %d items in %d pages", len(got), pages)
	}
}

// TestRequirementListIsolation owner OR-team filter semantics at repo level
// (service layer computes owner/teamSlugs; repo applies the OR filter).
func TestRequirementListIsolation(t *testing.T) {
	db, ctx := repoFixture(t)
	seedReq(t, db, "alice", model.ReqStatusOpen, "")
	seedReq(t, db, "bob", model.ReqStatusOpen, "")
	seedReq(t, db, "carol", model.ReqStatusOpen, "ops")

	items, _, err := ListRequirementsPage(ctx, db, RequirementListOpts{Limit: 10, Owner: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("alice-only should see 1 row, got %d", len(items))
	}
	items, _, err = ListRequirementsPage(ctx, db, RequirementListOpts{Limit: 10, Owner: "alice", TeamSlugs: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("alice+ops-team should see 2 rows, got %d", len(items))
	}
}

// TestRequirementBoardCounts status-column aggregation.
func TestRequirementBoardCounts(t *testing.T) {
	db, ctx := repoFixture(t)
	seedReq(t, db, "alice", model.ReqStatusOpen, "")
	seedReq(t, db, "alice", model.ReqStatusOpen, "")
	seedReq(t, db, "alice", model.ReqStatusDone, "")
	seedReq(t, db, "bob", model.ReqStatusOpen, "")
	counts, err := CountRequirementsByStatus(ctx, db, "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if counts["open"] != 2 || counts["done"] != 1 {
		t.Fatalf("counts mismatch: %v", counts)
	}
	counts, err = CountRequirementsByStatus(ctx, db, "bob", nil)
	if err != nil {
		t.Fatal(err)
	}
	if counts["open"] != 1 || len(counts) != 1 {
		t.Fatalf("bob counts mismatch: %v", counts)
	}
}

// TestRequirementSourceIdempotency partial unique index: auto-source dedup,
// manual rows exempt (F25), by-source lookup hits the first row.
func TestRequirementSourceIdempotency(t *testing.T) {
	db, ctx := repoFixture(t)
	r1 := &model.Requirement{Title: "a", Status: model.ReqStatusOpen,
		SourceType: model.ReqSourceWebhook, SourceRef: "wh:s:abc", Creator: "webhook:s"}
	if err := db.Create(r1).Error; err != nil {
		t.Fatalf("first insert: %v", err)
	}
	r2 := &model.Requirement{Title: "a", Status: model.ReqStatusOpen,
		SourceType: model.ReqSourceWebhook, SourceRef: "wh:s:abc", Creator: "webhook:s"}
	err := db.Create(r2).Error
	if err == nil {
		t.Fatal("duplicate auto-source insert must hit partial unique index")
	}
	if !dialect.IsUniqueViolation(err) {
		t.Fatalf("want unique violation, got: %v", err)
	}
	m1 := &model.Requirement{Title: "m1", Status: model.ReqStatusOpen, SourceType: model.ReqSourceManual, Creator: "alice"}
	m2 := &model.Requirement{Title: "m2", Status: model.ReqStatusOpen, SourceType: model.ReqSourceManual, Creator: "bob"}
	if err := db.Create(m1).Error; err != nil {
		t.Fatalf("manual 1: %v", err)
	}
	if err := db.Create(m2).Error; err != nil {
		t.Fatalf("manual 2 must not conflict: %v", err)
	}
	got, err := GetRequirementBySource(ctx, db, model.ReqSourceWebhook, "wh:s:abc")
	if err != nil {
		t.Fatalf("by-source: %v", err)
	}
	if got.ID != r1.ID {
		t.Fatalf("by-source mismatch: %d vs %d", got.ID, r1.ID)
	}
}

// TestRequirementSessionLink link/unlink + derived session states.
func TestRequirementSessionLink(t *testing.T) {
	db, ctx := repoFixture(t)
	r := seedReq(t, db, "alice", model.ReqStatusOpen, "")
	rid := fmt.Sprintf("%d", r.ID)
	sess := &model.Session{SessionID: "s-1", CaseID: "c-1", Status: model.SessionRunning, Creator: "alice"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := SetSessionRequirement(ctx, db, "s-1", rid); err != nil {
		t.Fatalf("link: %v", err)
	}
	n, err := CountLinkedSessions(ctx, db, rid)
	if err != nil || n != 1 {
		t.Fatalf("count want 1, got %d err=%v", n, err)
	}
	ids, err := LinkedSessionIDs(ctx, db, rid)
	if err != nil || len(ids) != 1 || ids[0] != "s-1" {
		t.Fatalf("ids mismatch: %v err=%v", ids, err)
	}
	states, err := SessionStatesByRequirement(ctx, db, []string{rid})
	if err != nil || len(states) != 1 || states[0].Status != model.SessionRunning {
		t.Fatalf("states mismatch: %v err=%v", states, err)
	}
	if err := SetSessionRequirement(ctx, db, "s-1", ""); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if n, _ := CountLinkedSessions(ctx, db, rid); n != 0 {
		t.Fatalf("after unlink count want 0, got %d", n)
	}
}

// TestLinkedSessionIDsByRequirement 列表行内会话入口的批量映射（一次查询整页，降序）。
func TestLinkedSessionIDsByRequirement(t *testing.T) {
	db, ctx := repoFixture(t)
	r := seedReq(t, db, "alice", model.ReqStatusOpen, "")
	rid := fmt.Sprintf("%d", r.ID)
	for _, sid := range []string{"s-1", "s-2", "s-3"} {
		if err := db.Create(&model.Session{SessionID: sid, CaseID: "c", Status: model.SessionRunning, Creator: "alice"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, sid := range []string{"s-1", "s-2"} {
		if err := SetSessionRequirement(ctx, db, sid, rid); err != nil {
			t.Fatal(err)
		}
	}
	m, err := LinkedSessionIDsByRequirement(ctx, db, []string{rid})
	if err != nil {
		t.Fatal(err)
	}
	got := m[rid]
	if len(got) != 2 || got[0] != "s-2" || got[1] != "s-1" {
		t.Fatalf("session map order mismatch: %v", got)
	}
	empty, err := LinkedSessionIDsByRequirement(ctx, db, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty ids want empty map, got %v err=%v", empty, err)
	}
}

// TestRequirementListSearchAndAssignee 列表服务端筛选：q 标题模糊（大小写不敏感）、
// assignee 精确、unassigned 只看 owner=”（LoopForge 需求列表搜索/责任人筛选对齐）。
func TestRequirementListSearchAndAssignee(t *testing.T) {
	db, ctx := repoFixture(t)
	r1 := seedReq(t, db, "alice", model.ReqStatusOpen, "")
	r2 := seedReq(t, db, "bob", model.ReqStatusOpen, "")
	if err := db.Model(&model.Requirement{}).Where("id = ?", r1.ID).
		Updates(map[string]any{"title": "磁盘扩容 Disk", "owner": "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Requirement{}).Where("id = ?", r2.ID).
		Updates(map[string]any{"title": "网络排查", "owner": ""}).Error; err != nil {
		t.Fatal(err)
	}
	page := func(opts RequirementListOpts) []model.Requirement {
		t.Helper()
		opts.Limit = 20
		items, _, err := ListRequirementsPage(ctx, db, opts)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return items
	}
	if got := page(RequirementListOpts{Q: "disk"}); len(got) != 1 || got[0].ID != r1.ID {
		t.Fatalf("q=disk want r1, got %+v", got)
	}
	if got := page(RequirementListOpts{Q: "磁盘"}); len(got) != 1 || got[0].ID != r1.ID {
		t.Fatalf("q=磁盘 want r1, got %+v", got)
	}
	if got := page(RequirementListOpts{Assignee: "alice"}); len(got) != 1 || got[0].ID != r1.ID {
		t.Fatalf("assignee=alice want r1, got %+v", got)
	}
	if got := page(RequirementListOpts{Unassigned: true}); len(got) != 1 || got[0].ID != r2.ID {
		t.Fatalf("unassigned want r2, got %+v", got)
	}
}
