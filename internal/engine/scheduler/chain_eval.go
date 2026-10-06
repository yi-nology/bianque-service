// 链节点求值/渲染助手（自 chain_nodes.go 拆出）：condition 判定域（evalChainWhen/
// chainCmp）、模板渲染（chainRender 族）与报告摘要/置信度提取——全部确定性纯函数。
package scheduler

import (
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/agentkit/textutil"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// evalChainWhen 条件判定（spec §3 判定域）：确定性、可重放；判定对象=最近一份产出报告。
func evalChainWhen(w agents.ChainWhen, input string, last *protocol.Report) bool {
	switch w.Field {
	case "confidence":
		val := ""
		if last != nil {
			val = strings.ToLower(last.Confidence)
		}
		return chainCmp(w.Op, val, w.Value)
	case "has_exec_advice":
		got := last != nil && last.Recommendation != nil && last.Recommendation.Action != protocol.ActionNone
		want := false
		if b, ok := w.Value.(bool); ok {
			want = b
		}
		return got == want
	case "keyword":
		hay := strings.ToLower(input)
		if last != nil {
			hay += " " + strings.ToLower(last.Summary)
		}
		for _, kw := range chainStringList(w.Value) {
			if kw != "" && strings.Contains(hay, strings.ToLower(kw)) {
				return true
			}
		}
		return false
	}
	return false
}

// chainWhenOps 条件判定算子注册表（此前 chainCmp switch，2026-10-04 收口）：判定域
// 归 evalChainWhen 按字段分派，算子语义单源本表——新算子加一行即生效。
var chainWhenOps = map[string]func(got string, want any) bool{
	"eq": func(got string, want any) bool { return got == strings.ToLower(chainString(want)) },
	"ne": func(got string, want any) bool { return got != strings.ToLower(chainString(want)) },
	"in": func(got string, want any) bool {
		for _, v := range chainStringList(want) {
			if got == strings.ToLower(v) {
				return true
			}
		}
		return false
	},
}

func chainCmp(op, got string, want any) bool {
	fn, ok := chainWhenOps[op]
	return ok && fn(got, want)
}

func chainString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func chainStringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{t}
	}
	return nil
}

// chainRender 模板渲染：{{input}}/{{host}}/{{summary}}/{{followups}}
// （summary=最近报告摘要；followups=最近报告的待跟进单行，结构化优先回退 needs_followup；
// 无则空串）。
func chainRender(tpl string, st *chainRunState, host string) string {
	r := strings.NewReplacer(
		"{{input}}", st.input,
		"{{host}}", host,
		"{{summary}}", summaryOf(st.last),
		"{{followups}}", followupsOf(st.last),
	)
	return r.Replace(tpl)
}

func chainRenderValue(v any, st *chainRunState, host string) any {
	if s, ok := v.(string); ok {
		return chainRender(s, st, host)
	}
	return v
}

func summaryOf(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	return rep.Summary
}

// followupsOf 最近报告的待跟进单行（批次一百二十七；与注入视图 followupsLine 同源，
// runner.FollowupsLine 导出包装——链模板作者可在下游节点指令里点名接力事项）。
func followupsOf(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	return runner.FollowupsLine(rep)
}

func confidenceString(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	return rep.Confidence
}

// splitChainToolRef "server.tool" → (server, tool)；server 名允许含点（取首个点分段——
// conf mcp.servers 键与工具真名的现有命名下，工具真名不含点）。
func splitChainToolRef(ref string) (server, name string, ok bool) {
	i := strings.Index(ref, ".")
	if i <= 0 || i == len(ref)-1 {
		return "", "", false
	}
	return ref[:i], ref[i+1:], true
}

// chainNodeLabel skip 留痕行的展示标签（时间线可读性优先）。
func chainNodeLabel(node agents.ChainStep) string {
	switch agents.ChainStepType(node) {
	case "agent":
		return node.Agent
	case "tool":
		return node.Tool
	default:
		return "chain:" + agents.ChainStepType(node)
	}
}

func chainNodeTypeOf(node agents.ChainStep) string {
	switch agents.ChainStepType(node) {
	case "approval":
		return "approval"
	case "notify":
		return "notify"
	case "execute":
		return "execute"
	default:
		return "readonly"
	}
}

// resumeReplay 断点续跑复用（批次三十八）：path+ref 双重比对命中 → 直接采信上一轮
// 报告回放（不建环节行不烧 LLM），画布以 reused 标记留痕；agent/tool 双节点共用。
// 返回 false = 无可复用报告（照常执行）。
func (s *Scheduler) resumeReplay(sess *model.Session, st *chainRunState, path, ref, nodeType string) bool {
	n, ok := st.resume[path]
	if !ok || n.Ref != ref {
		return false
	}
	var rep protocol.Report
	if err := json.Unmarshal([]byte(n.Report), &rep); err != nil {
		return false
	}
	st.append(&rep)
	s.pubChainNode(sess, st, path, nodeType, "succeeded", map[string]any{"reused": true})
	metrics.ObserveChainNode(nodeType, "reused")
	return true
}

func chainStepTypeOf(node agents.ChainStep) string { return agents.ChainStepType(node) }

// firstLineN 截前 N 字符（rune 安全截断单源 textutil.TruncEllipsis；此前按字节切
// 多字节字符产生非法 UTF-8，落事件 payload 变乱码）。
func firstLineN(s string, n int) string {
	return textutil.TruncEllipsis(strings.TrimSpace(s), n)
}
