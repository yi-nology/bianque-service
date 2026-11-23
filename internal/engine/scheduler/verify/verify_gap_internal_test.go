// verify 补测（pkgcov ratchet：internal/engine/scheduler/verify 40.1% vs 基线 42.9%）。
//
// 覆盖面=**适配层契约与纯函数**：受审执行适配器的 Info 透传、MCP 动作解析的
// 形态拒收、首行截断、目标续跑消息合成。编目渲染/恢复核验另有既有用例。
//
// ⚠️ 断言口径：每条用**可区分**的特征串（具体文案 / 具体字段值），
//
//	不用「只要不报错就算过」——那种断言恒真，是假绿。
package verify

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// gapInfoTool 只回元信息的工具桩（适配层的 Info 必须透传底层工具的名字/描述）。
type gapInfoTool struct{ name string }

func (f *gapInfoTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: f.name}, nil
}

func (f *gapInfoTool) InvokableRun(_ context.Context, _ string, _ ...tool.Option) (string, error) {
	return "", nil
}

// TestApprovedExecToolInfoDelegates 受审执行适配器的元信息透传（审计面不感知适配层）。
func TestApprovedExecToolInfoDelegates(t *testing.T) {
	a := &approvedExecTool{ask: &gapInfoTool{name: "run_approved_command"}}
	info, err := a.Info(context.Background())
	if err != nil {
		t.Fatalf("Info 失败: %v", err)
	}
	if info.Name != "run_approved_command" {
		t.Errorf("名字 = %q，期望透传 run_approved_command", info.Name)
	}
}

// TestApprovedMCPToolInfoDelegates 受审 MCP 适配器的元信息透传。
func TestApprovedMCPToolInfoDelegates(t *testing.T) {
	a := &approvedMCPTool{inner: &gapInfoTool{name: "mcp_write_tool"}, server: "ask-ops", tool: "mcp_write_tool"}
	info, err := a.Info(context.Background())
	if err != nil {
		t.Fatalf("Info 失败: %v", err)
	}
	if info.Name != "mcp_write_tool" {
		t.Errorf("名字 = %q，期望透传 mcp_write_tool", info.Name)
	}
}

// TestParseMCPActionRejectsMissingServerTool MCP 动作形态拒收（缺 server/tool）。
func TestParseMCPActionRejectsMissingServerTool(t *testing.T) {
	_, _, _, err := parseMCPAction("mcp:ask-ops {}")
	if err == nil {
		t.Fatal("缺 server/tool 应被拒")
	}
	if !strings.Contains(err.Error(), "动作缺 server/tool") {
		t.Errorf("err = %q，期望含「动作缺 server/tool」", err.Error())
	}
}

// TestFirstLineOfTruncates 首行提取：多行取首行、超长截断（错误摘要不进多行日志）。
func TestFirstLineOfTruncates(t *testing.T) {
	if got := firstLineOf("第一行\n第二行"); got != "第一行" {
		t.Errorf("firstLineOf = %q，期望「第一行」", got)
	}
	if got := firstLineOf(strings.Repeat("x", 300)); len(got) != 200 {
		t.Errorf("超长文本截断后长度 = %d，期望 200", len(got))
	}
}

// TestGoalContinuationPromptSynthesizes 续跑消息合成：目标 + 下一步 + 预算块。
func TestGoalContinuationPromptSynthesizes(t *testing.T) {
	v := &Verifier{}
	tgt := &model.SessionTarget{Objective: "把磁盘清到 80% 以下", NextAction: "清理 /var/log", Iteration: 2}
	sess := &model.Session{PromptTokens: 120, CompletionTokens: 80}
	got := v.GoalContinuationPrompt(tgt, sess)
	for _, want := range []string{"把磁盘清到 80% 以下", "【下一步】清理 /var/log", "已自动续跑 3 轮", "200"} {
		if !strings.Contains(got, want) {
			t.Errorf("续跑消息缺 %q: %s", want, got)
		}
	}
}
