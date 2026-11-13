package flow

// 链 v2 节点层单测：条件判定域（confidence/has_exec_advice/keyword）、工具引用解析、
// 模板渲染。节点执行的集成行为（分支走向/闸门等待）由 e2e 链模板段覆盖。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"

	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func chainRep(conf string, action string) *protocol.Report {
	r := &protocol.Report{Confidence: conf, Summary: "内存占用高"}
	if action != "" {
		r.Recommendation = &protocol.Rec{Action: action}
	}
	return r
}

func TestEvalChainWhen(t *testing.T) {
	low := chainRep("low", "")
	highExec := chainRep("high", protocol.ActionTune)
	cases := []struct {
		name  string
		w     agents.ChainWhen
		input string
		last  *protocol.Report
		want  bool
	}{
		{"置信度eq命中", agents.ChainWhen{Field: "confidence", Op: "eq", Value: "low"}, "x", low, true},
		{"置信度eq未命中", agents.ChainWhen{Field: "confidence", Op: "eq", Value: "low"}, "x", highExec, false},
		{"置信度ne", agents.ChainWhen{Field: "confidence", Op: "ne", Value: "low"}, "x", highExec, true},
		{"置信度in", agents.ChainWhen{Field: "confidence", Op: "in", Value: []string{"low", "medium"}}, "x", low, true},
		{"无报告视为空", agents.ChainWhen{Field: "confidence", Op: "eq", Value: ""}, "x", nil, true},
		{"有执行建议", agents.ChainWhen{Field: "has_exec_advice", Op: "eq", Value: true}, "x", highExec, true},
		{"无执行建议", agents.ChainWhen{Field: "has_exec_advice", Op: "eq", Value: false}, "x", low, true},
		{"建议判定不匹配", agents.ChainWhen{Field: "has_exec_advice", Op: "eq", Value: true}, "x", low, false},
		{"关键词输入命中", agents.ChainWhen{Field: "keyword", Op: "contains", Value: []string{"OOM"}}, "机器 OOM 了", nil, true},
		{"关键词摘要命中", agents.ChainWhen{Field: "keyword", Op: "contains", Value: []string{"占用"}}, "x", low, true},
		{"关键词未命中", agents.ChainWhen{Field: "keyword", Op: "contains", Value: []string{"磁盘"}}, "x", low, false},
	}
	for _, c := range cases {
		if got := evalChainWhen(c.w, c.input, c.last); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestSplitChainToolRef(t *testing.T) {
	if s, n, ok := agents.SplitChainToolRef("ask-ops.get_performance_snapshot"); !ok || s != "ask-ops" || n != "get_performance_snapshot" {
		t.Fatalf("合法引用解析失败: %s %s %v", s, n, ok)
	}
	for _, bad := range []string{"", ".tool", "server.", "nodot"} {
		if _, _, ok := agents.SplitChainToolRef(bad); ok {
			t.Errorf("%q 应非法", bad)
		}
	}
}

func TestChainRender(t *testing.T) {
	st := &contract.ChainRunState{Input: "查磁盘", ChainSlug: "workflow/custom/a"}
	st.Last = &protocol.Report{Summary: "占用 95%"}
	got := chainRender("主机 {{host}} 输入 {{input}} 摘要 {{summary}}", st, "h1")
	if got != "主机 h1 输入 查磁盘 摘要 占用 95%" {
		t.Fatalf("渲染失真: %q", got)
	}
	if v, ok := chainRenderValue("{{host}}", st, "h2").(string); !ok || v != "h2" {
		t.Fatalf("值渲染失真: %v", v)
	}
}

// TestChainRenderFollowups {{followups}} 模板变量（批次一百二十七）：结构化接力指令
// 优先、回退 needs_followup、无报告为空。
func TestChainRenderFollowups(t *testing.T) {
	st := &contract.ChainRunState{Input: "查磁盘", ChainSlug: "workflow/custom/a"}
	st.Last = &protocol.Report{Followups: []protocol.Followup{{By: "workflow/x", What: "重跑链"}}}
	if got := chainRender("待办：{{followups}}", st, "h"); got != "待办：workflow/x: 重跑链" {
		t.Fatalf("结构化 followups 渲染失真: %q", got)
	}
	st.Last = &protocol.Report{NeedsFollowup: protocol.StringList{"旧字符串"}}
	if got := chainRender("待办：{{followups}}", st, "h"); got != "待办：旧字符串" {
		t.Fatalf("回退 needs_followup 失真: %q", got)
	}
	st.Last = nil
	if got := chainRender("待办：{{followups}}", st, "h"); got != "待办：" {
		t.Fatalf("无报告应为空: %q", got)
	}
}

// TestChainLowestUnknownAsLowest 木桶语义：白名单外的置信度按最低档参与（不能冒充
// 最高）；平手取先出现者——condition 判定域确定性可重放（2026-09-21 审计收口）。
func TestChainLowestUnknownAsLowest(t *testing.T) {
	reports := []protocol.Report{
		{Confidence: protocol.ConfidenceHigh, Summary: "a"},
		{Confidence: "unknown", Summary: "b"}, // 白名单外：必须当选最低
	}
	low := chainLowest(reports)
	if low == nil || low.Summary != "b" {
		t.Fatalf("未知置信度未按最低档处理: %+v", low)
	}
	all := []protocol.Report{{Confidence: protocol.ConfidenceLow, Summary: "x"}, {Confidence: protocol.ConfidenceMedium, Summary: "y"}}
	if low := chainLowest(all); low == nil || low.Summary != "x" {
		t.Fatalf("正常档位木桶失真: %+v", low)
	}
}

// TestExecChainStepsHostRender 主干 agent 节点模板 {{host}} 必须渲染会话主机
// （与并行分支/execute/approval 同一语义；此前主干传空串——2026-09-21 审计修复）。
// 这里只验渲染取值口径：chainRender 的 host 实参在 execChainSteps 内为 sess.Host。
func TestExecChainStepsHostRender(t *testing.T) {
	st := &contract.ChainRunState{Input: "磁盘告警", ChainSlug: "workflow/custom/a"}
	got := chainRender("检查 {{host}} 的 {{input}}", st, "kylin-39")
	if got != "检查 kylin-39 的 磁盘告警" {
		t.Fatalf("主干 host 渲染失真: %q", got)
	}
}
