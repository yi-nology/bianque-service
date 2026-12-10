// budgetAnnotated 的判据（oagentkit/agent v0.14.0 agent#60 接线）：
//
//   - 预算耗尽 ⇒ 注解必须点名 max_iterations 的语义（计模型调用次数含终稿轮），
//     否则报告卡上与被模型失语不可分辨，没人会去改配置；
//   - 注解不得破坏 error 链（上层还要 errors.Is 到原哨兵做自己的处置）；
//   - 负对照：非预算类失败一个字都不许改——把上游 500 也说成「调大 max_iterations」
//     会让调用方去改配置而不是重试/换链。
package runner

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/agent/agentrun"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestBudgetAnnotatedNamesConfigField(t *testing.T) {
	def := &agents.AgentDef{Slug: "specialists/k8s-health", MaxIterations: 3}
	// 上游会在两条消息之间包装（iterationBudgetError 逐字透传），故用 %w 造同样形态。
	err := ekiterrors.Wrapf(agentrun.ErrIterationBudgetExhausted, "agentrun: 调用失败")

	got := budgetAnnotated(def, err)
	if got == nil {
		t.Fatal("预算耗尽不得被吞成 nil")
	}
	if !errors.Is(got, agentrun.ErrIterationBudgetExhausted) {
		t.Fatal("注解破坏了 error 链——上层 errors.Is 不到原哨兵")
	}
	for _, want := range []string{"max_iterations=3", "模型调用次数", "不是工具轮数"} {
		if !strings.Contains(got.Error(), want) {
			t.Fatalf("注解缺少 %q：%v", want, got)
		}
	}
	if !strings.Contains(got.Error(), agentrun.ErrIterationBudgetExhausted.Error()) {
		t.Fatal("注解不得替换原错误文案（排障仍要看到上游原话）")
	}
}

func TestBudgetAnnotatedLeavesOtherErrorsAlone(t *testing.T) {
	def := &agents.AgentDef{Slug: "x", MaxIterations: 3}
	cases := []error{
		nil,
		errors.New("上游 500"),
		fmt.Errorf("连接超时: %w", errors.New("timeout")),
	}
	for _, err := range cases {
		got := budgetAnnotated(def, err)
		if err == nil {
			if got != nil {
				t.Fatalf("nil 输入应原样返回 nil，得 %v", got)
			}
			continue
		}
		if got.Error() != err.Error() {
			t.Fatalf("非预算类错误被改写：%q → %q", err.Error(), got.Error())
		}
	}
}
