package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	ekitstringx "github.com/oekit/pkg/stringx"
	"github.com/yi-nology/goagent-kernel/protocol"

	"github.com/cloudwego/eino/components/tool"
)

// stepExecutable 步骤可执行形态门槛：拒绝 JSON 对象文本与「【…】」条目（与协议 Validate 的
// steps 契约同语义——此处为执行面最后防线，防绕过校验的历史快照）。
func stepExecutable(step string) error {
	t := strings.TrimSpace(step)
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "【") {
		return ekiterrors.New("非命令形态步骤（须为单条 shell 命令字符串；说明性内容应放 needs_followup）")
	}
	return nil
}

// shellResult shell_execute 的结构化返回契约（terminal-assistant MCP：
// 信封 content[0].text 的内层 JSON；兼容直接返回内层形态）。
// 字段类型取自 bianque-tools/result（契约唯一权威源：bianque-tools/docs/contracts/tool-envelope.md），
// 键名漂移在编译期暴露；本类型只保留 bianque 侧判定/展示行为。
// 执行成败以 success/exit_code 为准，不以"工具调用有没有返回文本"为准——
// 实弹教训：远端不可达时工具仍返回文本（success=false, error=HOST_UNREACHABLE），
// 不解析就会记成"执行成功"，会话假成功收敛。
type shellResult struct {
	Success bool             `json:"success"`
	Data    result.ShellData `json:"data"`
	Error   *result.ErrBody  `json:"error"`
}

// parseShellResult 解析执行器返回；要求结果带 success 键（对契约形态精确识别），
// 纯文本/其他 JSON 一律视为不可解析（返回 false，由调用方按失败收口）。
func parseShellResult(raw string) (shellResult, bool) {
	try := func(s string) (shellResult, bool) {
		var m map[string]any
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			return shellResult{}, false
		}
		if _, has := m["success"]; !has {
			return shellResult{}, false
		}
		var r shellResult
		if err := json.Unmarshal([]byte(s), &r); err != nil {
			return shellResult{}, false
		}
		return r, true
	}
	// structuredContent 优先（批次一百零八），裸串/信封内层兜底——骨架单源 protocol。
	for _, cand := range protocol.PayloadCandidates(raw, false) {
		if r, ok := try(cand); ok {
			return r, true
		}
	}
	return shellResult{}, false
}

func (r shellResult) failed() bool {
	return !r.Success || r.Data.ExitCode != 0
}

func (r shellResult) errText() string {
	if r.Error != nil {
		if r.Error.Code != "" {
			return fmt.Sprintf("%s: %s", r.Error.Code, r.Error.Message)
		}
		return r.Error.Message
	}
	if r.Data.ExitCode != 0 {
		msg := firstLineN(r.Data.Stderr, 200)
		if strings.TrimSpace(msg) == "" {
			// 部分命令把错误写在 stdout（macOS osascript 实弹：exit=1 而 stderr 为空、
			// 输出 "execution error: … (-128)"）——空 stderr 时回退 stdout，避免错误串
			// 退化成 "exit=1 stderr=" 的空壳。
			if so := firstLineN(r.Data.Stdout, 200); strings.TrimSpace(so) != "" {
				return fmt.Sprintf("exit=%d stdout=%s", r.Data.ExitCode, so)
			}
		}
		return fmt.Sprintf("exit=%d stderr=%s", r.Data.ExitCode, msg)
	}
	return "执行器返回 success=false"
}

func (r shellResult) outputText() string {
	out := strings.TrimRight(r.Data.Stdout, "\n")
	if strings.TrimSpace(r.Data.Stderr) != "" {
		if out != "" {
			out += "\n"
		}
		out += "[stderr] " + strings.TrimRight(r.Data.Stderr, "\n")
	}
	return out
}

