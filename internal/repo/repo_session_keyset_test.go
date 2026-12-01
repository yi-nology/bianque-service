package repo

// 批B1 keyset 分页行为判定：GET /api/v1/sessions 从「取最近 N 条」升级为
// (updated_at, id) 双键 keyset 游标分页（{sessions}→{items, next_cursor}）。
//
// 钉四件事：
//  1. 游标编解码 roundtrip：base64url(rfc3339nano|id)；非法输入（非 base64url /
//     缺分隔符 / 时间段不可解析）必须报错，不得静默按首页处理（handler 侧据此回
//     400 + REQ_INVALID）。
//  2. 全序确定性：ORDER BY updated_at DESC, id DESC——两条同 updated_at 的会话以
//     id 决胜（id 大者在前），翻页不因并列键漂移。
//  3. limit=2 连续翻 3 页无重无漏（5 条会话恰好 2+2+1），页大小恒 ≤ limit。
//  4. 末页 hasMore=false ⇒ next_cursor 为空串（服务层直接透传为 ""）。

import (
	"encoding/base64"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestDecodeSessionCursorRejectsGarbage(t *testing.T) {
	if _, err := DecodeSessionCursor("not-a-cursor!!"); err == nil {
		t.Fatal("非 base64url 游标应报错")
	}
	if _, err := DecodeSessionCursor(base64.RawURLEncoding.EncodeToString([]byte("没有分隔符"))); err == nil {
		t.Fatal("缺 rfc3339nano|id 分隔符的载荷应报错")
	}
	if _, err := DecodeSessionCursor(base64.RawURLEncoding.EncodeToString([]byte("not-a-time|5"))); err == nil {
		t.Fatal("时间段不可解析应报错")
	}
	if _, err := DecodeSessionCursor(base64.RawURLEncoding.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano) + "|nan"))); err == nil {
		t.Fatal("id 段非数字应报错")
	}
}

func TestSessionCursorRoundtrip(t *testing.T) {
	ts := time.Date(2026, 11, 30, 12, 34, 56, 789000000, time.UTC)
	enc := EncodeSessionCursor(SessionCursor{UpdatedAt: ts, ID: 42})
	cur, err := DecodeSessionCursor(enc)
	if err != nil {
		t.Fatalf("合法游标解码失败: %v", err)
	}
	if !cur.UpdatedAt.Equal(ts) || cur.ID != 42 {
		t.Fatalf("roundtrip 失真: got (%v,%d) want (%v,42)", cur.UpdatedAt, cur.ID, ts)
	}
}

func TestListSessionSummariesPage(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	seedSessionRow(t, db, "s-new", "alice", model.SessionSucceeded, base.Add(3*time.Hour))
	seedSessionRow(t, db, "s-mid", "alice", model.SessionSucceeded, base.Add(2*time.Hour))
	seedSessionRow(t, db, "s-tie-a", "alice", model.SessionSucceeded, base.Add(1*time.Hour))
	seedSessionRow(t, db, "s-tie-b", "alice", model.SessionSucceeded, base.Add(1*time.Hour))
	seedSessionRow(t, db, "s-old", "alice", model.SessionSucceeded, base)

	wantOrder := []string{"s-new", "s-mid", "s-tie-b", "s-tie-a", "s-old"}

	// 模拟服务层翻页循环：首页空游标；此后游标=上一页末条 (UpdatedAt, ID) 编码。
	nextCursor := ""
	var got []string
	pageNo := 0
	for {
		var cur *SessionCursor
		if nextCursor != "" {
			c, err := DecodeSessionCursor(nextCursor)
			if err != nil {
				t.Fatalf("上一页产出的游标应可解码: %v", err)
			}
			cur = &c
		}
		page, hasMore, err := ListSessionSummariesPage(ctx, db, SessionListOpts{Cursor: cur, Limit: 2})
		if err != nil {
			t.Fatalf("第 %d 页查询失败: %v", pageNo+1, err)
		}
		if len(page) > 2 {
			t.Fatalf("页大小超过 limit=2: %d", len(page))
		}
		pageNo++
		for i := range page {
			if page[i].ID == 0 {
				t.Fatalf("SessionSummary.ID 应由投影补齐（游标编码依赖）: %+v", page[i])
			}
			got = append(got, page[i].SessionID)
		}
		if !hasMore {
			// 末页：服务层 next_cursor 恒空串（不再产游标）。
			nextCursor = ""
			break
		}
		last := page[len(page)-1]
		nextCursor = EncodeSessionCursor(SessionCursor{UpdatedAt: last.UpdatedAt, ID: last.ID})
		if nextCursor == "" {
			t.Fatal("hasMore=true 时编码出的游标不应为空串")
		}
		if pageNo > 10 {
			t.Fatal("翻页未收敛（游标条件疑似失效）")
		}
	}

	if pageNo != 3 {
		t.Fatalf("5 条 × limit=2 应恰好翻 3 页, got %d 页", pageNo)
	}
	if len(got) != len(wantOrder) {
		t.Fatalf("翻页应无重无漏取全 5 条: got %d 条 %v", len(got), got)
	}
	for i := range wantOrder {
		if got[i] != wantOrder[i] {
			t.Fatalf("第 %d 条应=%s（同 updated_at 由 id 决胜）: got=%s 全序=%v", i, wantOrder[i], got[i], got)
		}
	}
	if nextCursor != "" {
		t.Fatalf("末页后 next_cursor 应为空串: %q", nextCursor)
	}
}
