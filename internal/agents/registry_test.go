package agents_test

// prompt_includes 组装机制：共享 prompt 段（平台适配矩阵）按序拼于主文件之后；
// 非 llm 声明 include = 启动失败；include 资产缺失在 LoadFS 拦（与 prompt_file 同法）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestPromptIncludesConcatenated(t *testing.T) {
	reg := loadSeed(t, 8)
	p, err := reg.Prompt("platform/script-assistant")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p, "脚本开发助手Agent") {
		t.Fatal("主 prompt 正文缺失")
	}
	if !strings.Contains(p, "平台适配矩阵") {
		t.Fatal("prompt_includes 未拼入（平台适配矩阵缺失）")
	}
	if strings.Index(p, "脚本开发助手") > strings.Index(p, "平台适配矩阵") {
		t.Fatal("include 应拼于主文件之后")
	}
}

func TestPromptIncludesEngineKindRejected(t *testing.T) {
	_, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "workflow/eng", Name: "eng", Layer: "flow", Kind: agents.KindEngine,
			PromptIncludes: []string{"shared/platform-matrix.md"}, MaxIterations: 1},
	}, 5)
	if err == nil || !strings.Contains(err.Error(), "仅 kind=llm") {
		t.Fatalf("engine 声明 prompt_includes 应启动失败, got %v", err)
	}
}

// TestTargetScopeValidation target_scope 声明校验（批次二百二十五）：none 合法、
// 未知值启动失败、空=缺省 host 语义。
func TestTargetScopeValidation(t *testing.T) {
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "imports/ci-analyst", Name: "CI", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "prompt.md", MaxIterations: 1, TargetScope: agents.TargetScopeNone},
	}, 5)
	if err != nil {
		t.Fatalf("target_scope=none 应合法: %v", err)
	}
	def, ok := reg.Get("imports/ci-analyst")
	if !ok || def.TargetScope != agents.TargetScopeNone {
		t.Fatalf("声明应原样入册: %+v", def)
	}
	if _, err = agents.NewRegistry([]*agents.AgentDef{
		{Slug: "x", Name: "x", Layer: "expert", Kind: agents.KindLLM,
			PromptFile: "p.md", MaxIterations: 1, TargetScope: "host"},
	}, 5); err == nil || !strings.Contains(err.Error(), "target_scope 非法") {
		t.Fatalf("未知 target_scope 应启动失败, got %v", err)
	}
}
