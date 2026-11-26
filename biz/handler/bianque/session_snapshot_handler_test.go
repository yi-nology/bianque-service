package bianque

// 会话首屏快照的 handler 契约（P2）：/snapshot 与 GET /sessions/:id 的 session 字段
// **必须逐字段相等**——两处都走 buildSessionView 单源，本用例钉的就是「别再长出第二份
// 装配」（复制必然漂移；P1 已吃过「两处生产点文案不一致＝至少一处漏判」的亏）。
//
// 同时钉 P2 硬验收项：**零事件回放时审批卡仍可见**——审批来自关系型事实
// （bq_approval.session_id），不是从事件流重建，所以本用例**不喂任何
// approval_requested 事件**，快照里仍须有审批。

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"github.com/oagentkit/goagent-kernel/eventbus"
)

// snapshotFixture 装一个只含会话面的 deps（其余字段保持零值：两个端点都只用 Sessions），
// 返回 svc、库与「按路径发 GET」的取数器（不判定状态码，交给各用例断言）。
func snapshotFixture(t *testing.T) (*service.SessionSvc, *gorm.DB, func(path string) *ut.ResponseRecorder) {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.CaseStep{}, &model.Approval{}, &model.Event{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	svc := service.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{DB: db, Sessions: svc}

	h := server.New()
	h.GET("/api/v1/sessions/:session_id", GetSession)
	h.GET("/api/v1/sessions/:session_id/snapshot", GetSessionSnapshot)
	return svc, db, func(path string) *ut.ResponseRecorder {
		return ut.PerformRequest(h.Engine, http.MethodGet, path, nil)
	}
}

// okData 断言 200 + code=0，并取 data 段。
func okData(t *testing.T, w *ut.ResponseRecorder, path string) map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s 应 200，实得 %d: %s", path, w.Code, w.Body.String())
	}
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s 响应不是 JSON 封套: %v %s", path, err, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("%s 业务码应 0，实得 %d", path, env.Code)
	}
	return env.Data
}

// 判据 1：session/steps 与详情端点逐字段相等；判据 2：审批直出（零事件回放）。
func TestSessionSnapshotMatchesDetail(t *testing.T) {
	svc, db, get := snapshotFixture(t)
	ctx := context.Background()
	sess, err := svc.Create(ctx, "incident", "首屏快照", "h1", "", "", "", "", "alice", identity.Viewer{Identity: "alice"})
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if err := repo.CreateStep(ctx, db, &model.CaseStep{
		CaseID: sess.CaseID, SessionID: sess.SessionID, Seq: 1, StepType: "plan", Status: "succeeded",
	}); err != nil {
		t.Fatalf("落环节: %v", err)
	}
	if err := repo.CreateApproval(ctx, db, &model.Approval{
		ApprovalID: "ap-own", SessionID: sess.SessionID, CaseID: sess.CaseID, PlanHash: "plan-own",
		RequestType: "kill", Status: model.ApprovalPending, CreatedBy: "alice",
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("落审批: %v", err)
	}
	// 会话侧字段单独置值：DeepEqual 只能证明「两个端点一致」，**证不出 builder 有没有
	// 少填字段**（少填时两边一起少填，照样相等）。所以这几个字段必须做绝对断言。
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).Updates(map[string]any{
		"conv_mode":        "plan",
		"pending_question": "要现在执行吗？",
		"pending_options":  `[{"label":"是","target":"执行"}]`,
	}).Error; err != nil {
		t.Fatalf("置会话字段: %v", err)
	}
	ev := &model.Event{SessionID: sess.SessionID, Type: "step_started", Level: "info", Payload: repo.MustPayload(nil)}
	if err := repo.InsertEvent(ctx, db, ev); err != nil {
		t.Fatalf("落事件: %v", err)
	}

	detail := okData(t, get("/api/v1/sessions/"+sess.SessionID), "detail")
	snap := okData(t, get("/api/v1/sessions/"+sess.SessionID+"/snapshot"), "snapshot")

	if !reflect.DeepEqual(detail["session"], snap["session"]) {
		dj, _ := json.Marshal(detail["session"])
		sj, _ := json.Marshal(snap["session"])
		t.Fatalf("快照 session 与详情不一致（必须同源）:\n detail=%s\n    snap=%s", dj, sj)
	}
	if !reflect.DeepEqual(detail["steps"], snap["steps"]) {
		t.Fatalf("快照 steps 与详情不一致: %#v vs %#v", detail["steps"], snap["steps"])
	}

	// builder 的绝对判据：少填任一字段都必须红（否则「两边一致」是假绿）。
	for field, want := range map[string]any{
		"conv_mode":        "plan",
		"pending_question": "要现在执行吗？",
		"pending_options":  `[{"label":"是","target":"执行"}]`,
	} {
		if got := snap["session"].(map[string]any)[field]; got != want {
			t.Fatalf("快照 session 少填/填错 %s: got=%v want=%v", field, got, want)
		}
	}

	apps, ok := snap["approvals"].([]any)
	if !ok || len(apps) != 1 {
		t.Fatalf("快照应直出 1 张审批卡（不依赖事件回放）: %#v", snap["approvals"])
	}
	if got := apps[0].(map[string]any)["approval_id"]; got != "ap-own" {
		t.Fatalf("审批卡 id 错: %v", got)
	}
	if got := snap["last_event_id"]; got != float64(ev.ID) {
		t.Fatalf("游标应为本会话最大事件 id: got=%v want=%d", got, ev.ID)
	}
}

// 判据 3：不存在的会话 ⇒ 与详情端点**同一错误形态**（前端 404 分支不变）。
func TestSessionSnapshotMissingSessionSameError(t *testing.T) {
	_, _, get := snapshotFixture(t)
	dw := get("/api/v1/sessions/s-absent")
	sw := get("/api/v1/sessions/s-absent/snapshot")
	if sw.Code != dw.Code {
		t.Fatalf("错误状态码应一致: snapshot=%d detail=%d", sw.Code, dw.Code)
	}
	if sw.Code == http.StatusOK {
		t.Fatal("不存在的会话不应 200")
	}
	if sw.Body.String() != dw.Body.String() {
		t.Fatalf("错误体应一致（同一 mw.Fail 出口）:\n snapshot=%s\n   detail=%s", sw.Body.String(), dw.Body.String())
	}
}
