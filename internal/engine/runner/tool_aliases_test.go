package runner

// 工具名别名（ToolAliases）的推导与冲突规避（批次四百六十八）。
//
// # 为什么需要（2026-10-30 实弹，生产环境）
//
// 暴露给模型的名字 = `server + "." + 裸名`（mcpkit v0.9.0 起 = `tool.Info().Name`）。
// 模型有时用**裸名**调用 ⇒ eino 的 ToolNode 索引里只有全名 ⇒
// `[NodeRunError] tool X not found in toolsNode indexes` ⇒ **整步失败**。
// 修法：agent v0.12.0 暴露 `Config.ToolAliases` ⇒ 把裸名注册为别名。
//
// # 判据设计
//
// 断言打在**真正被读取的量**上：别名表的**内容**（键=规范名、值=别名列表），
// 以及**冲突规避**（撞名的候选必须不注册——注册会让整个 ToolsNode 构造失败，
// 比原缺陷更糟：那个 agent 一个工具都调不了）。
//
// ⚠️ 反向验证：把推导关掉（返回 nil）⇒ 用例必须变红——否则是假绿。

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// aliasFakeTool 造一个暴露名固定的假工具（Info().Name = exposed）。
func newAliasTool(exposed string) tool.BaseTool {
	return &aliasFakeTool{name: exposed}
}

// fakeTool 只实现 Info 的最小工具桩（别名推导只读 Info().Name）。
type aliasFakeTool struct {
	name string
}

func (f *aliasFakeTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name}, nil
}

// defWithGrants 造一个带工具授予面的专家定义。
func defWithGrants(grants ...agents.ToolGrant) *agents.AgentDef {
	return &agents.AgentDef{
		Slug: "specialists/t1", Name: "T1", Layer: "expert", Kind: agents.KindLLM,
		PromptFile: "prompt.md", MaxIterations: 3, Tools: grants,
	}
}

// TestToolAliasesRegistersBareName 基本形态：MCP 工具的裸名被注册为别名。
func TestToolAliasesRegistersBareName(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(agents.ToolGrant{Server: "ask-ops"})), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "ask-ops"})
	tools := []tool.BaseTool{
		newAliasTool("ask-ops.run_readonly_commands"),
		newAliasTool("ask-ops.get_logs"),
	}

	aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, tools)

	alias, ok := aliases["ask-ops.run_readonly_commands"]
	if !ok {
		t.Fatalf("MCP 工具的裸名应注册为别名，实得 %v", aliases)
	}
	if len(alias.NameAliases) != 1 || alias.NameAliases[0] != "run_readonly_commands" {
		t.Fatalf("别名应含裸名 run_readonly_commands，实得 %v", alias.NameAliases)
	}
}

// TestToolAliasesNoAliasForBuiltinTools 平台内置工具（暴露名即裸名）不产生候选。
//
// 内置工具的暴露名没有 server 前缀 ⇒ 剥不出裸名 ⇒ 不该注册（否则别名=规范名，
// eino 侧会把它当「别名与规范名冲突」）。
func TestToolAliasesNoAliasForBuiltinTools(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(agents.ToolGrant{Server: "platform", Allow: []string{"todo_plan"}})), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "platform", Allow: []string{"todo_plan"}})
	tools := []tool.BaseTool{newAliasTool("todo_plan")}

	aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, tools)

	if len(aliases) != 0 {
		t.Fatalf("内置工具不该有别名，实得 %v", aliases)
	}
}

// TestToolAliasesSkipsConflictWithCanonical 裸名撞上**另一个工具的规范名** ⇒ 跳过注册。
//
// ⭐ 这是上游硬警告的那条：别名与另一个工具的规范名冲突 ⇒ eino 的 applyAliasConfigs
// 让**整个 ToolsNode 构造失败** ⇒ 该 agent 一个工具都调不了（比原缺陷更糟）。
func TestToolAliasesSkipsConflictWithCanonical(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(agents.ToolGrant{Server: "ask-ops"})), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "ask-ops"})
	tools := []tool.BaseTool{
		newAliasTool("ask-ops.run_readonly_commands"), // 裸名候选 run_readonly_commands
		newAliasTool("run_readonly_commands"),         // 另一个工具的规范名 = 同名
	}

	aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, tools)

	if _, ok := aliases["ask-ops.run_readonly_commands"]; ok {
		t.Fatalf("别名与另一个工具的规范名冲突时必须跳过（否则整个 ToolsNode 构造失败），实得 %v", aliases)
	}
}

// TestToolAliasesSkipsDuplicateBareName 同名裸名来自两个 server ⇒ 只取第一个。
func TestToolAliasesSkipsDuplicateBareName(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(
		agents.ToolGrant{Server: "ask-ops"},
		agents.ToolGrant{Server: "obs-ops"},
	)), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "ask-ops"}, agents.ToolGrant{Server: "obs-ops"})
	tools := []tool.BaseTool{
		newAliasTool("ask-ops.shared_tool"),
		newAliasTool("obs-ops.shared_tool"),
	}

	aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, tools)

	if len(aliases) != 1 {
		t.Fatalf("同名裸名只能择一注册，实得 %d 条: %v", len(aliases), aliases)
	}
}

// TestToolAliasesKeepsToolNameWithDot 工具名本身含点 ⇒ 裸名只剥**一层**已知前缀。
func TestToolAliasesKeepsToolNameWithDot(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(agents.ToolGrant{Server: "ask-ops"})), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "ask-ops"})
	tools := []tool.BaseTool{newAliasTool("ask-ops.foo.bar")}

	aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, tools)

	alias, ok := aliases["ask-ops.foo.bar"]
	if !ok {
		t.Fatalf("含点的工具名应照常注册别名，实得 %v", aliases)
	}
	if alias.NameAliases[0] != "foo.bar" {
		t.Fatalf("只剥一层 server 前缀（工具名自身的点保留），实得 %v", alias.NameAliases)
	}
}

// TestToolAliasesEmptyWhenNoTools 无工具 ⇒ 无别名（nil 语义：零行为）。
func TestToolAliasesEmptyWhenNoTools(t *testing.T) {
	r := NewRunner(testReg(t, defWithGrants(agents.ToolGrant{Server: "ask-ops"})), nil, nil)
	def := defWithGrants(agents.ToolGrant{Server: "ask-ops"})

	if aliases := r.toolAliasesFor(context.Background(), def, RunRequest{}, nil); aliases != nil {
		t.Fatalf("无工具时应返回 nil（零行为），实得 %v", aliases)
	}
}