// RealRunDeps 真执行依赖。
type RealRunDeps struct {
	// Skip 部分放行判定（批736；可 nil=全量放行）：入参 1-based 步骤序号，返回真
	// 即确定性跳过该步（不调工具不落目标机）。判据单源=审批行 approved_steps。
	Skip      func(seq int) bool
	Host      string
	ShellTool tool.InvokableTool // terminal-assistant MCP 的 shell_execute
	// Executor 执行通道 "server/tool"（批次一百一十一：outputSchema 注册表校验键，
	// 调度器传入；空串=不校验）。同一 RealRun 通道承载 shell_execute 与受审变更两形态。
	Executor string
	Publish  func(typ, level string, payload map[string]any)
}

// RealRun 确定性执行器：逐步骤调 shell_execute 真实执行已批准方案（PHASE2 WP6）。
// 黑名单前置由调度器完成；MCP server 端 safety 门（黑名单/风险评级/确认令牌）为第二层。
// 任一步骤失败即停止并返回错误（回退建议由 post-verify 给出）。
// 非命令形态步骤（行动指南 JSON/中文条目）fail-fast 拒绝——实弹教训：指南文本进 shell
// 会"exit=0 假成功"（什么都没执行但 post-verify 照过）。
func RealRun(ctx context.Context, plan *protocol.Report, d RealRunDeps) (*protocol.Report, error) {
	if plan == nil || plan.Recommendation == nil || len(plan.Recommendation.Steps) == 0 {
		return nil, ekiterrors.New("real-run: 方案为空或无执行步骤")
	}
	steps := plan.Recommendation.Steps.Std()
	var evidence []protocol.Evidence
	skipped := 0
	for i, step := range steps {
		// 部分放行（批736）：Skip 判定为真 ⇒ 确定性跳过——不调工具、不落目标机，
		// evidence 如实标注（不带 exit= 的「成功」形态，防 VerifyReport 按 cmd/exit
		// 配对判通过=假成功）；Conclusion 如实报「执行 X 跳过 Y」。
		if d.Skip != nil && d.Skip(i+1) {
			skipped++
			if d.Publish != nil {
				// 键面复用 execution_result（skipped 语义并入 output 前缀+warn 档，
				// event-check 裸载荷登记零新增——批736）。
				d.Publish(events.KindExecutionResult, "warn", map[string]any{
					"seq": i + 1, "cmd": step, "host": d.Host,
					"output": "[skipped] 该步骤未被本次审批放行（部分放行模式），未执行",
				})
			}
			evidence = append(evidence, protocol.Evidence{
				Tool:           "shell_execute",
				Snippet:        fmt.Sprintf("cmd=%q SKIPPED", step),
				Interpretation: fmt.Sprintf("第 %d 步未被审批放行，已跳过（部分放行模式）", i+1),
			})
			continue
		}
		if err := stepExecutable(step); err != nil {
			if d.Publish != nil {
				d.Publish(events.KindExecutionError, "error", map[string]any{
					"seq": i + 1, "cmd": step, "host": d.Host, "error": err.Error(),
				})
			}
			return nil, ekiterrors.Wrapf(err, "第 %d 步拒绝执行", i+1)
		}
		args, _ := json.Marshal(map[string]string{"host": d.Host, "command": step})
		raw, err := d.ShellTool.InvokableRun(ctx, string(args))
		if err != nil {
			if d.Publish != nil {
				d.Publish(events.KindExecutionError, "error", map[string]any{
					"seq": i + 1, "cmd": step, "host": d.Host, "error": err.Error(),
				})
			}
			return nil, ekiterrors.Wrapf(err, "第 %d 步执行失败", i+1)
		}
		d.checkSchema(i, step, raw)
		res, ok := parseShellResult(raw)
		if !ok {
			// 无结构化结果无法证实成败：按失败收口（宁可误报失败，不做假成功）
			if d.Publish != nil {
				d.Publish(events.KindExecutionError, "error", map[string]any{
					"seq": i + 1, "cmd": step, "host": d.Host,
					"error":  "执行器返回缺少结构化结果（success/exit_code），无法证实执行成败",
					"output": firstLineN(raw, 300),
				})
			}
			return nil, ekiterrors.Newf("第 %d 步执行失败: 执行器返回无法解析为结构化结果", i+1)
		}
		if res.failed() {
			if d.Publish != nil {
				d.Publish(events.KindExecutionError, "error", map[string]any{
					"seq": i + 1, "cmd": step, "host": d.Host,
					"error":  res.errText(),
					"output": firstLineN(res.outputText(), 300),
				})
			}
			return nil, ekiterrors.Newf("第 %d 步执行失败: %s", i+1, res.errText())
		}
		if d.Publish != nil {
			d.Publish(events.KindExecutionResult, "info", map[string]any{
				"seq": i + 1, "cmd": step, "host": d.Host, "output": firstLineN(res.outputText(), 300),
			})
		}
		evidence = append(evidence, protocol.Evidence{
			Tool: "shell_execute",
			// cmd/exit 段永不整体截断——VerifyReport 按 "cmd=<quote> exit=" 前缀精确配对，
			// 截断会把执行成功的长命令判成"缺留痕→未通过"（超 187 字符的运维命令很常见）；
			// 仅 out 段截断。snippet 超 SnippetMax 只 warn 放行（证据保真契约）。
			Snippet:        fmt.Sprintf("cmd=%q exit=%d out=%q", step, res.Data.ExitCode, firstLineN(res.outputText(), 60)),
			Interpretation: fmt.Sprintf("第 %d 步真实执行成功", i+1),
		})
	}
	return &protocol.Report{
		AgentName:  "自愈执行Agent",
		Domain:     "自愈执行",
		Symptom:    plan.Symptom,
		Conclusion: fmt.Sprintf("真实执行完成：%d 个步骤全部成功", len(steps)-skipped),
		// 部分放行时 Conclusion 下方 Summary 补跳过事实（批736）
		Evidence: evidence,
		Recommendation: &protocol.Rec{
			Action: protocol.ActionNone,
		},
		Confidence:    protocol.ConfidenceHigh,
		Summary:       skipAwareSummary(len(steps), skipped),
		Scope:         "in",
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
	}, nil
}

