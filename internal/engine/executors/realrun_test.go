package executors

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// fakeShellTool 固定返回的 shell_execute 测试桩。
type fakeShellTool struct{ resp string }

func (f *fakeShellTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "shell_execute"}, nil
}

func (f *fakeShellTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	return f.resp, nil
}

func runPlan(t *testing.T, resp string) (*protocol.Report, []map[string]any, error) {
	t.Helper()
	var published []map[string]any
	plan := &protocol.Report{
		Recommendation: &protocol.Rec{
			Action:            protocol.ActionKillAndRestart,
			Steps:             protocol.StringList{"systemctl restart tomcat"},
			RequiresExecution: true,
		},
		Symptom: "检测对象：web-2。测试。",
	}
	report, err := RealRun(context.Background(), plan, RealRunDeps{
		Host:      "web-2",
		ShellTool: &fakeShellTool{resp: resp},
		Publish:   func(typ, level string, payload map[string]any) { published = append(published, payload) },
	})
	return report, published, err
}

func envelope(inner string) string {
	b, _ := json.Marshal(map[string]any{
		"content": []map[string]any{{"type": "text", "text": inner}},
	})
	return string(b)
}

// 成功（MCP 信封形态）：exit=0 → execution_result + 证据。
func TestRealRunSuccess(t *testing.T) {
	resp := envelope(`{"success": true, "data": {"stdout": "ok\n", "stderr": "", "exit_code": 0}}`)
	report, published, err := runPlan(t, resp)
	if err != nil {
		t.Fatalf("期望成功，得到错误: %v", err)
	}
	if len(report.Evidence) != 1 {
		t.Fatalf("期望 1 条证据，得到 %d", len(report.Evidence))
	}
	if !strings.Contains(report.Evidence[0].Snippet, "exit=0") {
		t.Fatalf("证据应含真实 exit=0: %q", report.Evidence[0].Snippet)
	}
	if len(published) != 1 || published[0]["output"] != "ok" {
		t.Fatalf("事件应为 execution_result 且 output=ok: %v", published)
	}
}

// 成功（直接内层 JSON 形态，无信封）。
func TestRealSuccessDirectInner(t *testing.T) {
	resp := `{"success": true, "data": {"stdout": "done", "exit_code": 0}}`
	if _, _, err := runPlan(t, resp); err != nil {
		t.Fatalf("期望成功，得到错误: %v", err)
	}
}

// 命令真跑但失败：exit_code!=0 → execution_error，不产出证据。
func TestRealRunNonZeroExit(t *testing.T) {
	resp := envelope(`{"success": false, "data": {"stdout": "", "stderr": "unit not found", "exit_code": 1}}`)
	_, published, err := runPlan(t, resp)
	if err == nil || !strings.Contains(err.Error(), "执行失败") {
		t.Fatalf("期望执行失败，得到: %v", err)
	}
	if len(published) != 1 || published[0]["error"] == nil {
		t.Fatalf("应发布 execution_error: %v", published)
	}
	if !strings.Contains(published[0]["error"].(string), "exit=1") {
		t.Fatalf("错误应含 exit=1: %v", published[0])
	}
}

// 远端不可达：工具调用本身成功返回文本，但 success=false + HOST_UNREACHABLE ——
// 不解析就记成假成功的回归用例。
func TestRealRunHostUnreachable(t *testing.T) {
	resp := envelope(`{"success": false, "error": {"code": "HOST_UNREACHABLE", "message": "host web-2 不可达: SSH 端口 22 连接失败 (timed out)"}}`)
	_, _, err := runPlan(t, resp)
	if err == nil || !strings.Contains(err.Error(), "HOST_UNREACHABLE") {
		t.Fatalf("期望 HOST_UNREACHABLE 失败收口，得到: %v", err)
	}
}

// 无结构化结果（纯文本假返回）：无法证实成败 → 按失败收口，绝不假成功。
func TestRealRunUnparseable(t *testing.T) {
	_, published, err := runPlan(t, "ok")
	if err == nil || !strings.Contains(err.Error(), "无法解析为结构化结果") {
		t.Fatalf("期望不可解析按失败收口，得到: %v", err)
	}
	if len(published) != 1 || published[0]["error"] == nil {
		t.Fatalf("应发布 execution_error: %v", published)
	}
}

// 长命令执行成功不得因留痕截断被判"缺留痕→未通过"：VerifyReport 按
// "cmd=<quote> exit=" 前缀精确配对，历史实现整体 Truncate(200) 会把超 ~187 字符
// 命令的 exit= 段截掉（带长路径的 journalctl/find 很常见），三步全成功也报未通过。
func TestRealRunLongCommandVerifyPairing(t *testing.T) {
	long := "journalctl -u app.service --since '2 hours ago' | grep -i error | head -100 # " + strings.Repeat("ctx-", 40)
	if len([]rune(long)) <= 187 {
		t.Fatalf("测试步骤应超过旧截断阈值: %d", len([]rune(long)))
	}
	plan := &protocol.Report{
		Recommendation: &protocol.Rec{
			Action:            protocol.ActionNone,
			Steps:             protocol.StringList{long},
			RequiresExecution: true,
		},
		Symptom: "检测对象：web-2。测试。",
	}
	resp := envelope(`{"success": true, "data": {"stdout": "no error lines", "stderr": "", "exit_code": 0}}`)
	exec, err := RealRun(context.Background(), plan, RealRunDeps{
		Host:      "web-2",
		ShellTool: &fakeShellTool{resp: resp},
	})
	if err != nil {
		t.Fatalf("执行应成功: %v", err)
	}
	verdict := VerifyReport(plan, exec)
	if verdict.Confidence != protocol.ConfidenceHigh || !strings.Contains(verdict.Conclusion, "通过") {
		t.Fatalf("长命令执行成功应验证通过（high），实际: %s / %s", verdict.Conclusion, verdict.Confidence)
	}
}

