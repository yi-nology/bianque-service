package scheduler_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/search"
)

// stubSearch 可计数检索桩。
type stubSearch struct{ calls int }

func (s *stubSearch) Search(_ context.Context, _ string, _ int) ([]search.Result, error) {
	s.calls++
	return []search.Result{{Title: "Kubernetes 官方文档", URL: "https://kubernetes.io", Snippet: "容器编排系统"}}, nil
}

// newSchedWithSearch 以带检索服务的依赖重建调度器（websearch 分支测试用）。
func (f fixture) newSchedWithSearch(t *testing.T, svc search.Service) *scheduler.Scheduler {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	return scheduler.New(scheduler.Deps{
		DB: f.db, Reg: reg, Guard: dispatch.NewGuard(reg, 5),
		Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())),
		Bus:    f.bus, Intent: mustIntent(t, reg), Gate: f.gate, Search: svc,
	})
}

// A27a 检索未配置：概念/知识类问题走单次无工具 LLM 直答——零环节、零派发，
// 直接给出答案正文（不再冷拒「概念/操作方法类问题」）。
func TestP5ConceptDegraded(t *testing.T) {
	// fixture 的 MockChatModel 走全局 mockReply：本轮覆写为纯文本知识答案（非 JSON 报告）。
	llm.SetMockReply("Kubernetes 是一个容器编排平台，用于自动化部署、扩缩容和管理容器化应用。")
	t.Cleanup(llm.ResetMockReply)
	f := newFixture(t, 30*time.Second)
	sess := newSession(t, f, "什么是 Kubernetes")
	status, err := f.sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	_, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 0 {
		t.Fatalf("未接检索时概念类直答应零环节: %d", len(steps))
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.FinalReport, "**结论**：Kubernetes 是一个容器编排平台") {
		t.Fatalf("概念题应直答答案正文: %s", got.FinalReport)
	}
	if strings.Contains(got.FinalReport, "概念/操作方法类问题") || strings.Contains(got.FinalReport, "请描述具体问题") {
		t.Fatalf("不应再冷拒为能力引导话术: %s", got.FinalReport)
	}
	if !strings.Contains(got.FinalReportJSON, `"profile":"answer"`) {
		t.Fatalf("直答终报应落 answer 档: %s", got.FinalReportJSON)
	}
}

// failChatModel 持续失败的模型桩（概念直答降级路径测试）。
type failChatModel struct{}

func (failChatModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, errors.New("mock llm unavailable")
}

func (failChatModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("mock llm unavailable")
}

// A27a' 直答失败（模型不可用）：降级既有引导话术，不把会话打成 failed。
func TestP5ConceptAnswerFailDegradesToGuidance(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	reg := out.Reg
	sched := scheduler.New(scheduler.Deps{
		DB: f.db, Reg: reg, Guard: dispatch.NewGuard(reg, 5),
		Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(failChatModel{})),
		Bus:    f.bus, Intent: mustIntent(t, reg), Gate: f.gate,
	})
	sess := newSession(t, f, "什么是 Kubernetes")
	status, err := sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("直答失败应降级 succeeded, got %s err=%v", status, err)
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.FinalReport, "概念/操作方法类问题") || !strings.Contains(got.FinalReport, "请描述具体问题") {
		t.Fatalf("模型不可用应降级能力引导话术: %s", got.FinalReport)
	}
	if strings.Contains(got.FinalReport, "mock llm unavailable") {
		t.Fatalf("内部错误不应泄漏到用户面: %s", got.FinalReport)
	}
}

// A27b 检索已配置：概念类派发 platform/websearch（权限边 ops-scheduler→websearch）。
func TestP5ConceptWebsearchDispatch(t *testing.T) {
	f := newFixture(t, 30*time.Second)
	svc := &stubSearch{}
	sched := f.newSchedWithSearch(t, svc)
	sess := newSession(t, f, "什么是 Kubernetes")
	status, err := sched.HandleTask(context.Background(), sess)
	if err != nil || status != "succeeded" {
		t.Fatalf("期望 succeeded, got %s err=%v", status, err)
	}
	_, steps, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].AgentSlug != scheduler.TargetWebSearch || steps[0].Status != "succeeded" {
		t.Fatalf("应恰一个 websearch 环节且成功: %+v", steps)
	}
	if svc.calls != 0 {
		t.Fatalf("mock 模型不应触发真实检索（工具未被调用）: %d", svc.calls)
	}
}
