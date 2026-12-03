package repo

// 通用 webhook 事件源的行为判定（覆盖率补齐批次）：
//
// 钉的是**留痕清扫口径与过滤**：
//  1. GetWebhookSource 无行 ⇒ (nil, nil)（降级口径，不是 404）；
//  2. DeleteWebhookSource 返回**删除行数**；
//  3. ListWebhookEvents：source 空 = 全源，非空 = 只该源；id 倒序（新→旧）；
//     limit 走**回落型**钳制（非正或越上限 → 50）；
//  4. PruneWebhookEvents 的 before 必须是 time.Time（传 int64 秒值曾致 DELETE
//     恒败、事件表无限增长）——本用例钉住「按时间类型真的删得掉」。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedWebhookSource(t *testing.T, db *gorm.DB, name, entry string) *model.WebhookSource {
	t.Helper()
	s := &model.WebhookSource{Name: name, Secret: "shh", Entry: entry}
	if err := CreateWebhookSource(t.Context(), db, s); err != nil {
		t.Fatalf("建事件源失败: %v", err)
	}
	return s
}

// 判据 1：事件源存取——无行降级 (nil, nil)；删除返回行数。
func TestWebhookSourceCRUD(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetWebhookSource(ctx, db, "ghost")
	if err != nil || got != nil {
		t.Fatalf("无事件源应返 (nil, nil): %+v %v", got, err)
	}
	seedWebhookSource(t, db, "src-a", "incident")
	seedWebhookSource(t, db, "src-b", "query")

	src, err := GetWebhookSource(ctx, db, "src-a")
	if err != nil {
		t.Fatal(err)
	}
	if src.Entry != "incident" {
		t.Fatalf("事件源应如实返回: %+v", src)
	}
	sources, err := ListWebhookSources(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources[0].Name != "src-a" {
		t.Fatalf("事件源应按 id 升序: %+v", sources)
	}
	// 整行更新
	src.Entry = "patrol"
	if err := SaveWebhookSource(ctx, db, src); err != nil {
		t.Fatal(err)
	}
	updated, err := GetWebhookSource(ctx, db, "src-a")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Entry != "patrol" {
		t.Fatalf("整行更新应落库: %+v", updated)
	}
	n, err := DeleteWebhookSource(ctx, db, "src-a")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应删 1 行: %d", n)
	}
	n, err = DeleteWebhookSource(ctx, db, "src-a")
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("重复删应返 0: %d", n)
	}
}

// 判据 2：留痕列表的过滤、排序与 limit 回落钳制。
func TestListWebhookEventsFiltersAndClamps(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	for i, src := range []string{"a", "a", "b"} {
		e := &model.WebhookEvent{Source: src, Status: "accepted", Payload: "{}", CreatedAt: base.Add(time.Duration(i) * time.Second)}
		if err := CreateWebhookEvent(ctx, db, e); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ListWebhookEvents(ctx, db, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("source 空应不过滤: %d", len(all))
	}
	if all[0].Source != "b" {
		t.Fatalf("应按 id 倒序（新→旧）: %+v", all)
	}
	only, err := ListWebhookEvents(ctx, db, "a", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 2 {
		t.Fatalf("source 非空应只该源: %d", len(only))
	}
	// 非正 limit ⇒ 回落 50
	def, err := ListWebhookEvents(ctx, db, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 3 {
		t.Fatalf("非正 limit 应回落 50: %d", len(def))
	}
}

// 判据 3：留痕清扫——按时间类型真的删得掉（int64 秒值曾致 DELETE 恒败）。
func TestPruneWebhookEventsDeletesByTime(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	for i := 0; i < 3; i++ {
		e := &model.WebhookEvent{Source: "a", Status: "accepted", CreatedAt: base.Add(time.Duration(i-2) * time.Hour)}
		if err := CreateWebhookEvent(ctx, db, e); err != nil {
			t.Fatal(err)
		}
	}
	cutoff := base.Add(-time.Minute)
	n, err := PruneWebhookEvents(ctx, db, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("应删 2 条（早于 cutoff）: %d", n)
	}
	left, err := ListWebhookEvents(ctx, db, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 {
		t.Fatalf("只应保留 cutoff 之后的: %d", len(left))
	}
}
