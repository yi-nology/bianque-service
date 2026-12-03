package repo

// IM 绑定与入站通道的行为判定（覆盖率补齐批次）：
//
// 钉的是**改指语义与列级写面**：
//  1. UpsertImBindingMeta 命中既有键 ⇒ **改指新会话**并同步刷群态元数据
//     （旧会话失效重建路径）；未命中 ⇒ 建行；
//  2. GetImBinding 无行 ⇒ (nil, nil)（降级口径）；
//  3. ListImBindings 按 id 倒序（新→旧），limit 走**回落型**钳制；
//  4. 通道行按 slug 升序列（控制台稳定展示）；GetImChannelBySlug 不存在 ⇒
//     gorm.ErrRecordNotFound（调用方判别）；
//  5. SetImChannelEnabled 是**列级**更新（不得覆写同行其他列）。

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：绑定改指 + 群态元数据同步刷。
func TestUpsertImBindingRedirectsAndRefreshesMeta(t *testing.T) {
	db, ctx := repoFixture(t)

	got, err := GetImBinding(ctx, db, "lark:chat-1")
	if err != nil || got != nil {
		t.Fatalf("无绑定应返 (nil, nil): %+v %v", got, err)
	}
	first, err := UpsertImBindingMeta(ctx, db, &model.ImBinding{
		BindKey: "lark:chat-1", SessionID: "sess-1", Creator: "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.SessionID != "sess-1" {
		t.Fatalf("首次应建行: %+v", first)
	}
	// 同一键改指新会话 + 带群态元数据
	second, err := UpsertImBindingMeta(ctx, db, &model.ImBinding{
		BindKey: "lark:chat-1", SessionID: "sess-2", Creator: "bob",
		ChatID: "chat-1", SenderID: "u-9", RoutingMode: "shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.SessionID != "sess-2" || second.Creator != "bob" {
		t.Fatalf("命中键应改指新会话: %+v", second)
	}
	if second.ChatID != "chat-1" || second.SenderID != "u-9" || second.RoutingMode != "shared" {
		t.Fatalf("群态元数据应同步刷: %+v", second)
	}
	// 落库确认（不得只改内存行）
	stored, err := GetImBinding(ctx, db, "lark:chat-1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.SessionID != "sess-2" || stored.RoutingMode != "shared" {
		t.Fatalf("改指应落库: %+v", stored)
	}
}

// 判据 2：绑定列表倒序 + limit 回落钳制。
func TestListImBindingsOrderAndClamp(t *testing.T) {
	db, ctx := repoFixture(t)
	for i, key := range []string{"k1", "k2", "k3"} {
		if _, err := UpsertImBindingMeta(ctx, db, &model.ImBinding{
			BindKey: key, SessionID: "sess-" + key, Creator: "alice",
		}); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	all, err := ListImBindings(ctx, db, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("应返 3 条: %d", len(all))
	}
	if all[0].BindKey != "k3" {
		t.Fatalf("应按 id 倒序（新→旧）: %+v", all)
	}
	def, err := ListImBindings(ctx, db, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 3 {
		t.Fatalf("非正 limit 应回落 50: %d", len(def))
	}
}

// 判据 3：通道行的 CRUD 与列级启停。
func TestImChannelCRUDAndColumnLevelToggle(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := GetImChannelBySlug(ctx, db, "ghost"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("不存在通道应返 ErrRecordNotFound: %v", err)
	}
	row := &model.ImChannel{Slug: "lark", Kind: "v1=lark", Enabled: true, Entry: "incident", CredentialRef: "cred-1"}
	if err := CreateImChannel(ctx, db, row); err != nil {
		t.Fatal(err)
	}
	got, err := GetImChannelBySlug(ctx, db, "lark")
	if err != nil {
		t.Fatal(err)
	}
	if got.CredentialRef != "cred-1" || !got.Enabled {
		t.Fatalf("通道行应如实返回: %+v", got)
	}
	// 全字段更新
	got.Expert = "k8sgpt"
	if err := UpdateImChannel(ctx, db, got); err != nil {
		t.Fatal(err)
	}
	updated, err := GetImChannelBySlug(ctx, db, "lark")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Expert != "k8sgpt" {
		t.Fatalf("全字段更新应落库: %+v", updated)
	}
	// 列级启停不得覆写同行其他列
	if err := SetImChannelEnabled(ctx, db, "lark", false); err != nil {
		t.Fatal(err)
	}
	toggled, err := GetImChannelBySlug(ctx, db, "lark")
	if err != nil {
		t.Fatal(err)
	}
	if toggled.Enabled {
		t.Fatal("应已停用")
	}
	if toggled.Expert != "k8sgpt" || toggled.CredentialRef != "cred-1" {
		t.Fatalf("启停不得覆写同行其他列: %+v", toggled)
	}
	// 列表按 slug 升序
	other := &model.ImChannel{Slug: "aaa", Kind: "v1=lark", Enabled: true}
	if err := CreateImChannel(ctx, db, other); err != nil {
		t.Fatal(err)
	}
	channels, err := ListImChannels(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 2 || channels[0].Slug != "aaa" {
		t.Fatalf("通道应按 slug 升序: %+v", channels)
	}
	// 删除通道行
	if err := DeleteImChannel(ctx, db, "lark"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetImChannelBySlug(ctx, db, "lark"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("通道应已删除: %v", err)
	}
}
