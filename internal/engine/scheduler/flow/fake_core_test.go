package flow

// 编排簇内部单测的最小宿主替身（fake Core + fake Publisher）。
//
// 纪律：替身只提供「被测函数真正触及」的能力面——触及不到的面给 nil：调用即 panic，
// 等于「这条路径不该被走到」的硬信号（比返回零值更容易发现回归）。
// 事件出口例外：编排面的单测普遍会跑发布路径，给一个**记录型**假发布面
// （不落库、不广播），断言只看返回值与落库副作用。
//
// 裁决面例外：合议裁决要真跑一个 agent 环节（单测要数 LLM 调用次数），
// 故裁决面给**真实**实现——它经同一个替身取编排面（形成自指但不成环：
// 裁决面在调用时才取编排面，构造期不取）。

import (
	"context"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/experts"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/toolgate/policy"
)

// fakeCore 编排簇的最小宿主替身。
type fakeCore struct {
	deps *contract.Deps
	eng  *Engine // 自指：裁决面经它取编排面（构造后才填）
}

func (f *fakeCore) Deps() *contract.Deps               { return f.deps }
func (f *fakeCore) Logf(format string, args ...any)    {}
func (f *fakeCore) LogWarn(format string, args ...any) {}
func (f *fakeCore) Publisher() contract.Publisher      { return fakePublisher{db: f.deps.DB} }

// Adjudicator 裁决面（真实实现——合议要真跑环节）。
func (f *fakeCore) Adjudicator() contract.Adjudicator { return adjudicate.New(f) }

// Flow 编排引擎面（供裁决面取：合议要跑一个 agent 环节）。
func (f *fakeCore) Flow() contract.Flow { return f.eng }

func (f *fakeCore) Dispatcher() contract.Dispatcher { return experts.New(f) }
func (f *fakeCore) Planner() contract.Planner       { return nil }
func (f *fakeCore) Verifier() contract.Verifier     { return nil }

func (f *fakeCore) PressureMonitor() contract.PressureMonitor { return fakePressureMonitor{} }

// ResumePaused 收尾保活（#28）：条件迁移 paused→running。
func (f *fakeCore) ResumePaused(ctx context.Context, sessionID string) bool {
	if f.deps == nil || f.deps.DB == nil {
		return false
	}
	ok, err := repo.UpdateSessionStatus(ctx, f.deps.DB, sessionID, model.SessionPaused, model.SessionRunning)
	return err == nil && ok
}

// SessionStatus 暂停让行判定（#28）：读 DB 真值；未装配 DB 时按 running（不停）。
func (f *fakeCore) SessionStatus(ctx context.Context, sessionID string) (string, error) {
	if f.deps == nil || f.deps.DB == nil {
		return model.SessionRunning, nil
	}
	sess, err := repo.GetSession(ctx, f.deps.DB, sessionID)
	if err != nil {
		return "", err
	}
	return sess.Status, nil
}

// newFakeCore 构造编排面 + 最小宿主替身（返回编排面；替身自指在构造后填好）。
func newFakeCore(d *contract.Deps) *Engine {
	fc := &fakeCore{deps: d}
	e := New(fc)
	fc.eng = e
	return e
}

// fakePublisher 落库型假发布面（事件写 bq_event，不广播不投 Hub）——
// 链节点留痕类断言要读事件表，故落库必须真做。
type fakePublisher struct{ db *gorm.DB }

func (p fakePublisher) Pub(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
	println("FAKEPUB", typ, sessionID)
	if p.db == nil {
		return
	}
	row := model.Event{SessionID: sessionID, CaseID: caseID, StepID: stepID,
		Type: typ, Level: level, Payload: repo.MustPayload(payload), CreatedAt: time.Now()}
	if err := repo.InsertEvent(context.Background(), p.db, &row); err != nil {
		panic("fakePublisher insert: " + err.Error())
	}
}

func (fakePublisher) StepFinished(sessionID, caseID string, stepID uint64, agent, status string) {
}

// PubEvent 构造器路径：本替身只做落库，故解构后复用 Pub（与真实实现同形）。
func (p fakePublisher) PubEvent(sessionID, caseID string, stepID *uint64, ev events.Event) {
	p.Pub(sessionID, caseID, stepID, ev.Type, ev.Level, ev.Payload)
}

func (fakePublisher) Publish(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) {
}

func (fakePublisher) PublishOperationAudited(sessionID, caseID string, stepID uint64, toolName string,
	dec policy.Decision, mode policy.Mode) {
}

func (fakePublisher) Gate() *policy.Gate { return nil }

// fakePressureMonitor 压力计替身（恒无压力；窗口读数为零值）。
type fakePressureMonitor struct{}

func (fakePressureMonitor) MeasurePressure(db *gorm.DB, sessionID string, segs map[string]int,
	routeWindow int) contract.PressureSnapshot {
	return contract.PressureSnapshot{}
}

func (fakePressureMonitor) PubContextPressure(sessionID, caseID string, stepID *uint64,
	agent string, p contract.PressureSnapshot) {
}
