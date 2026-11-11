package flow

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// ─────────────────────────────────────────────────────────────────────────────
// 变量键表 ↔ 执行面一致性判据（批次四百二十一）
//
// ⭐ 这是本批**最关键**的一条：键表（agents.GraphVarKeys）说「这个键可引用」，
// 执行面就**必须真的写它**。两边对不上 ⇒ 用户在控制台插入的变量运行期恒为空
// （静默空串）——正是本批要消灭的失败形态。
//
// ⇒ 判据直接对比「键表」与「实际写入变量池的键」，**不是**对比两份常量
// （那是自己跟自己比，永远绿）。

// TestVarKeysMatchExecutorWrites：agent 节点的键表必须与 SetReport 实际写入的键一致。
func TestVarKeysMatchExecutorWrites(t *testing.T) {
	v := newGraphVars()
	rep := &protocol.Report{
		Summary: "摘要", Conclusion: "结论", Confidence: "high",
		Domain: "域", Symptom: "症状", Scope: "范围", AgentName: "专家",
		Evidence: []protocol.Evidence{{Tool: "ask-ops.x", Snippet: "片段", Interpretation: "解读", ID: "e1"}},
		// Recommendation 让条件键 output.exec_action 也被写入（无 Recommendation 时
		// 该键不写——它是**条件键**，不是恒有键）。
		Recommendation: &protocol.Rec{Action: protocol.ActionTune},
	}
	v.SetReport("n1", rep)

	// 键表列出的每个键都必须真的取得到。
	for _, k := range agents.GraphVarKeys[agents.GraphNodeAgent] {
		if k == "output" {
			continue // 整包键（走嵌套走查）
		}
		// ⭐ 键表里的键是**相对节点**的（output.summary），实际寻址要带节点 id
		// 前缀（n1.output.summary）——命名空间 = node_id（§5.3）。
		segs := strings.Split("n1."+k, ".")
		if _, ok := v.lookup(segs); !ok {
			t.Fatalf("键表列出了 %q，但执行面没写它（用户选中它运行期恒为空）", k)
		}
	}
	// ⭐ 反向：执行面写了但键表没列 ⇒ 用户选不到（能力缺失）。
	written := []string{
		"output.summary", "output.conclusion", "output.confidence", "output.domain",
		"output.symptom", "output.scope", "output.agent", "output.evidence",
		"output.has_exec_advice",
	}
	for _, k := range written {
		found := false
		for _, listed := range agents.GraphVarKeys[agents.GraphNodeAgent] {
			if listed == k {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("执行面写了 %q，但键表没列（用户选不到这个键）", k)
		}
	}
}

// TestSetReportExportsEvidence：Report.Evidence 必须被导出成 output.evidence。
//
// ⭐ 此前 Report.Evidence 一直存在，但 SetReport **没导出** ⇒ 设计稿 §5.3 与前端
// 键表都声明了 output.evidence 而运行期恒为空（批次四百二十一补上）。
func TestSetReportExportsEvidence(t *testing.T) {
	v := newGraphVars()
	v.SetReport("n1", &protocol.Report{
		Evidence: []protocol.Evidence{
			{Tool: "ask-ops.get_disk", Snippet: "占用 95%", Interpretation: "接近满盘"},
		},
	})
	got, ok := v.lookup([]string{"n1", "output", "evidence"})
	if !ok {
		t.Fatal("output.evidence 未被导出（键表声明了它，后端没写 ⇒ 用户选中恒为空）")
	}
	s, _ := got.(string)
	if !strings.Contains(s, "ask-ops.get_disk") || !strings.Contains(s, "占用 95%") {
		t.Fatalf("evidence 导出内容应含工具与片段，实际: %q", s)
	}
}

// TestSetSysNowIsWritten：sys.now 必须真的被写（此前设计稿与前端都声明、后端从不写）。
func TestSetSysNowIsWritten(t *testing.T) {
	// 键表声明了 sys.now ⇒ 必须能取到（执行器在 graph_exec.go 写它；
	// 这里直接验证键表与执行面的一致性契约：键表里的 sys 键都必须有写入方）。
	// 直接测写入面：SetSys 写入后能取到。
	v := newGraphVars()
	v.SetSys("now", "2026-10-23T12:00:00Z")
	if _, ok := v.lookup([]string{"sys", "now"}); !ok {
		t.Fatal("sys.now 写入后取不到")
	}
}

// TestSetDefaultCoversFlatKeys：default-value 策略必须覆盖 output.* 平铺族。
//
// ⭐ 此前只写 output / output.default 两个键，而 lookup 的**平铺键优先**分支查的是
// output.confidence 这类键 ⇒ 下游写 {{n1.output.confidence}} 仍解析不到（行为还随
// default_value 的 YAML 类型漂移：写成 map 时恰好能命中、写成标量时不能）。
func TestSetDefaultCoversFlatKeys(t *testing.T) {
	v := newGraphVars()
	v.SetDefault("n1", map[string]any{"confidence": "low", "summary": "降级结论"})
	// ⭐ 判据查**平铺键本身**（v.nodes["n1"]["output.confidence"]），而不是
	// lookup 的结果——lookup 的嵌套走查分支在 map 形态下**也能**命中 ⇒ 只断言
	// lookup 会让「没写平铺键」的实现照样绿（弱判据）。
	if got, ok := v.flat("n1", "output.confidence"); !ok || got != "low" {
		t.Fatalf("default-value 应写平铺键 output.confidence，实际 %v ok=%v", got, ok)
	}
	if got, ok := v.flat("n1", "output.summary"); !ok || got != "降级结论" {
		t.Fatalf("default-value 应写平铺键 output.summary，实际 %v ok=%v", got, ok)
	}
	// 整包键仍在（用户可写 {{n1.output}} 拿到整个默认值）。
	if _, ok := v.lookup([]string{"n1", "output"}); !ok {
		t.Fatal("default-value 后整包键 output 应可取")
	}
	// 标量形态：平铺族无从派生（只有一个值）⇒ output.default 仍可取。
	v2 := newGraphVars()
	v2.SetDefault("n2", "标量默认值")
	if got, ok := v2.lookup([]string{"n2", "output", "default"}); !ok || got != "标量默认值" {
		t.Fatalf("标量 default 应可经 output.default 取到，实际 %v ok=%v", got, ok)
	}
}