// TestRealRunSchemaViolation 只告警不阻断（批次一百一十一）：structuredContent
// 违反声明 schema 时发 schema_violation warn 事件，但载荷仍可解析——执行按既有
// 成败语义收敛，不做失败收口。
func TestRealRunSchemaViolation(t *testing.T) {
	resp := `{"content":[{"type":"text","text":"{}"}],"structuredContent":{"success":true,"data":{"stdout":"o","stderr":"","exit_code":0},"junk":1}}`
	var published []map[string]any
	plan := &protocol.Report{
		Recommendation: &protocol.Rec{
			Action:            protocol.ActionKillAndRestart,
			Steps:             protocol.StringList{"systemctl restart tomcat"},
			RequiresExecution: true,
		},
		Symptom: "检测对象：web-2。测试。",
	}
	_, err := RealRun(context.Background(), plan, RealRunDeps{
		Host:      "web-2",
		ShellTool: &fakeShellTool{resp: resp},
		Executor:  "terminal-assistant/shell_execute",
		Publish:   func(typ, level string, payload map[string]any) { published = append(published, payload) },
	})
	if err != nil {
		t.Fatalf("漂移不应阻断执行: %v", err)
	}
	hasWarn := false
	for _, p := range published {
		if p["executor"] == "terminal-assistant/shell_execute" && p["error"] != nil {
			if _, isWarn := p["seq"]; isWarn {
				hasWarn = true
			}
		}
	}
	if !hasWarn {
		t.Errorf("未发漂移告警载荷: %v", published)
	}
}

// 部分放行（批736）：Skip 判定为真 ⇒ 步骤确定性跳过——工具零调用、evidence 标注
// SKIPPED（不带 exit=，防 VerifyReport 假成功配对）、publish 带 skipped 标记、
// Conclusion/Summary 如实分报「执行/跳过」。
func TestRealRunPartialApprovalSkip(t *testing.T) {
	plan := &protocol.Report{
		Recommendation: &protocol.Rec{
			Action:            protocol.ActionNone,
			Steps:             protocol.StringList{"step-one", "step-two", "step-three"},
			RequiresExecution: true,
		},
		Symptom: "检测对象：web-2。测试。",
	}
	var published []map[string]any
	report, err := RealRun(context.Background(), plan, RealRunDeps{
		Host:      "web-2",
		ShellTool: &fakeShellTool{resp: envelope(`{"success": true, "data": {"stdout": "ok", "exit_code": 0}}`)},
		Skip:      func(seq int) bool { return seq == 2 },
		Publish: func(typ, level string, payload map[string]any) {
			published = append(published, payload)
		},
	})
	if err != nil {
		t.Fatalf("期望成功，得到错误: %v", err)
	}
	if len(report.Evidence) != 3 {
		t.Fatalf("应 3 条证据（2 执行+1 跳过）: %d", len(report.Evidence))
	}
	if !strings.Contains(report.Evidence[1].Snippet, "SKIPPED") {
		t.Fatalf("第 2 步证据应标注 SKIPPED: %q", report.Evidence[1].Snippet)
	}
	if strings.Contains(report.Evidence[1].Snippet, "exit=") {
		t.Fatalf("SKIPPED 证据不得携带 exit=（防 VerifyReport 假成功配对）: %q", report.Evidence[1].Snippet)
	}
	if !strings.Contains(report.Conclusion, "2 个步骤全部成功") || !strings.Contains(report.Summary, "跳过 1") {
		t.Fatalf("结论/汇总应如实分报: %q / %q", report.Conclusion, report.Summary)
	}
	var skippedEvt map[string]any
	for _, p := range published {
		if o, ok := p["output"].(string); ok && strings.HasPrefix(o, "[skipped]") && p["seq"] == 2 {
			skippedEvt = p
			break
		}
	}
	if skippedEvt == nil {
		t.Fatalf("应有一发 [skipped] 事件且 seq=2: %v", published)
	}
}

// r6 实弹根修：macOS osascript 把错误写 stdout、stderr 为空——errText 空 stderr 时
// 回退 stdout，避免错误串退化成 "exit=1 stderr=" 的空壳。
func TestShellResultErrTextStdoutFallback(t *testing.T) {
	r := shellResult{Data: result.ShellData{
		ExitCode: 1,
		Stdout:   "28:32: execution error: “ZCode”遇到一个错误：用户已取消。 (-128)\nmore",
	}}
	got := r.errText()
	if !strings.Contains(got, "exit=1 stdout=") || !strings.Contains(got, "用户已取消") {
		t.Fatalf("空 stderr 应回退 stdout，得 %q", got)
	}
	// stderr 非空保持原口径。
	r2 := shellResult{Data: result.ShellData{ExitCode: 2, Stderr: "boom\nsecond", Stdout: "ignored"}}
	if got := r2.errText(); got != "exit=2 stderr=boom" {
		t.Fatalf("stderr 非空应保持原口径，得 %q", got)
	}
	// 双空保持原空壳形态（不引入新文案）。
	r3 := shellResult{Data: result.ShellData{ExitCode: 3}}
	if got := r3.errText(); got != "exit=3 stderr=" {
		t.Fatalf("双空应保持原形态，得 %q", got)
	}
}
