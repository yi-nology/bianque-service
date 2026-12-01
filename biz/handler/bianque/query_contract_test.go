// query_contract_test.go — 批B4 裸 Query 收编的端点级契约钉（真 hertz 路由 + 隔离内存库）。
//
// 三个定参器（parseSessionEventsQuery / parseReportView / parseOverviewDays）接线前
// 本用例必红——**行为红而非编译红**：用例只走线缆断言、不直接引用定参器符号（真路由
// +隔离库范式下实现前后测试体不变），红=旧宽容行为不满足新契约（11 个校验子测全 200
// 形态），绿=新行为满足；与 task-B4-report.md 偏差 1 同口径。接线后锁线缆形态：
//  1. events before+after 同传        → 400 + PAGINATION_INVALID_COMBINATION
//  2. events 单传 before / after       → 200（JSON 回填空集也是合法信封）
//  3. events limit / before 非法        → 400 + REQ_INVALID
//  4. view=bad（会话详情 + 案例报告）    → 400 + REQ_INVALID；full/summary 合法
//  5. days=99 / abc / 0（总览）         → 400 + REQ_INVALID；缺省 7，7/14/30 合法
//  6. GET /sessions 信封形 {items,next_cursor} + cursor=garbage 400 + team 空串不过滤
//     （B1 评审 M-2/N6 改派本批补线缆级）
package bianque

import (
	"context"
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// queryFixture 装会话+总览两域的最小 deps 与真路由引擎（errCodeFixture 同款范式）。
// 总览以登录非 admin 身份打（test/overview 包装注入）：creator 过滤路径不触资产/审计面
// （夹具 nil 服务不可达面），洞察面空表返回零值/nil 均合法。
func queryFixture(t *testing.T) (*service.SessionSvc, *gorm.DB, *server.Hertz) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := service.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	overview := service.NewOverviewSvc(db, nil, nil, nil, nil, service.OverviewLLM{})
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Sessions: svc, Overview: overview}

	h := server.New()
	h.GET("/api/v1/sessions", ListSessions)
	h.GET("/api/v1/sessions/:session_id", GetSession)
	h.GET("/api/v1/sessions/:session_id/events", GetSessionEvents)
	h.GET("/api/v1/cases/:case_id/report", GetCaseReport)
	h.GET("/api/v1/test/overview", func(ctx context.Context, c *app.RequestContext) {
		c.Set(bianqueauth.OperatorContextKey, "alice")
		c.Set(bianqueauth.RoleContextKey, bianqueauth.RoleUser)
		GetOverview(ctx, c)
	})
	return svc, db, h
}

