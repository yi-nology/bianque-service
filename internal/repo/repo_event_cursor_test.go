package repo

// 事件聚合（append-only）的行为判定（覆盖率补齐批次）：
//
// 钉的是**游标语义与审计口径**：
//  1. MaxEventID：空表 ⇒ 0（SSE 全局尾随游标初始化）；有行 ⇒ 全表最大 id；
//  2. ListEventsGtID：id>after 的全局尾随，id 升序，limit 生效；
//  3. ListEventsByType：**DESC 取尾再反转成 ASC**（ASC+Limit 只会拿到最早的 N 条）；
//  4. ListAuditEvents：type 前缀走 LIKE+ESCAPE（前缀含 % 按字面量匹配）；前缀为空 ⇒
//     按**会话流水类型黑名单**排除（系统审计不混入会话流水，避免审计页刷屏）；
//     id 倒序；limit/offset 走回落型钳制；
//  5. LastEventAt：无事件 ⇒ 零值；有事件 ⇒ 最近事件时间（sqlite 侧聚合返回字符串，
//     解析失败会静默跳过搁浅会话——实弹 2026-09-10 的根因面）。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedEvent(t *testing.T, db *gorm.DB, sessionID, typ string, createdAt time.Time) *model.Event {
	t.Helper()
	e := &model.Event{SessionID: sessionID, Type: typ, Level: "info", Payload: MustPayload(nil), CreatedAt: createdAt}
	if err := InsertEvent(t.Context(), db, e); err != nil {
		t.Fatalf("落事件失败: %v", err)
	}
	return e
}

// 判据 1：MaxEventID —— 空表 0，有行取最大 id。
func TestMaxEventID(t *testing.T) {
	db, ctx := repoFixture(t)
	n, err := MaxEventID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("空表应返 0: %d", n)
	}
	base := time.Now()
	e1 := seedEvent(t, db, "s1", "a", base)
	e2 := seedEvent(t, db, "s1", "b", base.Add(time.Second))
	n, err = MaxEventID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if n != e2.ID || n <= e1.ID {
		t.Fatalf("应取全表最大 id: %d（e1=%d e2=%d）", n, e1.ID, e2.ID)
	}
}

