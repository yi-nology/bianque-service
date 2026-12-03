package agents

import (
	"strings"
	"testing"
)

// ─────────────────────────────────────────────────────────────────────────────
// 变量键表判据（批次四百二十一）
//
// # 这族缺陷是什么
//
// 「下游可引用的产出键」此前只有**前端手抄**的一份 ⇒ 与后端实际写入面**双向漂移**：
//
//	前端给了、后端不写：output.evidence（Report.Evidence 明明存在，只是没导出）、
//	                    sys.now（后端从不写时间戳）；
//	后端写了、前端给不出：output.domain / output.symptom / output.scope /
////	                    output.agent / output.exec_action；
//	两边都错：approval / notify / execute **不写任何变量**，前端却给了 output。
//
// ⇒ 用户在控制台插进去的变量**运行期可能恒为空**（静默空串），该给的键反而选不到。
//
// ⇒ 修法：键表落成**单一事实源**（本文件的 GraphVarKeys），执行面按它写、
// 导出面导出它、控制台消费它 ⇒ 三处一份。
//
// ⭐ 判据要点名「键名」而不只是「有键表」——键名错了，用户插进去的变量照样是空的。

// TestGraphVarKeysNoPhantomKeys：键表里**不得**出现后端不写的键。
//
// ⭐ 这是「前端手抄」那种漂移的**反面**判据：键表多一个键 ⇒ 用户能选到它、
// 运行期却是空串（静默）⇒ 比不提供更坏。
func TestGraphVarKeysNoPhantomKeys(t *testing.T) {
	// 键表不得给出「后端不写任何变量」的节点类型的 output 键。
	for _, typ := range []string{GraphNodeApproval, GraphNodeNotify, GraphNodeExecute} {
		for _, k := range GraphVarKeys[typ] {
			if strings.HasPrefix(k, "output") {
				t.Fatalf("节点类型 %s 不写任何变量，键表不该给 %q（用户选中它运行期恒为空）", typ, k)
			}
		}
	}
	// 系统变量不得有后端不写的键（sys.now 本批已补实现，见执行面判据）。
	known := map[string]bool{
		"sys.input": true, "sys.host": true, "sys.session_id": true,
		"sys.chain": true, "sys.now": true,
	}
	for _, v := range GraphSysVars {
		if !known[v] {
			t.Fatalf("系统变量 %q 不在已知集合里（后端写不出来 ⇒ 用户选中恒为空）", v)
		}
	}
}

// TestGraphVarKeysCoverBackendWrites：键表必须**覆盖**后端写入面。
//
// ⭐ 反向判据：键表少一个后端写了的键 ⇒ 用户选不到该键（能力缺失）。
func TestGraphVarKeysCoverBackendWrites(t *testing.T) {
	// agent 节点写入面（graph_vars.go 的 SetReport）+ 后端补的 evidence。
	for _, k := range []string{
		"output.summary", "output.conclusion", "output.confidence", "output.domain",
		"output.symptom", "output.scope", "output.agent", "output.evidence",
		"output.has_exec_advice",
	} {
		if !containsKey(GraphVarKeys[GraphNodeAgent], k) {
			t.Fatalf("agent 键表缺 %q（后端写了这个键，用户却选不到）", k)
		}
	}
	// tool / condition 节点写入面。
	for _, k := range []string{"output.snippet", "output.artifact_id"} {
		if !containsKey(GraphVarKeys[GraphNodeTool], k) {
			t.Fatalf("tool 键表缺 %q", k)
		}
	}
	if !containsKey(GraphVarKeys[GraphNodeCondition], "output.case") {
		t.Fatalf("condition 键表缺 output.case")
	}
}

// TestGraphVarKeysViewIsDeepCopied：导出的视图必须是**深拷贝**——
// 调用方改了返回的切片不能污染单源（否则「单源」名存实亡）。
func TestGraphVarKeysViewIsDeepCopied(t *testing.T) {
	v := NewGraphVarKeysView()
	keys := v.NodeKeys[GraphNodeAgent]
	if len(keys) == 0 {
		t.Fatal("导出视图的 agent 键表不应为空")
	}
	keys[0] = "TAMPERED"
	if GraphVarKeys[GraphNodeAgent][0] == "TAMPERED" {
		t.Fatal("导出视图污染了单源键表（未深拷贝）")
	}
	if v.SysVars[0] == "" {
		t.Fatal("导出视图的 sys 键表异常")
	}
}

func containsKey(keys []string, want string) bool {
	for _, k := range keys {
		if k == want {
			return true
		}
	}
	return false
}
