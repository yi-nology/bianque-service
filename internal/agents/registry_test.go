package agents_test

// prompt_includes 组装机制：共享 prompt 段（平台适配矩阵）按序拼于主文件之后；
// 非 llm 声明 include = 启动失败；include 资产缺失在 LoadFS 拦（与 prompt_file 同法）。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestPromptIncludesConcatenated(t *testing.T) {
	reg, err := agents.LoadFS(8)
	if err != nil {
		t.Fatal(err)
	}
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
