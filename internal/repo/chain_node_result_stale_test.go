package repo

// 旧产物 stale 标记（#27）：重开置真、重跑覆盖写清回 false、失败回滚可清。
import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestChainNodeResultStaleLifecycle(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := SaveChainNodeResult(ctx, db, &model.ChainNodeResult{
		SessionID: "s1", NodeID: "n1", ChainSlug: "workflow/custom/x", Ref: "a", Status: "succeeded", Report: `{}`,
	}); err != nil {
		t.Fatal(err)
	}
	read := func() bool {
		t.Helper()
		row, err := GetChainNodeResult(ctx, db, "s1", "n1")
		if err != nil || row == nil {
			t.Fatalf("read: %v %+v", err, row)
		}
		return row.Stale
	}
	if err := MarkChainNodeResultsStale(ctx, db, "s1", []string{"n1"}); err != nil {
		t.Fatal(err)
	}
	if !read() {
		t.Fatal("重开应标 stale")
	}
	// 重跑落新结果：OnConflict 必须把 stale 清回 false。
	if err := SaveChainNodeResult(ctx, db, &model.ChainNodeResult{
		SessionID: "s1", NodeID: "n1", ChainSlug: "workflow/custom/x", Ref: "a", Status: "succeeded", Report: `{"v":2}`,
	}); err != nil {
		t.Fatal(err)
	}
	if read() {
		t.Fatal("新结果应清除 stale")
	}
	// 排程失败回滚：Clear 直接清。
	if err := MarkChainNodeResultsStale(ctx, db, "s1", []string{"n1"}); err != nil {
		t.Fatal(err)
	}
	if err := ClearChainNodeResultsStale(ctx, db, "s1", []string{"n1"}); err != nil {
		t.Fatal(err)
	}
	if read() {
		t.Fatal("Clear 后不应 stale")
	}
}
