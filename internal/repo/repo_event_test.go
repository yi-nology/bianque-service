package repo_test

// 事件面分页单测（批次二百九十三，长会话事件面可见性）：ListEventsBefore 向后翻页
// 的线序契约（id<before 升序、取最近 N 条、空档零行）与 ListEvents 前向分页互补性。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestListEventsBeforePaging(t *testing.T) {
	db := openMem(t)
	ctx := context.Background()
	// 8 条事件 + 1 条他会话事件（隔离面）。
	for i := 0; i < 8; i++ {
		if err := repo.InsertEvent(ctx, db, &model.Event{SessionID: "s1", Type: "t", Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.InsertEvent(ctx, db, &model.Event{SessionID: "other", Type: "t", Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	all, err := repo.ListEvents(ctx, db, "s1", 0, 100)
	if err != nil || len(all) != 8 {
		t.Fatalf("前置: %d err=%v", len(all), err)
	}
	lastID := all[len(all)-1].ID

	// before=末条 id：返回前 3 条（升序、id 全部 < lastID）。
	before3, err := repo.ListEventsBefore(ctx, db, "s1", lastID, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(before3) != 3 {
		t.Fatalf("应返回 3 条，得 %d", len(before3))
	}
	for i := 1; i < len(before3); i++ {
		if before3[i].ID <= before3[i-1].ID {
			t.Fatal("应升序")
		}
	}
	if before3[2].ID >= lastID {
		t.Fatal("id 必须 < before")
	}

	// 与前向分页互补：单切点对分——id≤cut 与 id>cut 并集=全量、零交叠
	// （cut 取第 4 条：before=cut+1 整数语义等价 id≤cut）。
	cut := all[3].ID
	head, _ := repo.ListEventsBefore(ctx, db, "s1", cut+1, 100)
	tail, _ := repo.ListEvents(ctx, db, "s1", cut, 100)
	if len(head) != 4 || len(tail) != 4 {
		t.Fatalf("单切点对分: head=%d tail=%d", len(head), len(tail))
	}
	if head[len(head)-1].ID != cut || tail[0].ID <= cut {
		t.Fatalf("切点错位: head尾=%d cut=%d tail首=%d", head[len(head)-1].ID, cut, tail[0].ID)
	}

	// 空档 before（首条之前）：零行不报错。
	none, err := repo.ListEventsBefore(ctx, db, "s1", all[0].ID, 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("空档应零行: %d err=%v", len(none), err)
	}
	// 他会话不串面。
	oo, _ := repo.ListEventsBefore(ctx, db, "other", 1<<62, 10)
	if len(oo) != 1 {
		t.Fatalf("会话隔离面破坏: %d", len(oo))
	}
}
