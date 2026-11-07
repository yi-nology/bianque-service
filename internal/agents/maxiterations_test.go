// MaxIterations 的算术下界（批次五百零三，oagentkit/agent v0.14.0 agent#60）：
// 该值计**模型调用次数（含终稿轮）**——声明了工具面就必须 ≥ 2（一次工具调用 +
// 一次终稿）。配 1 的形态此前能过校验，症状是派发后终报「未产出最终文本」，
// 读起来像模型失语而真相是预算算错；故改启动即拒。
package agents_test

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestMaxIterationsLowerBoundWithTools(t *testing.T) {
	tools := []agents.ToolGrant{{Server: "platform", Allow: []string{"run_readonly_commands"}}}

	// 负对照：无工具面时 1 是合法的（纯问答一次模型调用即终稿）。
	if _, err := agents.NewRegistry([]*agents.AgentDef{{
		Slug: "qa", Name: "qa", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "p.md", MaxIterations: 1,
	}}, 5); err != nil {
		t.Fatalf("无工具的纯问答专家 max_iterations=1 应合法: %v", err)
	}

	// 主判据：有工具面且预算 1 ⇒ 算术上必然耗尽，启动即拒。
	_, err := agents.NewRegistry([]*agents.AgentDef{{
		Slug: "tooly", Name: "tooly", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "p.md", MaxIterations: 1, Tools: tools,
	}}, 5)
	if err == nil || !strings.Contains(err.Error(), "max_iterations=1 不足以完成一轮工具调用") {
		t.Fatalf("有工具面 + max_iterations=1 应启动失败, got %v", err)
	}

	// 边界：刚好 2 合法（不是「经验值」而是下界本身）。
	if _, err := agents.NewRegistry([]*agents.AgentDef{{
		Slug: "tooly2", Name: "tooly2", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "p.md", MaxIterations: 2, Tools: tools,
	}}, 5); err != nil {
		t.Fatalf("max_iterations=2（下界本身）应合法: %v", err)
	}
}
