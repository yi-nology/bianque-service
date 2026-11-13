package scheduler

// 目标续跑 prompt 组装回归（P3-1）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestGoalContinuationPrompt(t *testing.T) {
	s := New(contract.Deps{})
	tgt := &model.SessionTarget{Objective: "查清负载根因", Iteration: 1, NextAction: "补充采集"}
	sess := &model.Session{PromptTokens: 100, CompletionTokens: 40}
	text := s.Verifier().GoalContinuationPrompt(tgt, sess)
	for _, want := range []string{"【目标续跑】", "查清负载根因", "补充采集", "已自动续跑 2 轮", "token 140"} {
		if !strings.Contains(text, want) {
			t.Fatalf("续跑 prompt 缺 %q:\n%s", want, text)
		}
	}
	// 无下一步时不渲染空【下一步】段。
	tgt.NextAction = ""
	if strings.Contains(s.Verifier().GoalContinuationPrompt(tgt, sess), "【下一步】") {
		t.Fatal("无 next_action 不应渲染空段")
	}
}
