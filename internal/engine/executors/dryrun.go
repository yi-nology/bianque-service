// Package executors 方案执行与处置验证：heal-execute 双模式（DryRun 留痕 / RealRun 真执行，
// 由调度器按 MCP 池是否装配选择）；post-verify 基于执行留痕做步骤级核验。
package executors

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// PublishFn 执行留痕事件回调（调度器注入 eventbus.Publish 绑定会话/案例参数后的闭包）。
type PublishFn func(typ, level string, payload map[string]any)

// DryRun 执行已批准方案（dry-run）：逐步骤校验与留痕，产出执行报告。
// 真实写执行 Phase② 接 terminal-assistant MCP + server 端黑名单；token 已由调度器核销。
func DryRun(ctx context.Context, plan *protocol.Report, publish PublishFn) (*protocol.Report, error) {
	if plan == nil || plan.Recommendation == nil || len(plan.Recommendation.Steps) == 0 {
		return nil, ekiterrors.New("dry-run: 方案为空或无执行步骤")
	}
	for i, step := range plan.Recommendation.Steps {
		if publish != nil {
			publish(eventbus.EventExecutionDryrun, "warn", map[string]any{
				"seq":  i + 1,
				"cmd":  step,
				"mode": "dry-run",
				"note": "Phase① 不真实执行；Phase② 经 terminal-assistant MCP + 黑名单执行",
			})
		}
	}
	rep := &protocol.Report{
		AgentName:  "自愈执行Agent",
		Domain:     "自愈执行",
		Symptom:    plan.Symptom,
		Conclusion: fmt.Sprintf("dry-run 完成：%d 个步骤结构校验通过（未真实执行）", len(plan.Recommendation.Steps)),
		Evidence: []protocol.Evidence{{
			Tool:           "dry-run",
			Snippet:        fmt.Sprintf("steps=%d rollback_steps=%d mode=dry-run", len(plan.Recommendation.Steps), len(plan.RollbackSteps)),
			Interpretation: "执行留痕（审批凭据已核销）",
		}},
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     protocol.ConfidenceMedium,
		Summary:        "已按审批通过方案完成 dry-run 执行留痕；真实执行 Phase② 接入",
		Scope:          "in",
		ExecutedSteps:  []string{"workflow/heal-execute"},
	}
	return rep, nil
}

// Snapshots 处置执行前后采集的 ask-ops 性能快照原文（空 = 未采集/采集失败，报告中如实标注）。
type Snapshots struct {
	Before string
	After  string
}

// VerifyReport 处置验证：按方案步骤逐条比对执行留痕——RealRun 的 evidence 以
// "cmd=<步骤> exit=<码>" 形态落笔，按步骤文本前缀精确配对；任一步骤缺留痕或非零
// 退出即未通过，不以"留痕非空"整体放行（不美化、不编造）。真实前后状态对比以
// 快照证据透出（snapshots，供人工复核），指标级自动判定待后续接入。
func VerifyReport(plan, exec *protocol.Report, snapshots ...Snapshots) *protocol.Report {
	snapEv := snapshotEvidence(snapshots)
	steps := []string{}
	if plan != nil && plan.Recommendation != nil {
		steps = plan.Recommendation.Steps.Std()
	}
	if exec == nil || len(exec.ExecutedSteps) == 0 {
		return verifyVerdict(plan, "未验证：执行留痕缺失，建议人工复检", protocol.ConfidenceLow,
			"exec_steps=0", verifyBoundaryNote, snapEv...)
	}
	// 收集真执行留痕：evidence.snippet 前缀与步骤文本配对（引号形态与 RealRun 的 %q 一致）。
	exits := make(map[string]int, len(steps))
	dryRun := false
	for _, ev := range exec.Evidence {
		switch ev.Tool {
		case "dry-run":
			dryRun = true
		case "shell_execute":
			for _, s := range steps {
				prefix := "cmd=" + strconv.Quote(s) + " exit="
				if rest, ok := strings.CutPrefix(ev.Snippet, prefix); ok {
					if n := leadingInt(rest); n >= 0 {
						exits[s] = n
					}
				}
			}
		}
	}
	switch {
	case len(steps) == 0:
		return verifyVerdict(plan, "未验证：方案无可执行步骤，建议人工复检", protocol.ConfidenceLow,
			fmt.Sprintf("exec_steps=%d plan_steps=0", len(exec.ExecutedSteps)), verifyBoundaryNote, snapEv...)
	case len(exits) > 0:
		var missing, failed []string
		verified := 0
		for _, s := range steps {
			exit, done := exits[s]
			switch {
			case !done:
				missing = append(missing, s)
			case exit != 0:
				failed = append(failed, s)
			default:
				verified++
			}
		}
		if len(missing) == 0 && len(failed) == 0 {
			out := verifyVerdict(plan,
				fmt.Sprintf("通过：%d 个步骤全部执行成功（exit=0）", len(steps)), protocol.ConfidenceHigh,
				fmt.Sprintf("steps=%d verified=%d failed=0 missing=0", len(steps), verified),
				"步骤级留痕比对（cmd + exit 码）；"+verifyBoundaryNote, snapEv...)
			applyLoadWatch(out, snapshots)
			return out
		}
		detail := fmt.Sprintf("executed=%d", verified)
		if len(failed) > 0 {
			detail += fmt.Sprintf(" failed=%s", textutil.TruncEllipsis(strconv.Quote(strings.Join(failed, "; ")), 120))
		}
		if len(missing) > 0 {
			detail += fmt.Sprintf(" missing=%s", textutil.TruncEllipsis(strconv.Quote(strings.Join(missing, "; ")), 120))
		}
		return verifyVerdict(plan, "未通过：部分步骤留痕异常（非零退出/缺留痕），建议人工复检",
			protocol.ConfidenceLow, detail, "步骤级留痕比对（cmd + exit 码）；"+verifyBoundaryNote, snapEv...)
	case dryRun:
		rollback := 0
		if plan != nil {
			rollback = len(plan.RollbackSteps)
		}
		// 低置信：dry-run 没有真实执行，处置结果未经验证——不能给 Medium「通过」，
		// 否则无人值守的自动化视角下「批准的修复根本没真执行」完全静默（会话
		// succeeded、无 needs_review、FR-12 不推送）。低置信接入既有机制：验证环节
		// 落 failed（环节树红叉）+ 会话 needs_review + 自动化按需推送。
		return verifyVerdict(plan, "未真实执行（dry-run 留痕完整）：处置未落盘、结果未经验证，需人工复核或恢复真执行通道后重跑",
			protocol.ConfidenceLow,
			fmt.Sprintf("steps=%d rollback_steps=%d mode=dry-run", len(steps), rollback),
			"dry-run 留痕核验（不产生系统副作用）；"+verifyBoundaryNote, snapEv...)
	default:
		return verifyVerdict(plan, "未验证：执行留痕无步骤记录，建议人工复检", protocol.ConfidenceLow,
			fmt.Sprintf("exec_steps=%d plan_steps=%d", len(exec.ExecutedSteps), len(steps)), verifyBoundaryNote, snapEv...)
	}
}

