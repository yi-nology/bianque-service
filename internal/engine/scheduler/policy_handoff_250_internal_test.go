package scheduler

// 批次二百五十 plan 档执行出口单测（spec 2026-10-09-dialog-zcode-alignment §1）：
// 构式判定/交接接管三态/切档原子落库留痕。治理管线本体（planAndApprove）由链路与
// e2e 覆盖，此处钉判定与切档面——「测试绿≠契约守住」纪律的反面教材是判定面恰恰
// 最容易只靠 e2e 兜。

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/generalist"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func planHandoffDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestPlanHandoffPhrase 新构式判定：「按计划执行」在清单内，普通句不在。
func TestPlanHandoffPhrase(t *testing.T) {
	if !generalist.IsAdviceHandoffConfirm("按计划执行：已认可该方案，请转入执行并提交审批") {
		t.Fatal("「按计划执行」应判定为交接确认")
	}
	if generalist.IsAdviceHandoffConfirm("这个计划看起来不错，讲讲第三步") {
		t.Fatal("普通提及计划不应判定为交接确认")
	}
}

// TestAdviceHandoffDecisionPlanGate 三态：plan+底稿接管（带「计划执行交接」留痕）/
// confirm 且无通用顾问环节不接管 / plan 无底稿不接管。
func TestAdviceHandoffDecisionPlanGate(t *testing.T) {
	db := planHandoffDB(t)
	s := New(contract.Deps{DB: db, Bus: eventbus.New()})
	db.Create(&model.Session{SessionID: "s-plan", CaseID: "c1", PolicyMode: "plan", FinalReportJSON: `{"summary":"方案已认可待执行"}`})
	db.Create(&model.Session{SessionID: "s-confirm", CaseID: "c1", PolicyMode: "confirm", FinalReportJSON: `{}`})
	db.Create(&model.Session{SessionID: "s-nobase", CaseID: "c1", PolicyMode: "plan"})

	dec := s.Generalist().AdviceHandoffDecision(t.Context(), &model.Session{SessionID: "s-plan", PolicyMode: "plan"}, "按计划执行")
	if dec.Target != contract.TargetGeneralist || dec.Source != "handoff" {
		t.Fatalf("plan 档+底稿应接管交接: %+v", dec)
	}
	if len(dec.Trace) == 0 || dec.Trace[0].Label != "计划执行交接" {
		t.Fatalf("plan 档交接应显形「计划执行交接」留痕: %+v", dec.Trace)
	}
	if d := s.Generalist().AdviceHandoffDecision(t.Context(), &model.Session{SessionID: "s-confirm", PolicyMode: "confirm"}, "按计划执行"); d.Target != "" {
		t.Fatalf("非 plan 档且无通用顾问环节不应接管: %+v", d)
	}
	if d := s.Generalist().AdviceHandoffDecision(t.Context(), &model.Session{SessionID: "s-nobase", PolicyMode: "plan"}, "按计划执行"); d.Target != "" {
		t.Fatalf("plan 档空底稿不应接管: %+v", d)
	}
}

// TestSwitchPlanToConfirm 切档原子面：落库+内存行同步+审计留痕；非 plan 幂等零副作用。
func TestSwitchPlanToConfirm(t *testing.T) {
	db := planHandoffDB(t)
	s := New(contract.Deps{DB: db, Bus: eventbus.New()})
	db.Create(&model.Session{SessionID: "s1", CaseID: "c1", PolicyMode: "plan"})

	// 切档是通用顾问簇的**簇内私有方法**（不进 contract.Generalist 窄接口——窄接口只按
	// 真实跨簇调用面收敛），故此处取具体实现来钉它。
	g := s.generalistImpl()

	sess, err := repo.GetSession(t.Context(), db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SwitchPlanToConfirm(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	if sess.PolicyMode != "confirm" {
		t.Fatalf("内存行应同步为 confirm: %q", sess.PolicyMode)
	}
	fresh, err := repo.GetSession(t.Context(), db, "s1")
	if err != nil || fresh.PolicyMode != "confirm" {
		t.Fatalf("落库应切为 confirm: %+v err=%v", fresh, err)
	}
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "s1", eventbus.EventOperationAudited).Find(&evs)
	if len(evs) != 1 || !strings.Contains(string(evs[0].Payload), "policy_mode_switch") {
		t.Fatalf("切档应落一条 policy_mode_switch 审计事件: %+v", evs)
	}
	// 幂等：非 plan 档再调，不落库不追加事件。
	if err := g.SwitchPlanToConfirm(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	var evs2 []model.Event
	db.Where("session_id = ? AND type = ?", "s1", eventbus.EventOperationAudited).Find(&evs2)
	if len(evs2) != 1 {
		t.Fatalf("非 plan 档切档应零事件（幂等）: %d 条", len(evs2))
	}
}