// 判据 2：全局 ID 尾随（id>after，id 升序，limit 生效）。
func TestListEventsGtID(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	var ids []uint64
	for i := 0; i < 3; i++ {
		e := seedEvent(t, db, "s1", "a", base.Add(time.Duration(i)*time.Second))
		ids = append(ids, e.ID)
	}
	all, err := ListEventsGtID(ctx, db, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("应返 3 条: %d", len(all))
	}
	if all[0].ID != ids[0] || all[2].ID != ids[2] {
		t.Fatalf("应按 id 升序: %+v", all)
	}
	tail, err := ListEventsGtID(ctx, db, ids[0], 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 2 || tail[0].ID != ids[1] {
		t.Fatalf("游标应只取 id>after: %+v", tail)
	}
	lim, err := ListEventsGtID(ctx, db, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(lim) != 2 {
		t.Fatalf("limit 应生效: %d", len(lim))
	}
}

// 判据 3：ListEventsByType —— DESC 取尾再反转成 ASC（取**最近** N 条且按 ASC 返回）。
func TestListEventsByTypeTakesNewestReversed(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	var ids []uint64
	for i := 0; i < 5; i++ {
		e := seedEvent(t, db, "s1", "user_input", base.Add(time.Duration(i)*time.Second))
		ids = append(ids, e.ID)
	}
	seedEvent(t, db, "s1", "other", base)

	got, err := ListEventsByType(ctx, db, "s1", "user_input", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("limit 应生效: %d", len(got))
	}
	// 取的是最近 3 条（id 倒序取尾），但**按 ASC 返回**
	if got[0].ID != ids[2] || got[2].ID != ids[4] {
		t.Fatalf("应取最近 N 条并按 ASC 返回: %+v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("返回序应为 ASC: %+v", got)
		}
	}
}

// 判据 4：系统审计分页——前缀过滤 / 黑名单排除 / id 倒序 / 钳制。
func TestListAuditEventsScopeAndClamps(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedEvent(t, db, "s1", "credential_created", base)
	seedEvent(t, db, "s1", "credential_rotated", base.Add(time.Second))
	seedEvent(t, db, "s1", "automation_fired", base.Add(2*time.Second))
	seedEvent(t, db, "s1", "user_input", base.Add(3*time.Second))
	seedEvent(t, db, "s1", "session_created", base.Add(4*time.Second))

	// 前缀过滤
	prefixed, err := ListAuditEvents(ctx, db, "credential_", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(prefixed) != 2 {
		t.Fatalf("前缀过滤应返 2 条: %d", len(prefixed))
	}
	// 前缀里的 % 按字面量匹配（不得命中全部）
	literal, err := ListAuditEvents(ctx, db, "%", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(literal) != 0 {
		t.Fatalf("前缀中的 %% 应按字面量匹配: %d 条", len(literal))
	}
	// 空前缀 ⇒ 按会话流水类型黑名单排除
	sys, err := ListAuditEvents(ctx, db, "", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sys) != 3 {
		t.Fatalf("空前缀应排除会话流水族后剩 3 条: %d", len(sys))
	}
	for _, e := range sys {
		if e.Type == "user_input" || e.Type == "session_created" {
			t.Fatalf("会话流水族不得混入系统审计: %s", e.Type)
		}
	}
	// id 倒序
	if sys[0].ID <= sys[2].ID {
		t.Fatalf("系统审计应按 id 倒序: %+v", sys)
	}
	// 钳制：非正 limit ⇒ 50；负 offset ⇒ 0
	def, err := ListAuditEvents(ctx, db, "", 0, -5)
	if err != nil {
		t.Fatal(err)
	}
	if len(def) != 3 {
		t.Fatalf("非正 limit 应回落 50: %d", len(def))
	}
	off, err := ListAuditEvents(ctx, db, "", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(off) != 1 {
		t.Fatalf("limit/offset 应生效: %d", len(off))
	}
}

// 判据 5：LastEventAt —— 无事件零值；有事件取最近时间。
func TestLastEventAt(t *testing.T) {
	db, ctx := repoFixture(t)
	zero, err := LastEventAt(ctx, db, "s-empty")
	if err != nil {
		t.Fatal(err)
	}
	if !zero.IsZero() {
		t.Fatalf("无事件应返零值: %v", zero)
	}
	base := time.Now().Truncate(time.Second)
	seedEvent(t, db, "s1", "a", base)
	seedEvent(t, db, "s1", "b", base.Add(time.Minute))
	last, err := LastEventAt(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if last.IsZero() {
		t.Fatal("有事件时不得返零值（恢复扫描会永远跳过搁浅会话）")
	}
	if !last.Equal(base.Add(time.Minute)) {
		t.Fatalf("应取最近事件时间: %v（期望 %v）", last, base.Add(time.Minute))
	}
}

// 判据 6：parseEventTime 的解析面与失败面。
func TestParseEventTime(t *testing.T) {
	if _, err := parseEventTime("不是时间"); err == nil {
		t.Fatal("无法解析的时间应报错")
	}
	got, err := parseEventTime("2026-09-10 01:12:09")
	if err != nil {
		t.Fatal(err)
	}
	if got.Year() != 2026 || got.Month() != 9 || got.Day() != 10 {
		t.Fatalf("应解析出日期: %v", got)
	}
	if _, err := parseEventTime("2026-09-10T01:12:09Z"); err != nil {
		t.Fatalf("RFC3339 应可解析: %v", err)
	}
	// GORM/glebarez 的**实写 wire 形态**（带纳秒+偏移）——layout 列表首项存在的唯一
	// 理由。断言到瞬间值而不只判 err：偏移量被忽略或该项丢失都会在这里露出来。
	got, err = parseEventTime("2026-09-10 01:12:09.79612+08:00")
	if err != nil {
		t.Fatalf("GORM 带偏移形态应可解析: %v", err)
	}
	if want := time.Date(2026, 9, 9, 17, 12, 9, 796120000, time.UTC); !got.UTC().Equal(want) {
		t.Fatalf("应遵守偏移量: got %v want %v", got.UTC(), want)
	}
}
