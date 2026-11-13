package scheduler_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 会话级墙钟上限（scheduler.session_timeout）：到点强制 timed_out 终态，不落 succeeded
// 也不自动续跑——「各层有界但不封顶」的契约化收敛（deferred 批次十七③）。
// mock 的可中断延时（BQ_LLM_MOCK_DELAY_MS）让首个 LLM 调用挂起超过 100ms 时限，
// ctx 以 contract.ErrSessionDeadline 原因中止，错误路径命中专属分支落 timed_out。
func TestSessionDeadlineTimedOut(t *testing.T) {
	t.Setenv("BQ_LLM_MOCK_DELAY_MS", "2000")
	f := newFixture(t, 30*time.Second)
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	sched := scheduler.New(contract.Deps{
		DB:             f.db,
		Reg:            reg,
		Guard:          dispatch.NewGuard(reg, 5),
		Runner:         runner.NewRunner(reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())),
		Bus:            f.bus,
		Intent:         mustIntent(t, reg),
		Gate:           f.gate,
		SessionTimeout: 100 * time.Millisecond,
	})

	sess := newSession(t, f, "检查内存")
	status, err := sched.HandleTask(context.Background(), sess)
	if status != "timed_out" {
		t.Fatalf("期望 timed_out, got %q err=%v", status, err)
	}

	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "timed_out" {
		t.Fatalf("库内终态应 timed_out, got %q", got.Status)
	}
	if !strings.Contains(got.FinalReport, "会话超过会话级时限") {
		t.Fatalf("终报应如实说明超时: %s", got.FinalReport)
	}

	// 终态事件带 timed_out（FR-12/自动化链路的消费契约）。
	var evs []model.Event
	if err := f.db.Where("session_id = ? AND type = ?", sess.SessionID, "session_finished").
		Find(&evs).Error; err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range evs {
		if strings.Contains(string(ev.Payload), "timed_out") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应存在带 timed_out 的 session_finished 事件")
	}
}

// deadline 优先于排队续跑：超时轮次不得回 created 续跑（否则死 ctx 立刻再败，产生
// timed_out/created 抖动）。超时先落入终态，排队输入留给下一轮显式触发。
func TestSessionDeadlineBeatsQueuedInput(t *testing.T) {
	t.Setenv("BQ_LLM_MOCK_DELAY_MS", "2000")
	f := newFixture(t, 30*time.Second)
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	sched := scheduler.New(contract.Deps{
		DB:             f.db,
		Reg:            reg,
		Guard:          dispatch.NewGuard(reg, 5),
		Runner:         runner.NewRunner(reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())),
		Bus:            eventbus.New(),
		Intent:         mustIntent(t, reg),
		Gate:           f.gate,
		SessionTimeout: 100 * time.Millisecond,
	})

	sess := newSession(t, f, "检查内存")
	// 编排开始前预置排队输入：若无 deadline 优先判定，成功收尾段会回 created 续跑。
	if err := repo.AdmitSessionInput(context.Background(), f.db, &model.SessionInput{SessionID: sess.SessionID, Content: "再看看CPU"}); err != nil {
		t.Fatal(err)
	}
	status, err := sched.HandleTask(context.Background(), sess)
	if status != "timed_out" {
		t.Fatalf("排队输入存在时超时仍应 timed_out（不得续跑）, got %q err=%v", status, err)
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "timed_out" {
		t.Fatalf("库内终态应 timed_out, got %q", got.Status)
	}
}
