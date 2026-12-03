// repo_event_kinds_test.go —— 事件查询帧类型下推（WHERE type IN）的 repo 级语义钉
// （批740，C1 评审 I-1 清偿）。
//
// # 这个门禁拦什么
//
// frames=report 此前是「取页后过滤」（handler 层）：密集单类型带（数百行连续
// text_delta）把白名单帧整体挤出取页窗口——before= 翻页遇带空页假放尽、after= 续传
// 恒空且游标无法越带。repo 级下推后取页即在类型子集上执行，本用例钉住四条判据：
//
//  1. kinds 非空 ⇒ 只回 kinds 内类型（密集带被 SQL 侧收窄，不占窗口额度）；
//  2. kinds nil/空集 ⇒ 与无参 ListEvents(ListEventsBefore) 全等（缺省全量零回归）；
//  3. ListEventsKindsBefore 的 DESC 取尾在**子集**上执行（每页必含 kinds 内帧，
//     游标跨密集带推进到收齐全集）；
//  4. ListEventsKinds 的 after 续传越过密集带即达带后帧（恒空根因除）。
//
// 变异验证：
//   - 下推条件丢失（len(kinds)>0 不加 WHERE）→ 判据 1/3/4 红；
//   - 空集误加 WHERE type IN () → 判据 2 红（空结果≠全量）；
//   - Before 退化成 ASC+Limit（取到最早 N 条）→ 判据 3 红。
package repo

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

// reportKindsFixture 白名单四帧字面量表（与 engine/events 白名单独立同表——repo 不
// import engine/events（repo-no-upward），测试同样以字面量互证）。
var reportKindsFixture = []string{"turn_started", "report_delta", "step_finished", "turn_ended"}

// seedDenseBandRepo 密集带夹具：turn_started | band | report_delta | band |
// step_finished | band | turn_ended（每段 band 行 text_delta），返回四帧 id。
func seedDenseBandRepo(t *testing.T, db *gorm.DB, sessionID string, band int) map[string]uint64 {
	t.Helper()
	anchor := map[string]uint64{}
	base := time.Now()
	seq := 0
	seed := func(typ string, n int) {
		for i := 0; i < n; i++ {
			seq++
			e := seedEvent(t, db, sessionID, typ, base.Add(time.Duration(seq)*time.Second))
			if n == 1 {
				anchor[typ] = e.ID
			}
		}
	}
	seed("turn_started", 1)
	seed("text_delta", band)
	seed("report_delta", 1)
	seed("text_delta", band)
	seed("step_finished", 1)
	seed("text_delta", band)
	seed("turn_ended", 1)
	return anchor
}

func TestListEventsKindsPushdown(t *testing.T) {
	db, ctx := repoFixture(t)
	const sess = "pushdown-sess"
	anchor := seedDenseBandRepo(t, db, sess, 20)

	// ── 判据 1：kinds 非空 ⇒ 只回白名单类型（密集带不占窗口额度）──
	got, err := ListEventsKinds(ctx, db, sess, 0, 100, reportKindsFixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("下推应只回白名单四帧，实得 %d 条: %+v", len(got), got)
	}
	for _, e := range got {
		in := false
		for _, k := range reportKindsFixture {
			if e.Type == k {
				in = true
			}
		}
		if !in {
			t.Fatalf("下推结果混入白名单外帧 %q: %+v", e.Type, got)
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("下推结果应 ASC: %+v", got)
		}
	}

	// ── 判据 2：kinds nil / 空集 ⇒ 与无参全量查询全等（缺省语义零回归）──
	full, err := ListEvents(ctx, db, sess, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, kinds := range [][]string{nil, {}} {
		got, err := ListEventsKinds(ctx, db, sess, 0, 100, kinds)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(full) {
			t.Fatalf("kinds=%v 应与全量等价: got %d want %d", kinds, len(got), len(full))
		}
		for i := range got {
			if got[i].ID != full[i].ID {
				t.Fatalf("kinds=%v 应逐行等价: got[%d].ID=%d want %d", kinds, i, got[i].ID, full[i].ID)
			}
		}
	}

	// ── 判据 3：Before 下推 DESC 取尾在子集上执行——limit=2 逐页步进，每页必含
	//    白名单帧，从会话尾部游标走完全集 ──
	seen := map[string]bool{}
	cursor := anchor["turn_ended"] + 1 // before 是排他上界；从尾帧后起翻
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatalf("Before 下推未在界内放尽（游标被密集带卡死？）cursor=%d", cursor)
		}
		got, err := ListEventsKindsBefore(ctx, db, sess, cursor, 2, reportKindsFixture)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 {
			break // 放尽：页计数在子集上，空页=其后确无白名单帧
		}
		first := got[0].ID
		for _, e := range got {
			in := false
			for _, k := range reportKindsFixture {
				if e.Type == k {
					in = true
				}
			}
			if !in {
				t.Fatalf("Before 下推混入白名单外帧 %q: %+v", e.Type, got)
			}
			seen[e.Type] = true
			if e.ID < first {
				first = e.ID
			}
		}
		if first >= cursor {
			t.Fatalf("Before 下推游标未前进: cursor=%d page=%+v", cursor, got)
		}
		cursor = first
	}
	if len(seen) != 4 {
		t.Fatalf("Before 下推应收齐白名单四帧（密集带假放尽根因）: %v", seen)
	}

	// ── 判据 4：after 续传越过密集带——游标落 report_delta，其后隔一段 band 行
	//    text_delta 才有 step_finished/turn_ended，下推后首页即达带后帧 ──
	got, err = ListEventsKinds(ctx, db, sess, anchor["report_delta"], 2, reportKindsFixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Type != "step_finished" {
		t.Fatalf("after 续传应越过密集带抵达 step_finished: %+v", got)
	}
}

// TestListEventsKindsBeforeTakesNewestOfKinds 判据 3 的补强钉：kinds 子集上 DESC 取尾
// ——limit 内取的是**最近**的 kinds 帧（不是最早 N 条），且 ASC 返回（线序契约同
// ListEventsByType）。
func TestListEventsKindsBeforeTakesNewestOfKinds(t *testing.T) {
	db, ctx := repoFixture(t)
	const sess = "pushdown-newest"
	anchor := seedDenseBandRepo(t, db, sess, 5)
	got, err := ListEventsKindsBefore(ctx, db, sess, anchor["turn_ended"]+1, 2, reportKindsFixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("limit=2 应生效: %+v", got)
	}
	// 最近的两个白名单帧 = step_finished 与 turn_ended，ASC 返回
	if got[0].Type != "step_finished" || got[1].Type != "turn_ended" {
		t.Fatalf("应取子集内最近两帧（DESC 取尾再反转）: %+v", got)
	}
	if got[0].ID >= got[1].ID {
		t.Fatalf("返回序应 ASC: %+v", got)
	}
}
