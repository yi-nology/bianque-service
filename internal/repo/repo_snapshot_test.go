package repo

// 请求存档（RequestSnapshot）的行为判定（覆盖率补齐批次）：
//
// 钉的是**保留修剪口径**：
//  1. SaveRequestSnapshot 写完即修剪本会话超量旧档——只保留**最新 16 份**
//     （存档是取证面不是账本，有界即可）；旧档（最小 id）被删；
//  2. 修剪是 best-effort：本份写入成功即返回，不因修剪失败回滚；
//  3. ListRequestSnapshots 按 id 倒序（最新在前）；limit<=0 ⇒ 缺省 16；
//  4. 修剪只影响本会话（别会话的存档不受影响）。

import (
	"fmt"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：写多份后只保留最新 16 份（旧的被修剪掉）。
func TestSaveRequestSnapshotTrimsToKeepWindow(t *testing.T) {
	db, ctx := repoFixture(t)
	for i := 0; i < snapshotKeepPerSession+4; i++ {
		row := &model.RequestSnapshot{
			SessionID: "s1",
			Agent:     fmt.Sprintf("agent-%02d", i),
			Query:     "q",
			Chars:     1,
		}
		if err := SaveRequestSnapshot(ctx, db, row); err != nil {
			t.Fatalf("写存档 %d 失败: %v", i, err)
		}
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.RequestSnapshot{}).Where("session_id = ?", "s1").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != int64(snapshotKeepPerSession) {
		t.Fatalf("应只保留最新 %d 份: %d", snapshotKeepPerSession, n)
	}
	// 留存的应是最新的一份
	rows, err := ListRequestSnapshots(ctx, db, "s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != snapshotKeepPerSession {
		t.Fatalf("列表应返 %d 条: %d", snapshotKeepPerSession, len(rows))
	}
	if rows[0].Agent != fmt.Sprintf("agent-%02d", snapshotKeepPerSession+3) {
		t.Fatalf("列表应按 id 倒序（最新在前）: %s", rows[0].Agent)
	}
}

// 判据 2：修剪只影响本会话。
func TestSaveRequestSnapshotTrimsOnlyOwnSession(t *testing.T) {
	db, ctx := repoFixture(t)
	for i := 0; i < snapshotKeepPerSession+2; i++ {
		if err := SaveRequestSnapshot(ctx, db, &model.RequestSnapshot{SessionID: "s1", Agent: "a", Chars: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := SaveRequestSnapshot(ctx, db, &model.RequestSnapshot{SessionID: "s2", Agent: "b", Chars: 1}); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.RequestSnapshot{}).Where("session_id = ?", "s2").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("别会话存档不应被修剪: %d", n)
	}
}

// 判据 3：limit 生效；limit<=0 回落缺省份数。
func TestListRequestSnapshotsLimitContract(t *testing.T) {
	db, ctx := repoFixture(t)
	for i := 0; i < 5; i++ {
		if err := SaveRequestSnapshot(ctx, db, &model.RequestSnapshot{SessionID: "s1", Agent: fmt.Sprintf("a%d", i), Chars: 1}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ListRequestSnapshots(ctx, db, "s1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("limit 应生效: %d", len(rows))
	}
	if rows[0].Agent != "a4" || rows[1].Agent != "a3" {
		t.Fatalf("应按 id 倒序（最新在前）: %s %s", rows[0].Agent, rows[1].Agent)
	}
	def, err := ListRequestSnapshots(ctx, db, "s1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 5 {
		t.Fatalf("limit<=0 应回落缺省（返全部 5 条）: %d", len(def))
	}
}
