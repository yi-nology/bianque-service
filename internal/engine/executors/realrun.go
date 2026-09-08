package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"

	"github.com/cloudwego/eino/components/tool"
)

// stepExecutable 步骤可执行形态门槛：拒绝 JSON 对象文本与「【…】」条目（与协议 Validate 的
// steps 契约同语义——此处为执行面最后防线，防绕过校验的历史快照）。
func stepExecutable(step string) error {
	t := strings.TrimSpace(step)
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "【") {
		return fmt.Errorf("非命令形态步骤（须为单条 shell 命令字符串；说明性内容应放 needs_followup）")
	}
	return nil
}

// RealRunDeps 真执行依赖。
type RealRunDeps struct {
	Host      string
	ShellTool tool.InvokableTool // terminal-assistant MCP 的 shell_execute
	Publish   func(typ, level string, payload map[string]any)
}

// RealRun 确定性执行器：逐步骤调 shell_execute 真实执行已批准方案（PHASE2 WP6）。
// 黑名单前置由调度器完成；MCP server 端 safety 门（黑名单/风险评级/确认令牌）为第二层。
// 任一步骤失败即停止并返回错误（回退建议由 post-verify 给出）。
// 非命令形态步骤（行动指南 JSON/中文条目）fail-fast 拒绝——实弹教训：指南文本进 shell
// 会"exit=0 假成功"（什么都没执行但 post-verify 照过）。
func RealRun(ctx context.Context, plan *protocol.Report, d RealRunDeps) (*protocol.Report, error) {
	if plan == nil || plan.Recommendation == nil || len(plan.Recommendation.Steps) == 0 {
		return nil, fmt.Errorf("real-run: 方案为空或无执行步骤")
	}
	steps := plan.Recommendation.Steps.Std()
	var evidence []protocol.Evidence
	for i, step := range steps {
		if err := stepExecutable(step); err != nil {
			if d.Publish != nil {
				d.Publish("execution_error", "error", map[string]any{
					"seq": i + 1, "cmd": step, "error": err.Error(),
				})
			}
			return nil, fmt.Errorf("第 %d 步拒绝执行: %w", i+1, err)
		}
		args, _ := json.Marshal(map[string]string{"host": d.Host, "command": step})
		raw, err := d.ShellTool.InvokableRun(ctx, string(args))
		if err != nil {
			if d.Publish != nil {
				d.Publish("execution_error", "error", map[string]any{
					"seq": i + 1, "cmd": step, "error": err.Error(),
				})
			}
			return nil, fmt.Errorf("第 %d 步执行失败: %w", i+1, err)
		}
		if d.Publish != nil {
			d.Publish("execution_result", "info", map[string]any{
				"seq": i + 1, "cmd": step, "output": firstLineN(raw, 300),
			})
		}
		evidence = append(evidence, protocol.Evidence{
			Tool:           "shell_execute",
			Snippet:        truncate(fmt.Sprintf("cmd=%q exit=0 out=%q", step, firstLineN(raw, 80)), 200),
			Interpretation: fmt.Sprintf("第 %d 步真实执行成功", i+1),
		})
	}
	return &protocol.Report{
		AgentName:  "自愈执行Agent",
		Domain:     "自愈执行",
		Symptom:    plan.Symptom,
		Conclusion: fmt.Sprintf("真实执行完成：%d 个步骤全部成功", len(steps)),
		Evidence:   evidence,
		Recommendation: &protocol.Rec{
			Action: protocol.ActionNone,
		},
		Confidence:    protocol.ConfidenceHigh,
		Summary:       "已按审批通过方案在目标机真实执行全部步骤",
		Scope:         "in",
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
	}, nil
}

func firstLineN(s string, n int) string {
	if i := indexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
