// trace_test.go —— 会话 Trace 诊断端点钉（批713）。
//
// 四态：未装配 503 / 无 token 401 / 会话不存在 404 / 有会话无观测 found:false /
// 有观测八问答满。夹具与 extapi_test 同构（内存 SQLite + 真 service 层），
// 差别只在 Config.Trace 注入。
package extapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-runtime/agentloop"
	"github.com/yi-nology/goagent-runtime/trace"
)

// newTraceFixture 同 newFixture 形态，差别=Config.Trace 注入投影器。
func newTraceFixture(t *testing.T, tc *trace.Collector) (*Server, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.Event{}, &model.CaseStep{}, &model.ChainTemplate{}, &model.MemoryAtom{},
		&model.MemorySubjectPage{}); err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New()
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: bus,
		Chains: map[string]*agents.ChainDef{
			chainSlug: {Slug: chainSlug, Name: "测试链"},
		}})
	sessions := service.NewSessionSvc(db, sched, nil)
	chains := service.NewChainSvc(db, bus, sessions)
	return New(sessions, chains, eventbus.NewHub(), db, Config{Token: "tok-1", Trace: tc}), db
}

// seedSession 直插一条会话行（端点只判存在性，不走引擎）。
func seedSession(t *testing.T, db *gorm.DB, id string) {
	t.Helper()
	if err := db.Create(&model.Session{SessionID: id, Status: model.SessionCreated}).Error; err != nil {
		t.Fatal(err)
	}
}

// TestTraceEndpoint四态：未装配 503 / 无 token 401 / 不存在 404 /
// 存在无观测 found:false / 有观测八问答满。
func TestTraceEndpoint(t *testing.T) {
	// ① 未装配 → 503（不猜数据）。
	unbuilt, _ := newTraceFixture(t, nil)
	if rec := do(t, unbuilt, http.MethodGet, "/v1/runs/sess-x/trace", "tok-1", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未装配应 503，得 %d（%s）", rec.Code, rec.Body.String())
	}

	c := trace.NewCollector()
	s, db := newTraceFixture(t, c)

	// ② 无 token → 401（走 Handler 外层 Bearer，与全族一致）。
	if rec := do(t, s, http.MethodGet, "/v1/runs/sess-x/trace", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("无 token 应 401，得 %d", rec.Code)
	}

	// ③ 会话不存在 → 404（DB 面判定，读模型无数据 ≠ 会话不存在）。
	if rec := do(t, s, http.MethodGet, "/v1/runs/sess-none/trace", "tok-1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在应 404，得 %d（%s）", rec.Code, rec.Body.String())
	}

	// ④ 存在但无观测 → 200 found:false（进程重启/无 loop 事件的如实形态）。
	seedSession(t, db, "sess-empty")
	rec := do(t, s, http.MethodGet, "/v1/runs/sess-empty/trace", "tok-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("存在无观测应 200，得 %d（%s）", rec.Code, rec.Body.String())
	}
	var empty traceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Found || empty.RunCount != 0 {
		t.Fatalf("found=%v run_count=%d want false/0", empty.Found, empty.RunCount)
	}

	// ⑤ 有观测 → 八问答满。
	seedSession(t, db, "sess-full")
	c.Handle(eventbus.Event{SessionID: "sess-full", Type: agentloop.EventRoundStart,
		Payload: map[string]any{"run_id": "r1", "round": 1}})
	c.Handle(eventbus.Event{SessionID: "sess-full", Type: agentloop.EventToolCall,
		Payload: map[string]any{"run_id": "r1", "call_id": "c1", "tool": "exec"}})
	c.Handle(eventbus.Event{SessionID: "sess-full", Type: agentloop.EventToolResult,
		Payload: map[string]any{"run_id": "r1", "call_id": "c1", "outcome": "applied"}})
	c.Handle(eventbus.Event{SessionID: "sess-full", Type: agentloop.EventSessionState,
		Payload: map[string]any{"run_id": "r1", "status": "failed", "error": "disk full"}})

	rec = do(t, s, http.MethodGet, "/v1/runs/sess-full/trace", "tok-1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("有观测应 200，得 %d（%s）", rec.Code, rec.Body.String())
	}
	var full traceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &full); err != nil {
		t.Fatal(err)
	}
	if !full.Found || full.RunCount != 1 {
		t.Fatalf("found=%v run_count=%d want true/1", full.Found, full.RunCount)
	}
	if full.TerminalFailure != "disk full" {
		t.Fatalf("terminal_failure=%q want disk full", full.TerminalFailure)
	}
	if len(full.Failures) != 1 {
		t.Fatalf("failures=%d want 1", len(full.Failures))
	}
	if full.SlowestToolCall == nil || full.SlowestToolCall.Tool != "exec" {
		t.Fatalf("slowest_tool_call=%+v want exec", full.SlowestToolCall)
	}
	if len(full.Runs) != 1 || len(full.Runs[0].Turns) != 1 {
		t.Fatalf("runs/turns=%d/%d want 1/1", len(full.Runs), len(full.Runs[0].Turns))
	}
}
