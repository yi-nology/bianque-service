package session

// 历史运行回放（#19）：复制首条输入与目标，产出独立新会话；input override 生效。
import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestReplayCopiesInputAndTarget(t *testing.T) {
	svc := newIsoSvc(t, false, nil)
	ctx := context.Background()
	if err := svc.db.AutoMigrate(&model.Event{}); err != nil {
		t.Fatal(err)
	}
	src, err := svc.Create(ctx, "incident", "原始探针：磁盘很慢", "web-1", "", "", "confirm", "", "alice", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Replay(ctx, vAlice, src.SessionID, "")
	if err != nil {
		t.Fatalf("回放: %v", err)
	}
	if got.SessionID == src.SessionID {
		t.Fatal("回放必须是新会话")
	}
	if got.Entry != src.Entry || got.Host != src.Host || got.PolicyMode != src.PolicyMode {
		t.Fatalf("目标/策略应复制: %+v vs %+v", got, src)
	}
	text, err := repo.FirstUserInput(ctx, svc.db, got.SessionID)
	if err != nil || text != "原始探针：磁盘很慢" {
		t.Fatalf("应复制首条输入: %q %v", text, err)
	}
	// 显式参数覆盖（换新参数重跑）。
	alt, err := svc.Replay(ctx, vAlice, src.SessionID, "换参数：检查 inode")
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := repo.FirstUserInput(ctx, svc.db, alt.SessionID); text != "换参数：检查 inode" {
		t.Fatalf("input override 应生效: %q", text)
	}
	// 源会话不存在 → 错误（不静默造空会话）。
	if _, err := svc.Replay(ctx, vAlice, "s-missing", ""); err == nil {
		t.Fatal("缺失源会话应报错")
	}
}
