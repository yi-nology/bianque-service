// event_frames_pagination_test.go —— frames=report repo 级 WHERE type IN 下推的
// 翻页契约钉（批740，C1 评审 I-1 清偿）。
//
// # 这个门禁拦什么
//
// 取页后过滤形态（批C1 初版）的根因面：密集 text_delta 带（≥limit 行连续过程帧）
// 会把白名单帧整体挤出取页窗口——JSON 两路分页双双失真：
//
//	before= 翻页：某页窗口零白名单帧 → 过滤后空页 → 前端拿不到游标、以为放尽
//	            （假放尽，中段白名单帧永远到不了时间线）；
//	after=  续传：游标落密集带前 → 窗口整段被滤空 → 恒空且游标无法越带。
//
// repo 级下推后，DESC/ASC 取页在白名单子集上执行：每页必含白名单帧、游标跨密集
// 带照常推进、after 续传越带即达。本用例以「三段 30 行 text_delta 密集带夹白名单
// 四帧」的线缆级翻页钉住三断言（limit=2 强制逐帧翻页，带必被跨越）。
//
// 变异验证：
//   - handler 任一路漏传 kind 集合（退回取页后过滤）→ before_walk 空页红 / after 越带红；
//   - repo 下推条件写成取页后内存过滤 → 同上红；
//   - 缺省（无 frames）被误推下 → default_full 子测红（密集带过程帧必须原样在场）。
package bianque

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/common/ut"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// denseBandWalk 步进翻页器：从 before=0（全量尾页）向更早翻，逐页回调。
// 返回按页序收集的全部行。空页即放尽（下推后页计数在白名单子集上，空页=合法放尽）。
type denseBandRow struct {
	ID   uint64 `json:"id"`
	Type string `json:"type"`
}

func denseBandFrames(t *testing.T, body []byte) []denseBandRow {
	t.Helper()
	env := decodeEnvelope(t, body)
	arr, ok := env["data"].([]any)
	if !ok {
		t.Fatalf("events 回填 data 应为数组: %#v", env["data"])
	}
	out := make([]denseBandRow, 0, len(arr))
	for _, r := range arr {
		m, ok := r.(map[string]any)
		if !ok {
			t.Fatalf("回填行应为对象: %#v", r)
		}
		raw, _ := json.Marshal(m)
		var row denseBandRow
		if json.Unmarshal(raw, &row) != nil {
			t.Fatalf("回填行缺 id/type: %s", raw)
		}
		out = append(out, row)
	}
	return out
}

