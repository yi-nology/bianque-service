package repo

// 会话附件数据访问的行为判定（覆盖率补齐批次）：
//
// 钉的是**绑定/消费/清扫三段语义**：
//  1. BindAttachments 空列表 no-op；绑定是**单事务**的批量 UPDATE（file_id → session_id）；
//  2. ListUnconsumedAttachments 只取未消费行（consumed=false），按创建序；
//  3. MarkAttachmentsConsumed 空列表 no-op；置 consumed=true；
//  4. ListSessionAttachments 取全会话附件（含已消费）；
//  5. DeleteAttachments **返回被删行**（供调用方清盘上文件）——无附件时返回 nil,nil；
//  6. ListStaleUnboundAttachments 只取「未绑定（session_id=''）且超期」的行；
//  7. DeleteAttachmentByID 返回被删行供清文件；不存在 ⇒ (nil, nil)。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedAttachment(t *testing.T, db *gorm.DB, fileID, sessionID string, consumed bool, createdAt time.Time) *model.Attachment {
	t.Helper()
	a := &model.Attachment{
		FileID: fileID, SessionID: sessionID, Filename: fileID + ".txt",
		MimeType: "text/plain", Kind: "text", Size: 3, Path: "att/" + fileID,
		Consumed: consumed, CreatedAt: createdAt,
	}
	if err := CreateAttachment(t.Context(), db, a); err != nil {
		t.Fatalf("落附件失败: %v", err)
	}
	return a
}

// 判据 1：绑定是单事务批量 UPDATE；空列表 no-op。
func TestBindAttachmentsBatchUpdate(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAttachment(t, db, "f1", "", false, time.Now())
	seedAttachment(t, db, "f2", "", false, time.Now())
	seedAttachment(t, db, "f3", "", false, time.Now())

	if err := BindAttachments(ctx, db, nil, "s1"); err != nil {
		t.Fatalf("空列表应 no-op: %v", err)
	}
	if err := BindAttachments(ctx, db, []string{"f1", "f2"}, "s1"); err != nil {
		t.Fatal(err)
	}
	bound, err := GetAttachment(ctx, db, "f1")
	if err != nil {
		t.Fatal(err)
	}
	if bound == nil || bound.SessionID != "s1" {
		t.Fatalf("f1 应绑定到 s1: %+v", bound)
	}
	unbound, err := GetAttachment(ctx, db, "f3")
	if err != nil {
		t.Fatal(err)
	}
	if unbound == nil || unbound.SessionID != "" {
		t.Fatalf("f3 不在绑定集内，应仍未绑定: %+v", unbound)
	}
}

// 判据 2：待消费清单只含未消费行；消费标记后移出该清单。
func TestUnconsumedAttachmentsLifecycle(t *testing.T) {
	db, ctx := repoFixture(t)
	a1 := seedAttachment(t, db, "f1", "s1", false, time.Now())
	seedAttachment(t, db, "f2", "s1", true, time.Now())

	pending, err := ListUnconsumedAttachments(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].FileID != "f1" {
		t.Fatalf("待消费清单应只含未消费行: %+v", pending)
	}
	if err := MarkAttachmentsConsumed(ctx, db, nil); err != nil {
		t.Fatalf("空列表应 no-op: %v", err)
	}
	if err := MarkAttachmentsConsumed(ctx, db, []uint64{a1.ID}); err != nil {
		t.Fatal(err)
	}
	pending, err = ListUnconsumedAttachments(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("消费后应移出待消费清单: %+v", pending)
	}
	// 全量清单含已消费
	all, err := ListSessionAttachments(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("全会话附件应含已消费行: %d", len(all))
	}
}

// 判据 3：删除返回被删行（供清盘上文件）；无附件时返回 nil,nil。
func TestDeleteAttachmentsReturnsDeletedRows(t *testing.T) {
	db, ctx := repoFixture(t)
	seedAttachment(t, db, "f1", "s1", false, time.Now())
	seedAttachment(t, db, "f2", "s1", true, time.Now())

	rows, err := DeleteAttachments(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应返 2 条被删行供清盘: %d", len(rows))
	}
	left, err := ListSessionAttachments(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("附件应已删净: %d", len(left))
	}
	none, err := DeleteAttachments(ctx, db, "s1")
	if err != nil || none != nil {
		t.Fatalf("无附件应返 (nil, nil): %+v %v", none, err)
	}
}

// 判据 4：超期未绑定清扫——只取 session_id=” 且 created_at 超期者。
func TestStaleUnboundAttachmentsSweep(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedAttachment(t, db, "f-old", "", false, base.Add(-2*time.Hour))
	seedAttachment(t, db, "f-new", "", false, base)
	seedAttachment(t, db, "f-bound", "s1", false, base.Add(-2*time.Hour))

	stale, err := ListStaleUnboundAttachments(ctx, db, base.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0].FileID != "f-old" {
		t.Fatalf("应只取未绑定且超期者: %+v", stale)
	}
	// 按 file_id 删行并返回该行
	row, err := DeleteAttachmentByID(ctx, db, "f-old")
	if err != nil {
		t.Fatal(err)
	}
	if row == nil || row.FileID != "f-old" {
		t.Fatalf("应返被删行供清文件: %+v", row)
	}
	gone, err := GetAttachment(ctx, db, "f-old")
	if err != nil {
		t.Fatal(err)
	}
	if gone != nil {
		t.Fatalf("附件行应已删: %+v", gone)
	}
	missing, err := DeleteAttachmentByID(ctx, db, "ghost")
	if err != nil || missing != nil {
		t.Fatalf("不存在应返 (nil, nil): %+v %v", missing, err)
	}
}
