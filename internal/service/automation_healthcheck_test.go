package service

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/ekit/data/timertask"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// A6 发布后自动健康验证（spec 2026-09-14-aiops-uplift-design §6）：entry=healthcheck 的
// 无人值守自动化门禁与触发参数断言。healthcheck 是确定性管道（sysprobe 检查器采集→
// 零 findings 静默归档→异常才解释），到点动作复用 SessionSvc.Create 全链、继承 policy_mode。
func TestAutomationHealthcheckEntryAccepted(t *testing.T) {
	f := newAutoFixture(t)
	ctx := context.Background()
	a, err := f.svc.Create(ctx, &model.Automation{
		ID: "auto-a6", Title: "发布后健康验证",
		TriggerType: "cron", CronExpr: "@every 30m",
		Entry: "healthcheck", Input: "发布后健康验证：检查本轮发布目标机系统健康状态",
		Host: "target-host-01", PolicyMode: "auto", OverlapPolicy: "skip", MaxRuns: 12,
	}, adminViewerOf())
	if err != nil {
		t.Fatalf("entry=healthcheck 应被自动化门禁接受: %v", err)
	}
	if a.Entry != "healthcheck" || a.PolicyMode != "auto" {
		t.Fatalf("规则字段应如实落库: entry=%s policy=%s", a.Entry, a.PolicyMode)
	}
	// 到点触发参数缝：entry/input/host/policy 原样传入会话创建（继承规则配置）。
	f.svc.sessionCreator = func(_ context.Context, entry, input, host, _, _, policyMode, _ string) (*model.Session, error) {
		if entry != "healthcheck" {
			t.Errorf("到点会话 entry 应为 healthcheck, got %q", entry)
		}
		if policyMode != "auto" {
			t.Errorf("到点会话应继承 policy_mode=auto, got %q", policyMode)
		}
		return &model.Session{SessionID: "sess-a6", Status: "created"}, nil
	}
	f.svc.validateExpert = func(string) error { return nil }
	stored, err := repo.GetAutomation(context.Background(), f.db, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.NextRunAt == nil {
		t.Fatal("首拍预约锚点应已落库")
	}
	task := &timertask.Task{ID: taskID(stored.ID, stored.NextRunAt.Unix()), Action: fireTaskAction,
		Param: stored.ID, CreateTime: stored.NextRunAt.Unix(), EndTime: stored.NextRunAt.Unix()}
	if err := f.svc.HandleFire(ctx, task); err != nil {
		t.Fatalf("到点处理不应报错: %v", err)
	}
}

// 非法入口仍被拒（错误信息含 healthcheck 合法值提示）。
func TestAutomationBogusEntryRejected(t *testing.T) {
	f := newAutoFixture(t)
	_, err := f.svc.Create(context.Background(), &model.Automation{
		ID: "auto-bad", Title: "坏入口规则", TriggerType: "cron", CronExpr: "@every 30m",
		Entry: "upgrade", Input: "x",
	}, adminViewerOf())
	if err == nil || !strings.Contains(err.Error(), "healthcheck") {
		t.Fatalf("非法入口应拒绝且提示含 healthcheck: %v", err)
	}
}
