package scheduler_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/dispatch"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"github.com/oagentkit/tools/websearch"
)

// stubSearch 可计数检索桩。
type stubSearch struct{ calls int }

func (s *stubSearch) Search(_ context.Context, _ string, _ int) ([]websearch.Result, error) {
	s.calls++
	return []websearch.Result{{Title: "Kubernetes 官方文档", URL: "https://kubernetes.io", Snippet: "容器编排系统"}}, nil
}

// newSchedWithSearch 以带检索服务的依赖重建调度器（websearch 分支测试用）。
func (f fixture) newSchedWithSearch(t *testing.T, svc websearch.Service) *scheduler.Scheduler {
	t.Helper()
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	return scheduler.New(contract.Deps{
		DB: f.db, Reg: reg, Guard: dispatch.NewGuard(reg, 5),
		Runner: runner.NewRunner(reg, nil, llm.NewStaticRouter(llm.NewMockChatModel())),
		Bus:    f.bus, Intent: mustIntent(t, reg), Gate: f.gate, Search: svc,
	})
}

// A27a 检索未配置：概念类走引导话术降级——零环节、零派发、报告如实说明未接入。
func TestP5ConceptDegraded(t *testing.T) {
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
		t.Fatalf("未接检索时概念类不应派发环节: %d", len(steps))
	}
	got, _, err := f.sessions.Get(context.Background(), sess.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	// 话术人话化（批次二百六十一）：如实降级语义保留（检索未接入的诚实声明），配置键
	// 行话（websearch.base_url/SearXNG）不再进用户面。
	if !strings.Contains(got.FinalReport, "公开资料检索") || !strings.Contains(got.FinalReport, "请描述具体问题") {
		t.Fatalf("降级报告应如实说明检索面并给能力引导: %s", got.FinalReport)
	}
	if strings.Contains(got.FinalReport, "websearch.base_url") || strings.Contains(got.FinalReport, "SearXNG") {
		t.Fatalf("配置键行话不应进用户面: %s", got.FinalReport)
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
	if len(steps) != 1 || steps[0].AgentSlug != contract.TargetWebSearch || steps[0].Status != "succeeded" {
		t.Fatalf("应恰一个 websearch 环节且成功: %+v", steps)
	}
	if svc.calls != 0 {
		t.Fatalf("mock 模型不应触发真实检索（工具未被调用）: %d", svc.calls)
	}
}
