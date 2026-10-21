package repo

// 会话压缩面（SessionCompact）的行为判定（覆盖率补齐批次）：
//
// 钉的是**降级口径与序列化契约**：
//  1. GetSessionCompact 无行 ⇒ (nil, nil)（调用方按「无摘要」降级）；
//  2. SaveSessionCompact 一会话一行（存在则更新，不存在则插入）；
//  3. SessionCompactPendings 解析畸形 JSON ⇒ nil（空列表），不因单会话脏数据
//     阻断装配；nil 行 / 空串 ⇒ nil；
//  4. SetSessionCompactPendings 序列化字符串数组并保留旧→新顺序。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：存取——无行降级 (nil, nil)；保存后读回应一致。
func TestSessionCompactSaveAndGet(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetSessionCompact(ctx, db, "s1")
	if err != nil || got != nil {
		t.Fatalf("无折叠行应返 (nil, nil): %+v %v", got, err)
	}
	row := &model.SessionCompact{SessionID: "s1", Summary: "摘要", FailCount: 2}
	SetSessionCompactPendings(row, []string{"结论一", "结论二"})
	if err := SaveSessionCompact(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	got, err = GetSessionCompact(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Summary != "摘要" || got.FailCount != 2 {
		t.Fatalf("折叠行应如实返回: %+v", got)
	}
	pendings := SessionCompactPendings(got)
	if len(pendings) != 2 || pendings[0] != "结论一" || pendings[1] != "结论二" {
		t.Fatalf("结论原文应可还原且保序: %+v", pendings)
	}
}

// 判据 2：畸形/空数据一律降级为空列表。
func TestSessionCompactPendingsDegradesOnMalformed(t *testing.T) {
	if got := SessionCompactPendings(nil); got != nil {
		t.Fatalf("nil 行应降级: %+v", got)
	}
	if got := SessionCompactPendings(&model.SessionCompact{Pendings: ""}); got != nil {
		t.Fatalf("空串应降级: %+v", got)
	}
	if got := SessionCompactPendings(&model.SessionCompact{Pendings: "[未闭合"}); got != nil {
		t.Fatalf("畸形 JSON 应降级为空列表: %+v", got)
	}
}

// 判据 3：保存两次即整行覆写（同一会话仍只有一行）。
func TestSessionCompactSaveOverwritesSameRow(t *testing.T) {
	db, ctx := repoFixture(t)
	row := &model.SessionCompact{SessionID: "s1", Summary: "第一版"}
	if err := SaveSessionCompact(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	row.Summary = "第二版"
	if err := SaveSessionCompact(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.SessionCompact{}).Where("session_id = ?", "s1").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("同一会话应只有一行: %d", n)
	}
	got, err := GetSessionCompact(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != "第二版" {
		t.Fatalf("应整行覆写: %q", got.Summary)
	}
}
