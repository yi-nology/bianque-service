package runner

// prompt-tools 一致性守卫回归（2026-09-20 真 LLM 评测挂因）：MCP grant 声明了 server
// 但工具面不可达时，toolsFor 必须如实上报缺失名单——防空工具面下 LLM 编造调用与数据。

import (
	"context"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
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

// namedTool 带注册名的工具假体（platform 授予去重/解析测试用）。
type namedTool struct{ name, out string }

func (f namedTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name}, nil
}

func (f namedTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return f.out, nil
}

// platform 保留 server（批次五十三续）：授予驱动内置工具注册表解析；
// 未注册名报 platform/<name> 缺失；legacy slug 注入与授予并存时按工具名去重。
func TestToolsForPlatformGrant(t *testing.T) {
	plat := &agents.AgentDef{Slug: "specialists/plat", Name: "P", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "prompt.md", MaxIterations: 3,
		Tools: []agents.ToolGrant{
			{Server: agents.BuiltinServerName, Allow: []string{"script_validate", "ghost_tool"}},
		}}
	reg := NewRunner(testReg(t, plat), nil, nil).
		WithBuiltinRegistry(map[string]tool.BaseTool{"script_validate": namedTool{name: "script_validate"}})
	tools, missing, err := reg.toolsFor(context.Background(), plat, RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "platform/ghost_tool" {
		t.Fatalf("未注册内置工具应报缺失: %v", missing)
	}
	names := map[string]bool{}
	for _, tl := range tools {
		names[toolName(tl)] = true
	}
	if len(tools) != 1 || !names["script_validate"] {
		t.Fatalf("授予的内置工具应注入: %v", names)
	}

	// 双来源去重：legacy slug 注入同名工具只保留一份。
	legacy := &agents.AgentDef{Slug: "specialists/plat2", Name: "P2", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "prompt.md", MaxIterations: 3,
		Tools: []agents.ToolGrant{{Server: agents.BuiltinServerName, Allow: []string{"script_validate"}}}}
	r2 := NewRunner(testReg(t, legacy), nil, nil).
		WithBuiltinRegistry(map[string]tool.BaseTool{"script_validate": namedTool{name: "script_validate"}}).
		WithBuiltinTools(map[string][]tool.BaseTool{"specialists/plat2": {namedTool{name: "script_validate"}, namedTool{name: "other"}}})
	tools2, _, err := r2.toolsFor(context.Background(), legacy, RunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools2) != 2 { // script_validate 去重为 1 + fake 工具 "w"（不同名）
		t.Fatalf("双来源应按名去重: %d", len(tools2))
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