// seedDenseBand 密集带夹具：三段 textDelta 每段密集带夹白名单四帧——
// turn_started | band | report_delta | band | step_finished | band | turn_ended。
// 返回白名单四帧的 id（游标锚点用实际落库 id，不押自增对齐——会话创建可能自带
// session_created 落库）。
func seedDenseBand(t *testing.T, db *gorm.DB, sessionID string, band int) map[string]uint64 {
	t.Helper()
	anchor := map[string]uint64{}
	seed := func(typ string, n int) {
		for i := 0; i < n; i++ {
			e := &model.Event{SessionID: sessionID, Type: typ, Level: "info", Payload: repo.MustPayload(nil)}
			if err := db.Create(e).Error; err != nil {
				t.Fatalf("seed %s#%d: %v", typ, i, err)
			}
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

func TestEventsFramesReportPaginationDenseBand(t *testing.T) {
	svc, db, h := queryFixture(t)
	sess := createSess(t, svc, "批740 密集带翻页下推")
	anchor := seedDenseBand(t, db, sess.SessionID, 30)
	get := func(path string) *ut.ResponseRecorder {
		return ut.PerformRequest(h.Engine, http.MethodGet, path, nil)
	}

	// ── 1. before= 翻页（加载更早，limit=2 逐帧步进）：每页必含白名单帧、游标越带、
	//    界内收齐全集——取页后过滤形态下第二页窗口整段 text_delta → 空页假放尽。
	//    起点游标=尾帧 id+1（before 是排他上界；before=0 走头部页分支，非翻页形态），
	//    模拟前端 store 从会话尾部起逐段「加载更早」──
	t.Run("before_walk_no_false_exhaustion", func(t *testing.T) {
		seen := map[string]bool{}
		cursor := anchor["turn_ended"] + 1
		for pages := 0; ; pages++ {
			if pages > 10 {
				t.Fatalf("before 翻页未在界内放尽（游标被密集带卡死？）cursor=%d seen=%v", cursor, keysOf(seen))
			}
			path := fmt.Sprintf("/api/v1/sessions/%s/events?format=json&frames=report&limit=2", sess.SessionID)
			if cursor > 0 {
				path += fmt.Sprintf("&before=%d", cursor)
			}
			rows := denseBandFrames(t, get(path).Body.Bytes())
			if len(rows) == 0 {
				break // 放尽：下推后页计数在白名单子集上，空页=其后确无白名单帧
			}
			firstID := rows[0].ID
			for _, r := range rows {
				if !denseBandAllowed[r.Type] {
					t.Fatalf("frames=report before 翻页混入白名单外帧 %q（下推失效），实得 %v", r.Type, rows)
				}
				seen[r.Type] = true
				if r.ID < firstID {
					firstID = r.ID
				}
			}
			if firstID >= cursor && cursor > 0 {
				t.Fatalf("before 翻页游标未前进（越带失败）: cursor=%d page=%v", cursor, rows)
			}
			cursor = firstID
		}
		for _, want := range framesReportAllowed {
			if !seen[want] {
				t.Fatalf("before 翻页未收齐白名单帧 %q（密集带假放尽根因未除），实得 %v", want, keysOf(seen))
			}
		}
	})

	// ── 2. after= 续传越带：游标落 report_delta，其后隔一段 30 行 text_delta 密集带
	//    才有 step_finished/turn_ended——取页后过滤形态下窗口（2 行）整段被滤空恒空；
	//    下推后首页即达带后白名单帧 ──
	t.Run("after_resume_crosses_band", func(t *testing.T) {
		path := fmt.Sprintf("/api/v1/sessions/%s/events?format=json&frames=report&limit=2&after=%d",
			sess.SessionID, anchor["report_delta"])
		rows := denseBandFrames(t, get(path).Body.Bytes())
		if len(rows) == 0 {
			t.Fatalf("after= 续传不得恒空（密集带挤窗根因）：after=%d", anchor["report_delta"])
		}
		if len(rows) > 2 {
			t.Fatalf("limit 应生效: %v", rows)
		}
		seen := map[string]bool{}
		for _, r := range rows {
			if !denseBandAllowed[r.Type] {
				t.Fatalf("frames=report after 续传混入白名单外帧 %q: %v", r.Type, rows)
			}
			seen[r.Type] = true
		}
		if !seen["step_finished"] {
			t.Fatalf("after 续传应越过密集带抵达带后白名单帧 step_finished，实得 %v", rows)
		}
		// 续传到尾：其后确无白名单帧 → 空页=合法放尽（下推后页计数在白名单子集上）
		tail := fmt.Sprintf("/api/v1/sessions/%s/events?format=json&frames=report&limit=2&after=%d",
			sess.SessionID, anchor["turn_ended"])
		if rows := denseBandFrames(t, get(tail).Body.Bytes()); len(rows) != 0 {
			t.Fatalf("turn_ended 之后应无白名单帧（放尽）: %v", rows)
		}
	})

	// ── 3. 缺省全量语义零回归：同一游标无 frames 参数 → 密集带过程帧原样在场 ──
	t.Run("default_full_unchanged", func(t *testing.T) {
		path := fmt.Sprintf("/api/v1/sessions/%s/events?format=json&limit=5&after=%d",
			sess.SessionID, anchor["report_delta"])
		rows := denseBandFrames(t, get(path).Body.Bytes())
		if len(rows) == 0 {
			t.Fatal("缺省全量不应为空")
		}
		hasDelta := false
		for _, r := range rows {
			if r.Type == "text_delta" {
				hasDelta = true
			}
		}
		if !hasDelta {
			t.Fatalf("缺省全量应含密集带过程帧 text_delta（无 frames 参数不得加 type 条件）: %v", rows)
		}
	})
}

// denseBandAllowed 白名单四帧字面量表（与 event_frames_test.go 独立同表——线缆级互证）。
var denseBandAllowed = map[string]bool{
	"turn_started": true, "report_delta": true, "step_finished": true, "turn_ended": true,
}