// TestQueryParamContract 批B4 定参器契约（Step 1 失败测试先行）。
func TestQueryParamContract(t *testing.T) {
	svc, db, h := queryFixture(t)
	sess := createSess(t, svc, "批B4 query 契约")
	// 报告面 200 路径夹具：终报直出须非空 FinalReport（服务层空=409 尚未生成）。
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Update("final_report", "## 批B4 完整档").Error; err != nil {
		t.Fatalf("seed final_report: %v", err)
	}
	get := func(path string) *ut.ResponseRecorder {
		return ut.PerformRequest(h.Engine, http.MethodGet, path, nil)
	}

	// ── 1. events before+after 互斥（PAGINATION_INVALID_COMBINATION 真站点）──
	t.Run("events_before_after_mutex_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/sessions/"+sess.SessionID+"/events?format=json&before=10&after=5"),
			http.StatusBadRequest, errcode.PaginationInvalidCombination, -1)
	})

	// ── 2. 单传游标 / 缺省 → 200（data 为数组信封）──
	for _, tc := range []struct{ name, qs string }{
		{"events_before_only_200", "?format=json&before=10"},
		{"events_after_only_200", "?format=json&after=5"},
		{"events_default_200", "?format=json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get("/api/v1/sessions/" + sess.SessionID + "/events" + tc.qs)
			if w.Code != http.StatusOK {
				t.Fatalf("%s 应 200，实得 %d: %s", tc.qs, w.Code, w.Body.String())
			}
			env := decodeEnvelope(t, w.Body.Bytes())
			if _, ok := env["data"].([]any); !ok {
				t.Fatalf("events 回填 data 应为数组: %#v", env["data"])
			}
		})
	}

	// ── 3. limit / before 非法 → 400 + REQ_INVALID ──
	for _, tc := range []struct{ name, qs string }{
		{"events_limit_zero_400", "?format=json&limit=0"},
		{"events_limit_over_400", "?format=json&limit=9999"},
		{"events_limit_nan_400", "?format=json&limit=abc"},
		{"events_before_zero_400", "?format=json&before=0"},
		{"events_before_nan_400", "?format=json&before=abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertCodedWire(t, get("/api/v1/sessions/"+sess.SessionID+"/events"+tc.qs),
				http.StatusBadRequest, errcode.ReqInvalid, -1)
		})
	}

	// ── 4. view 档位（详情 + 报告两站点）──
	t.Run("session_view_bad_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/sessions/"+sess.SessionID+"?view=bad"),
			http.StatusBadRequest, errcode.ReqInvalid, -1)
	})
	for _, v := range []string{"summary", "full", ""} {
		w := get("/api/v1/sessions/" + sess.SessionID + "?view=" + v)
		if w.Code != http.StatusOK {
			t.Fatalf("view=%q 应 200，实得 %d: %s", v, w.Code, w.Body.String())
		}
	}
	t.Run("report_view_bad_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/cases/"+sess.CaseID+"/report?view=bad"),
			http.StatusBadRequest, errcode.ReqInvalid, -1)
	})
	for _, v := range []string{"summary", "full"} {
		w := get("/api/v1/cases/" + sess.CaseID + "/report?view=" + v)
		if w.Code != http.StatusOK {
			t.Fatalf("report view=%q 应 200，实得 %d: %s", v, w.Code, w.Body.String())
		}
		if string(w.Body.Bytes()) != "## 批B4 完整档" {
			t.Fatalf("report body 应为完整档 markdown，实得 %q", string(w.Body.Bytes()))
		}
	}

	// ── 5. days 档位（总览；非法 400 + REQ_INVALID，缺省 7，7/14/30 合法回显）──
	for _, tc := range []struct{ name, qs string }{
		{"overview_days_99_400", "?days=99"},
		{"overview_days_zero_400", "?days=0"},
		{"overview_days_nan_400", "?days=abc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertCodedWire(t, get("/api/v1/test/overview"+tc.qs),
				http.StatusBadRequest, errcode.ReqInvalid, -1)
		})
	}
	for _, tc := range []struct {
		name, qs string
		want     float64
	}{
		{"overview_days_default_7", "", 7},
		{"overview_days_7", "?days=7", 7},
		{"overview_days_14", "?days=14", 14},
		{"overview_days_30", "?days=30", 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := get("/api/v1/test/overview" + tc.qs)
			if w.Code != http.StatusOK {
				t.Fatalf("days=%q 应 200，实得 %d: %s", tc.qs, w.Code, w.Body.String())
			}
			env := decodeEnvelope(t, w.Body.Bytes())
			data, ok := env["data"].(map[string]any)
			if !ok {
				t.Fatalf("overview data 应为对象: %#v", env["data"])
			}
			if got, _ := data["window_days"].(float64); got != tc.want {
				t.Fatalf("window_days = %v, want %v: %#v", data["window_days"], tc.want, data)
			}
		})
	}

	// ── 6. GET /sessions 线缆级（B1 评审 M-2/N6 改派）──
	t.Run("sessions_list_envelope_200", func(t *testing.T) {
		createSess(t, svc, "批B4 列表第二行") // 两行数据才有非空游标可言
		w := get("/api/v1/sessions?limit=1")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /sessions 应 200，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("sessions data 应为对象: %#v", env["data"])
		}
		items, ok := data["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("limit=1 应返回恰 1 条 items: %#v", data["items"])
		}
		if nc, _ := data["next_cursor"].(string); nc == "" {
			t.Fatalf("两行数据 limit=1 的 next_cursor 应非空: %#v", data)
		}
	})
	t.Run("sessions_cursor_garbage_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/sessions?cursor=garbage"),
			http.StatusBadRequest, errcode.ReqInvalid, -1)
	})
	t.Run("sessions_team_empty_no_filter", func(t *testing.T) {
		w := get("/api/v1/sessions?team=") // 空串=不过滤，与非空列表同形
		if w.Code != http.StatusOK {
			t.Fatalf("GET /sessions?team= 应 200，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		data := env["data"].(map[string]any)
		items, _ := data["items"].([]any)
		if len(items) < 2 {
			t.Fatalf("team= 空串不过滤应见全部会话: %#v", data)
		}
	})
}