// verifyBoundaryNote 验证能力边界：指标级自动判定现覆盖负载维度（前后 loadavg 对比），
// 其余维度以证据透出供人工复核。
const verifyBoundaryNote = "指标自动判定限负载维度，其余以证据透出供人工复核"

// applyLoadWatch 负载监视（指标级自动判定，仅此一维，判定阈值刻意保守）：处置后 1 分钟
// load 较处置前翻倍且绝对涨幅 >1.0 时，置信降为 medium 并出跟进提示——只降级提示，
// 不翻转成功判定（步骤留痕真实；负载上升可能是处置的预期副作用，如服务启动预热）。
// 无快照/解析失败一律不动报告。
func applyLoadWatch(rep *protocol.Report, snapshots []Snapshots) {
	if rep.Confidence != protocol.ConfidenceHigh || len(snapshots) == 0 {
		return
	}
	before, ok1 := loadFromSnapshot(snapshots[0].Before)
	after, ok2 := loadFromSnapshot(snapshots[0].After)
	if !ok1 || !ok2 || after <= before*2 || after-before <= 1.0 {
		return
	}
	rep.Confidence = protocol.ConfidenceMedium
	rep.NeedsFollowup = protocol.StringList{fmt.Sprintf(
		"处置后负载上升（%.2f → %.2f）：可能是处置预期副作用（如服务启动预热），建议人工确认已回落", before, after)}
	rep.Summary += "；负载显著上升待人工确认"
}

// loadFromSnapshot 从快照文本解析 1 分钟 load（uptime 形态 "load average(s): a, b, c"，
// 兼容 averages/average 两种拼写）；无该段或无数字返回 false。
func loadFromSnapshot(s string) (float64, bool) {
	i := strings.Index(strings.ToLower(s), "load average")
	if i < 0 {
		return 0, false
	}
	rest := strings.TrimLeft(s[i+len("load average"):], "s:： \t")
	j := 0
	for j < len(rest) && (rest[j] == '.' || (rest[j] >= '0' && rest[j] <= '9')) {
		j++
	}
	if j == 0 {
		return 0, false
	}
	n, err := strconv.ParseFloat(rest[:j], 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// snapshotEvidence 前后快照转证据条目（snippet ≤200 契约；原文可能超长，截断取头部——
// get_performance_snapshot 的头部即 loadavg/内存关键段）。
func snapshotEvidence(snapshots []Snapshots) []protocol.Evidence {
	if len(snapshots) == 0 {
		return nil
	}
	s := snapshots[0]
	var ev []protocol.Evidence
	if s.Before != "" {
		ev = append(ev, protocol.Evidence{Tool: "ask-ops",
			Snippet:        "before " + textutil.TruncEllipsis(s.Before, 192),
			Interpretation: "处置前性能快照（对比参照）"})
	}
	if s.After != "" {
		interp := "处置后性能快照（与 before 对照复核处置效果）"
		if s.Before == "" {
			interp = "处置后性能快照（处置前快照采集失败，无对照）"
		}
		ev = append(ev, protocol.Evidence{Tool: "ask-ops",
			Snippet:        "after " + textutil.TruncEllipsis(s.After, 192),
			Interpretation: interp})
	}
	return ev
}

// verifyVerdict 以统一措辞组装验证报告（evidence tool 恒 post-verify，action 恒 none）。
func verifyVerdict(plan *protocol.Report, verdict, conf, snippet, interp string, extra ...protocol.Evidence) *protocol.Report {
	symptom := ""
	if plan != nil {
		symptom = plan.Symptom
	}
	return &protocol.Report{
		AgentName:      "处置验证Agent",
		Domain:         "验证",
		Symptom:        symptom,
		Conclusion:     "处置验证" + verdict,
		Evidence:       append([]protocol.Evidence{{Tool: "post-verify", Snippet: snippet, Interpretation: interp}}, extra...),
		Recommendation: &protocol.Rec{Action: protocol.ActionNone},
		Confidence:     conf,
		Summary:        verdict,
		Scope:          "in",
		ExecutedSteps:  []string{"compliance/post-verify"},
	}
}

// leadingInt 解析前导十进制数字（无数字返回 -1）；exit 码取自 snippet 前缀后的首个整数字段。
func leadingInt(s string) int {
	n, i := 0, 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int(s[i]-'0')
		i++
	}
	if i == 0 {
		return -1
	}
	return n
}
