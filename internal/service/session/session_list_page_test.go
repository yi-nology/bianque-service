package session

// 批B1 服务层 keyset 分页行为判定：ListSummariesPage 是 GET /api/v1/sessions 的
// 数据面，钉三件 repo 测不了的事：
//  1. 畸形游标 ⇒ *errcode.CodedError{REQ_INVALID, HTTP 400}（handler failCoded 直通
//     的前提）——不是裸 error（会被兜 500）也不是静默按首页处理；
//  2. limit 钳制口径=仓内既有惯例（出界回落缺省 50，不 400）——limit=0 ⇒ 仍出全量页；
//  3. next_cursor 编排：hasMore ⇒ 非空可解码续页；末页 ⇒ 空串（wire 即 ""=已尽）。

import (
	"context"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// seedPageSessions 落 5 条会话并显式定 updated_at（UpdateColumn 绕过 autoUpdateTime，
// 与 repo 层 keyset 测试同法；含两条同刻验证 id 决胜贯穿服务层）。预期全局序：
// p-new(base+3h) → p-mid(base+2h) → p-tie-b(base+1h,id 大) → p-tie-a(base+1h,id 小) → p-old(base)。
func seedPageSessions(t *testing.T, svc *SessionSvc) {
	t.Helper()
	db := svc.db
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	rows := []struct {
		id string
		at time.Time
	}{
		{"p-new", base.Add(3 * time.Hour)},
		{"p-mid", base.Add(2 * time.Hour)},
		{"p-tie-a", base.Add(1 * time.Hour)},
		{"p-tie-b", base.Add(1 * time.Hour)},
		{"p-old", base},
	}
	for _, r := range rows {
		// 直插行而非 svc.Create：后者自行生成 session_id（UpdateColumn 锚不上固定键）；
		// 本单测钉的是列表读取面，造数走 repo 同款直插即可。
		if err := db.Create(&model.Session{
			SessionID: r.id, CaseID: "case-" + r.id, Creator: "alice",
			Status: model.SessionSucceeded, Entry: "incident", Title: "标题 " + r.id,
		}).Error; err != nil {
			t.Fatalf("落会话 %s: %v", r.id, err)
		}
		if err := db.Model(&model.Session{}).Where("session_id = ?", r.id).
			UpdateColumn("updated_at", r.at).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestListSummariesPageInvalidCursorIsReqInvalid(t *testing.T) {
	svc := newIsoSvc(t, false, nil)
	_, _, err := svc.ListSummariesPage(context.Background(), "not-a-cursor!!", 0, "", "", vAdmin)
	if err == nil {
		t.Fatal("畸形游标应报错")
	}
	ce, ok := errcode.As(err)
	if !ok {
		t.Fatalf("应桥接为 *errcode.CodedError（handler failCoded 直通的前提）: %T %v", err, err)
	}
	if ce.Code != errcode.ReqInvalid {
		t.Fatalf("error_code 应=REQ_INVALID, got %q", ce.Code)
	}
	if ce.HTTPCode != consts.StatusBadRequest {
		t.Fatalf("HTTP 应=400, got %d", ce.HTTPCode)
	}
}

func TestListSummariesPagePaginationEnvelope(t *testing.T) {
	svc := newIsoSvc(t, false, nil)
	seedPageSessions(t, svc)
	ctx := context.Background()

	// limit=0 ⇒ 钳制回落缺省（不 400、不空转）；此处 5 行 < 50 ⇒ 一页取尽，游标空串。
	items, next, err := svc.ListSummariesPage(ctx, "", 0, "", "", vAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 5 || next != "" {
		t.Fatalf("出界 limit 应回落缺省一页取尽: items=%d next=%q", len(items), next)
	}

	// limit=2 翻 3 页：游标链可解码续页；末页 next_cursor==""。
	var got []string
	cursor := ""
	pages := 0
	for {
		page, nc, err := svc.ListSummariesPage(ctx, cursor, 2, "", "", vAdmin)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for i := range page {
			got = append(got, page[i].SessionID)
		}
		if nc == "" {
			break
		}
		if _, derr := repo.DecodeSessionCursor(nc); derr != nil {
			t.Fatalf("服务层产出的游标应可解码: %v", derr)
		}
		cursor = nc
		if pages > 10 {
			t.Fatal("翻页未收敛")
		}
	}
	if pages != 3 {
		t.Fatalf("5 条 × limit=2 应恰好 3 页, got %d", pages)
	}
	want := []string{"p-new", "p-mid", "p-tie-b", "p-tie-a", "p-old"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("服务层全序应与 repo 层一致（id 决胜）: pos %d want %s got %s", i, want[i], got[i])
		}
	}
}