// skipAwareSummary 部分放行的执行汇总（批736）：全量=既往文案逐字；部分=如实
// 分报「执行 X / 跳过 Y」（跳过=管控评估未放行的步骤，详见会话审批行 approved_steps）。
func skipAwareSummary(total, skipped int) string {
	if skipped == 0 {
		return "已按审批通过方案在目标机真实执行全部步骤"
	}
	return fmt.Sprintf("已按部分放行执行 %d 个步骤、跳过 %d 个未放行步骤（部分放行模式）", total-skipped, skipped)
}

func firstLineN(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return ekitstringx.TruncEllipsis(s, n)
}

// checkSchema structuredContent 客户端校验（批次一百一十一）：执行通道在册工具的
// 返回漂移经 Publish warn 事件可视化 + metrics 计数——不阻断执行主流程，text 镜像
// 谓词兜底仍成立；Executor 空（测试桩/直调）或通道未声明 schema 时为 no-op。
func (d RealRunDeps) checkSchema(seq int, cmd, raw string) {
	server, toolName, ok := strings.Cut(d.Executor, "/")
	if !ok {
		return
	}
	schema, ok := serverkit.OutputSchema(server, toolName)
	if !ok {
		return
	}
	if err := protocol.ValidateStructured(schema, raw); err != nil {
		metrics.ObserveToolSchemaViolation(server, toolName)
		if d.Publish != nil {
			d.Publish(events.KindSchemaViolation, "warn", map[string]any{
				"seq": seq + 1, "cmd": cmd, "host": d.Host, "executor": d.Executor, "error": err.Error(),
			})
		}
	}
}
