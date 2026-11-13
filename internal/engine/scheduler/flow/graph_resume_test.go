package flow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// ─────────────────────────────────────────────────────────────────────────────
// 续跑回填判据（批次四百二十一）
//
// # 缺陷
//
// 变量池每次运行都**从空池新建** ⇒ 完全依赖「重放节点回填」才有上游产出。
// 此前 **agent 节点回填了、tool 节点没回填** ⇒ 下游写 `{{n_tool.output.snippet}}` 时：
// **首跑有值、续跑变空串** ⇒ 同一张图两次运行给模型不同指令 ⇒ **续跑不可复现**。
//
// ⭐ 判据要点名「续跑后变量池里必须有该 tool 节点的产出」——只断言「节点被执行了」
// 是弱判据（续跑时节点确实执行了，只是产出没进池）。

// TestResumeReplayRefillsToolVars：tool 节点续跑复用 ⇒ 变量池被回填。
//
// ⭐ 判据直接看**变量池**（用户可感知的那一层：下游 `{{n1.output.snippet}}`
// 取得到取不到）。此前只断言「节点被执行了」是弱判据（续跑时节点确实执行了，
// 只是产出没进池 ⇒ 下游指令里的变量成了空串 ⇒ 同图两次运行给模型不同指令）。
func TestResumeReplayRefillsToolVars(t *testing.T) {
	// 构造一条「已完成 tool 节点」的续跑凭据（path=node_id，ref=工具引用）。
	rep := &protocol.Report{Conclusion: "工具采集结论", Summary: "工具节点采集：ask-ops.get_disk"}
	raw, _ := json.Marshal(rep)

	g := &agents.GraphDef{Version: agents.GraphVersion,
		Nodes: []agents.GraphNode{
			{ID: "n1", Type: agents.GraphNodeTool, Tool: "ask-ops.get_disk"},
		},
	}
	f := newGraphFixture(t, g)
	node := g.Nodes[0]
	nst := &contract.ChainRunState{
		ChainSlug: "workflow/custom/graph-test", Input: "输入", Graph: true,
		Resume: map[string]*repo.ChainResumeNode{
			"n1": {Path: "n1", Ref: "ask-ops.get_disk", Report: string(raw)},
		},
	}
	vars := newGraphVars()
	f.engine.runGraphNodeOnce(context.Background(), f.sess, nil, nst, &node, nil, vars, false)

	// ⭐ 判据：变量池里必须有 n1 的产出（首跑与续跑**同语义**）。
	got, ok := vars.lookup([]string{"n1", "output", "snippet"})
	if !ok {
		t.Fatal("tool 节点续跑复用后变量池未回填 ⇒ 下游 {{n1.output.snippet}} 续跑时为空串（同图两次运行给模型不同指令 = 不可复现）")
	}
	if s, _ := got.(string); !strings.Contains(s, "工具采集结论") {
		t.Fatalf("回填的产出应是重放报告的结论，实际 %q", s)
	}
}

// TestArtifactNoteRoundTrip：产物登记号能从报告的证据解释里取回（续跑回填要用它）。
//
// ⭐ 结构化前缀是**写入与解析同源**的一对函数 ⇒ 文案调整不会误伤（批次四百二十一）。
func TestArtifactNoteRoundTrip(t *testing.T) {
	aid := "art-123"
	note := artifactNoteOf(aid, false, nil)
	if got := artifactIDFromNote(note); got != aid {
		t.Fatalf("产物号应能取回，实际 %q（note=%q）", got, note)
	}
	// 截断形态同样可取回。
	if got := artifactIDFromNote(artifactNoteOf(aid, true, nil)); got != aid {
		t.Fatalf("截断形态的产物号应能取回，实际 %q", got)
	}
	// 落库失败形态：没有产物号 ⇒ 取回空串（不是误取一个垃圾值）。
	if got := artifactIDFromNote(artifactNoteOf("", false, errFake)); got != "" {
		t.Fatalf("未落库形态不应取回产物号，实际 %q", got)
	}
	// 散文里出现别的「产物 xxx」字样**不该**被当成产物号（只认结构化前缀）。
	if got := artifactIDFromNote("；完整原文见产物 art-999"); got != "" {
		t.Fatalf("只认结构化前缀，散文不该被解析出产物号，实际 %q", got)
	}
}

var errFake = errFakeType{}

type errFakeType struct{}

func (errFakeType) Error() string { return "假错误" }
