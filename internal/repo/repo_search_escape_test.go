// repo_search_escape_test.go — 链运行搜索 q 的 LIKE 通配符转义判据（2026-12-11
// 43 回归电池实弹抓出：q=% 此前被拼成 "%%%"+无 ESCAPE 子句 ⇒ 通配放大成全量——
// 与 2026-09-22 安全批同族，是 LIKE 单源化波（gormx.Like* 收编）的漏网之鱼）。
package repo

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestChainRunQueryEscapesLikeWildcards 钉 q 的字面语义：q=% 只命中标题含字面 %
// 的行（未转义则 "%%%"=全量）；q=_ 只命中含字面 _ 的行；普通词照常包含匹配。
func TestChainRunQueryEscapesLikeWildcards(t *testing.T) {
	db, ctx := repoFixture(t)
	seed := func(id, title string) {
		t.Helper()
		sess := &model.Session{SessionID: id, CaseID: "case-" + id, Entry: "chain",
			Status: "succeeded", Title: title}
		if err := db.Create(sess).Error; err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seed("s-esc-1", "plan % test")
	seed("s-esc-2", "under_score run")
	seed("s-esc-3", "ordinary run")

	count := func(q string) int64 {
		t.Helper()
		n, err := CountChainRunSummaries(ctx, db, "", "", q, "", nil)
		if err != nil {
			t.Fatalf("count q=%q: %v", q, err)
		}
		return n
	}
	if got := count("%"); got != 1 {
		t.Fatalf("q=%% 应只命中含字面 %% 的 1 行: %d", got)
	}
	if got := count("_"); got != 1 {
		t.Fatalf("q=_ 应只命中含字面 _ 的 1 行: %d", got)
	}
	if got := count("ordinary"); got != 1 {
		t.Fatalf("q=ordinary 应包含匹配 1 行: %d", got)
	}
	if got := count(""); got != 3 {
		t.Fatalf("q 空=不过滤，应 3 行: %d", got)
	}
}
