package executors

import (
	"fmt"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

// shellEvidence 构造与 RealRun 落笔同形态的留痕条目（cmd=%q exit=%d out=%q 截断）。
func shellEvidence(step string, exit int) protocol.Evidence {
	return protocol.Evidence{
		Tool:           "shell_execute",
		Snippet:        fmt.Sprintf("cmd=%q exit=%d out=%q", step, exit, "ok"),
		Interpretation: "第 N 步真实执行成功",
	}
}

func planWithSteps(steps ...string) *protocol.Report {
	return &protocol.Report{
		Symptom:        "检测对象：localhost。测试。",
		Recommendation: &protocol.Rec{Action: protocol.ActionTune, Steps: protocol.StringList(steps)},
	}
}

func TestVerifyReportRealRunAllStepsOK(t *testing.T) {
	plan := planWithSteps("echo step-1", "uptime")
	exec := &protocol.Report{
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
		Evidence:      []protocol.Evidence{shellEvidence("echo step-1", 0), shellEvidence("uptime", 0)},
	}
	rep := VerifyReport(plan, exec)
	if !strings.Contains(rep.Summary, "全部执行成功") {
		t.Fatalf("期望全通过结论，得到: %s", rep.Summary)
	}
	if rep.Confidence != protocol.ConfidenceHigh {
		t.Fatalf("全通过应 high，得到: %s", rep.Confidence)
	}
	if rep.Evidence[0].Tool != "post-verify" {
		t.Fatalf("evidence tool 应为 post-verify，得到: %s", rep.Evidence[0].Tool)
	}
}

func TestVerifyReportMissingStepTrace(t *testing.T) {
	plan := planWithSteps("echo step-1", "uptime")
	exec := &protocol.Report{
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
		Evidence:      []protocol.Evidence{shellEvidence("echo step-1", 0)},
	}
	rep := VerifyReport(plan, exec)
	if rep.Confidence != protocol.ConfidenceLow {
		t.Fatalf("缺留痕应 low，得到: %s", rep.Confidence)
	}
	if !strings.Contains(rep.Summary, "未通过") || !strings.Contains(rep.Evidence[0].Snippet, "missing") {
		t.Fatalf("应标注未通过+missing，得到: %s | %s", rep.Summary, rep.Evidence[0].Snippet)
	}
}

func TestVerifyReportNonZeroExit(t *testing.T) {
	plan := planWithSteps("systemctl restart nginx")
	exec := &protocol.Report{
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
		Evidence:      []protocol.Evidence{shellEvidence("systemctl restart nginx", 1)},
	}
	rep := VerifyReport(plan, exec)
	if rep.Confidence != protocol.ConfidenceLow || !strings.Contains(rep.Evidence[0].Snippet, "failed") {
		t.Fatalf("非零退出应 low+failed，得到: %s | %s", rep.Confidence, rep.Evidence[0].Snippet)
	}
}

func TestVerifyReportDryRun(t *testing.T) {
	plan := planWithSteps("echo step-1")
	exec, err := DryRun(t.Context(), plan, nil)
	if err != nil {
		t.Fatalf("dry-run 不应失败: %v", err)
	}
	rep := VerifyReport(plan, exec)
	// 低置信是刻意的：dry-run 未真实执行=未验证——Medium「通过」会让无人值守自动
	// 化对「批准的修复根本没真执行」完全静默（无 needs_review、FR-12 不推送）。
	if !strings.Contains(rep.Summary, "未真实执行") || rep.Confidence != protocol.ConfidenceLow {
		t.Fatalf("dry-run 应 low+未真实执行标注，得到: %s | %s", rep.Summary, rep.Confidence)
	}
}

func TestVerifyReportMissingExecTrace(t *testing.T) {
	plan := planWithSteps("echo step-1")
	rep := VerifyReport(plan, nil)
	if rep.Confidence != protocol.ConfidenceLow || !strings.Contains(rep.Summary, "未验证") {
		t.Fatalf("无执行报告应 low+未验证，得到: %s | %s", rep.Summary, rep.Confidence)
	}
}

func TestVerifyReportNilPlanNoPanic(t *testing.T) {
	exec := &protocol.Report{ExecutedSteps: protocol.StringList{"workflow/heal-execute"}}
	rep := VerifyReport(nil, exec)
	if rep == nil || !strings.Contains(rep.Summary, "未验证") {
		t.Fatalf("plan 为空应安全给出未验证，得到: %+v", rep)
	}
}

func TestVerifyReportWithSnapshots(t *testing.T) {
	plan := planWithSteps("echo step-1")
	exec := &protocol.Report{
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
		Evidence:      []protocol.Evidence{shellEvidence("echo step-1", 0)},
	}
	rep := VerifyReport(plan, exec, Snapshots{
		Before: `{"get_performance_snapshot":{"loadavg":"0.10 0.15 0.12"}}`,
		After:  `{"get_performance_snapshot":{"loadavg":"0.20 0.18 0.13"}}`,
	})
	// 证据序：post-verify 汇总条在前，before → after 快照证据随后
	if len(rep.Evidence) != 3 ||
		rep.Evidence[0].Tool != "post-verify" ||
		rep.Evidence[1].Tool != "ask-ops" || !strings.HasPrefix(rep.Evidence[1].Snippet, "before ") ||
		rep.Evidence[2].Tool != "ask-ops" || !strings.HasPrefix(rep.Evidence[2].Snippet, "after ") {
		t.Fatalf("快照证据序/形态不符: %+v", rep.Evidence)
	}
	if !strings.Contains(rep.Summary, "全部执行成功") || rep.Confidence != protocol.ConfidenceHigh {
		t.Fatalf("快照不应改变步骤级判定: %s | %s", rep.Summary, rep.Confidence)
	}

	// 仅 after（before 采集失败）：如实标注无对照
	rep2 := VerifyReport(plan, exec, Snapshots{After: `{"loadavg":"0.2"}`})
	if !strings.Contains(rep2.Evidence[1].Interpretation, "无对照") {
		t.Fatalf("缺 before 应标注无对照: %s", rep2.Evidence[1].Interpretation)
	}

	// 不带快照（dry-run/旧调用形态）：证据仍只有汇总条
	rep3 := VerifyReport(plan, exec)
	if len(rep3.Evidence) != 1 {
		t.Fatalf("无快照应只有汇总证据: %d", len(rep3.Evidence))
	}
}

func TestVerifyReportLoadWatch(t *testing.T) {
	plan := planWithSteps("systemctl restart nginx")
	exec := &protocol.Report{
		ExecutedSteps: protocol.StringList{"workflow/heal-execute"},
		Evidence:      []protocol.Evidence{shellEvidence("systemctl restart nginx", 0)},
	}
	// 负载翻倍且涨幅 >1：high 降 medium + needs_followup（macOS/Linux 两种格式都识别）
	rep := VerifyReport(plan, exec, Snapshots{
		Before: `{"loadavg":"===\n11:29 up 6 days, load averages: 1.00 1.00 1.00\n"}`,
		After:  `{"loadavg":"===\n11:31 up 6 days, load average: 3.50, 3.00, 2.00\n"}`,
	})
	if rep.Confidence != protocol.ConfidenceMedium {
		t.Fatalf("负载翻倍应降 medium，得到: %s", rep.Confidence)
	}
	if len(rep.NeedsFollowup) != 1 || !strings.Contains(rep.NeedsFollowup[0], "负载上升") {
		t.Fatalf("应出负载跟进提示: %v", rep.NeedsFollowup)
	}
	if !strings.Contains(rep.Summary, "负载显著上升") {
		t.Fatalf("summary 应标注负载上升: %s", rep.Summary)
	}

	// 负载持平/小波动：维持 high，无提示
	rep2 := VerifyReport(plan, exec, Snapshots{
		Before: `{"loadavg":"load averages: 4.00 4.00 4.00"}`,
		After:  `{"loadavg":"load averages: 4.20 4.10 4.05"}`,
	})
	if rep2.Confidence != protocol.ConfidenceHigh || len(rep2.NeedsFollowup) != 0 {
		t.Fatalf("负载平稳不应降级: %s | %v", rep2.Confidence, rep2.NeedsFollowup)
	}

	// 快照解析不出 load（字段缺失）：不动报告
	rep3 := VerifyReport(plan, exec, Snapshots{Before: `{"mem":"ok"}`, After: `{"mem":"ok"}`})
	if rep3.Confidence != protocol.ConfidenceHigh {
		t.Fatalf("解析失败不应降级: %s", rep3.Confidence)
	}
}

func TestLoadFromSnapshotFormats(t *testing.T) {
	cases := []struct {
		in   string
		want float64
		ok   bool
	}{
		{"load averages: 8.35 8.47 6.66", 8.35, true},     // macOS
		{"load average: 0.52, 1.20, 0.90", 0.52, true},    // Linux
		{"Load Averages: 2.5 2.4 2.3", 2.5, true},         // 大小写
		{"前缀文字\nload averages: 1.10 1.2 1.3", 1.10, true}, // 带前缀
		{"no load here", 0, false},                        // 无字段
		{"load average: N/A", 0, false},                   // 无数字
	}
	for _, c := range cases {
		got, ok := loadFromSnapshot(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("loadFromSnapshot(%q) = %v,%v 期望 %v,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}
