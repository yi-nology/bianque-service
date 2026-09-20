package runner

// prompt-tools 一致性守卫回归（2026-09-20 真 LLM 评测挂因）：MCP grant 声明了 server
// 但工具面不可达时，toolsFor 必须如实上报缺失名单——防空工具面下 LLM 编造调用与数据。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func grantDef() *agents.AgentDef {
	return &agents.AgentDef{
		Slug:       "specialists/t1",
		Name:       "T1",
		Layer:      "expert",
		Kind:       agents.KindLLM,
		PromptFile: "prompt.md", MaxIterations: 3,
		Tools: []agents.ToolGrant{{Server: "ask-ops"}},
	}
}

func testReg(t *testing.T, defs ...*agents.AgentDef) *agents.Registry {
	t.Helper()
	reg, err := agents.NewRegistry(defs, 4)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// 池未装配（如 BQ_TOOLS_BIN 缺失致 server 全剔除后 pool=nil）：缺失名单=全部声明 server。
func TestToolsForMissingWhenPoolNil(t *testing.T) {
	r := NewRunner(testReg(t, grantDef()), nil, nil)
	def := grantDef()
	tools, missing, err := r.toolsFor(context.Background(), def, RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 0 {
		t.Fatalf("空环境不应有工具: %d", len(tools))
	}
	if len(missing) != 1 || missing[0] != "ask-ops" {
		t.Fatalf("缺失名单不符: %v", missing)
	}
}

// 运行时禁用：缺失名单=全部声明 server（禁用也是「不可用」，守卫口径一致）。
func TestToolsForMissingWhenDisabled(t *testing.T) {
	r := NewRunner(testReg(t, grantDef()), nil, nil).WithMCPDisabled(map[string]bool{"ask-ops": true})
	_, missing, err := r.toolsFor(context.Background(), grantDef(), RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "ask-ops" {
		t.Fatalf("缺失名单不符: %v", missing)
	}
}

// 无 MCP 声明的专家：永不进缺失名单（纯 builtin/use_skill 形态不受守卫影响）。
func TestToolsForNoGrantNoMissing(t *testing.T) {
	def := &agents.AgentDef{Slug: "specialists/t2", Name: "T2", Layer: "expert", Kind: agents.KindLLM, PromptFile: "prompt.md", MaxIterations: 3}
	r := NewRunner(testReg(t, def), nil, nil)
	_, missing, err := r.toolsFor(context.Background(), def, RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("无声明不应报缺失: %v", missing)
	}
}

// 诚实性声明段的关键纪律句（防幻觉/防占位/降置信）不可缺。
func TestMissingToolsNoticeKeyPhrases(t *testing.T) {
	n := missingToolsNotice([]string{"ask-ops"})
	for _, phrase := range []string{"ask-ops", "绝不虚构", "executed_steps", "工具不可用", "下调"} {
		if !strings.Contains(n, phrase) {
			t.Fatalf("声明段缺关键纪律句 %q: %s", phrase, n)
		}
	}
}
