package scheduler

// 链 v2 节点层单测：条件判定域（confidence/has_exec_advice/keyword）、工具引用解析、
// 模板渲染。节点执行的集成行为（分支走向/闸门等待）由 e2e 链模板段覆盖。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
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
	if s, n, ok := splitChainToolRef("ask-ops.get_performance_snapshot"); !ok || s != "ask-ops" || n != "get_performance_snapshot" {
		t.Fatalf("合法引用解析失败: %s %s %v", s, n, ok)
	}
	for _, bad := range []string{"", ".tool", "server.", "nodot"} {
		if _, _, ok := splitChainToolRef(bad); ok {
			t.Errorf("%q 应非法", bad)
		}
	}
}

func TestChainRender(t *testing.T) {
	st := &chainRunState{input: "查磁盘", chainSlug: "workflow/custom/a"}
	st.last = &protocol.Report{Summary: "占用 95%"}
	got := chainRender("主机 {{host}} 输入 {{input}} 摘要 {{summary}}", st, "h1")
	if got != "主机 h1 输入 查磁盘 摘要 占用 95%" {
		t.Fatalf("渲染失真: %q", got)
	}
	if v, ok := chainRenderValue("{{host}}", st, "h2").(string); !ok || v != "h2" {
		t.Fatalf("值渲染失真: %v", v)
	}
}
