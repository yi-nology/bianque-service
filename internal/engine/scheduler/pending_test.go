// 挂起态结构化单测（批次一百一十八 E 项）：三代格式一进一出——新 JSON 往返、
// 前缀协议存量行懒解析、裸关键词既有语义；状态机四态词表一致性。
package scheduler

import "testing"

func TestParsePendingStateThreeGenerations(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want PendingState
	}{
		{"空值", "", PendingState{}},
		{"新JSON·term", `{"k":"term","w":"负载","o":"workflow/fault-diagnosis","p":"1"}`,
			PendingState{Kind: "term", Word: "负载", Orig: "workflow/fault-diagnosis", Plan: "1"}},
		{"新JSON·done", `{"k":"done","w":"负载"}`, PendingState{Kind: "done", Word: "负载"}},
		{"新JSON·target", `{"k":"target","st":"cluster","o":"specialists/k8s-health","p":"0"}`,
			PendingState{Kind: "target", Stage: "cluster", Orig: "specialists/k8s-health", Plan: "0"}},
		{"新JSON·disambig", `{"k":"disambig","w":"审计"}`, PendingState{Kind: "disambig", Word: "审计"}},
		{"存量·term前缀", "@term:负载|workflow/fault-diagnosis|0",
			PendingState{Kind: "term", Word: "负载", Orig: "workflow/fault-diagnosis", Plan: "0"}},
		{"存量·term前缀旧格式无管道", "@term:负载", PendingState{Kind: "term", Word: "负载"}},
		{"存量·done前缀", "@done:负载", PendingState{Kind: "done", Word: "负载"}},
		{"存量·target前缀", "@target:host|workflow/fault-diagnosis|1",
			PendingState{Kind: "target", Stage: "host", Orig: "workflow/fault-diagnosis", Plan: "1"}},
		{"存量·裸关键词", "审计", PendingState{Kind: "disambig", Word: "审计"}},
	}
	for _, c := range cases {
		if got := ParsePendingState(c.in); got != c.want {
			t.Errorf("%s: ParsePendingState(%q) = %+v, 期望 %+v", c.name, c.in, got, c.want)
		}
	}
}

// TestPendingRoundTrip 编码→解析恒等（列内容唯一合法形态=PendingState JSON）。
func TestPendingRoundTrip(t *testing.T) {
	for _, ps := range []PendingState{
		{Kind: "term", Word: "负载", Orig: "workflow/fault-diagnosis", Plan: "1"},
		{Kind: "done", Word: "磁盘满"},
		{Kind: "target", Stage: "ask", Orig: "specialists/k8s-health", Plan: "0"},
		{Kind: "disambig", Word: "审计"},
	} {
		if got := ParsePendingState(EncodePending(ps)); got != ps {
			t.Errorf("往返不等: %+v → %q → %+v", ps, EncodePending(ps), got)
		}
	}
}
