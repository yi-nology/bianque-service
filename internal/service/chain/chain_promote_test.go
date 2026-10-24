// 批次二百零三沉淀通道抽取器单测：纯函数簇（资格判定/事件抽取/YAML 组装回解）。
// DB 缝（repo.ListEventsByType/GetSession）不加桩——服务主体路径由沙盘实弹与 e2e 覆盖。
package chain

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/eventbus"
)

func ptrU64(v uint64) *uint64 { return &v }

func evStep(id, step uint64, agent, label string) model.Event {
	p, _ := json.Marshal(map[string]string{"agent": agent, "label": label})
	return model.Event{ID: id, Type: eventbus.EventStepStarted, StepID: ptrU64(step), Payload: p}
}

func evSkill(id, step uint64, skill string) model.Event {
	p, _ := json.Marshal(map[string]any{"agent": "platform/generalist", "tool": "use_skill", "args": `{"name":"` + skill + `"}`})
	return model.Event{ID: id, Type: eventbus.EventToolCall, StepID: ptrU64(step), Payload: p}
}

func TestExtractDraftNodesLinear(t *testing.T) {
	// 直派单专家（无编排壳）：单叶 → 1 个 agent 节点
	nodes := extractDraftNodes([]promoteEv{promoteEvOf(evStep(1, 11, "specialists/memory-analysis", ""))})
	if len(nodes) != 1 || nodes[0].Agent != "specialists/memory-analysis" || nodes[0].Type != "" {
		t.Fatalf("线性抽取形态不符: %+v", nodes)
	}
}

func TestExtractDraftNodesFanoutParallel(t *testing.T) {
	// fault 链扇出：壳（workflow/）+ 3 叶 → 1 个 parallel（每叶一分支）；壳自身不落节点
	nodes := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "workflow/fault-diagnosis", "诊断编排")),
		promoteEvOf(evStep(2, 11, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evStep(3, 12, "specialists/io-analysis", "")),
		promoteEvOf(evStep(4, 13, "specialists/network-analysis", "网络维度")),
	})
	if len(nodes) != 1 || nodes[0].Type != "parallel" || len(nodes[0].Branches) != 3 {
		t.Fatalf("扇出应折叠为三分支 parallel: %+v", nodes)
	}
	if got := nodes[0].Branches[0].Steps[0].Agent; got != "specialists/memory-analysis" {
		t.Fatalf("分支 1 专家不符: %s", got)
	}
	if got := nodes[0].Branches[0].Name; got != "内存维度" {
		t.Fatalf("分支名应取环节 label: %s", got)
	}
	// 无 label 叶子标题回退 slug 尾段
	if got := nodes[0].Branches[1].Name; got != "io-analysis" {
		t.Fatalf("无 label 分支名应回退 slug 尾段: %s", got)
	}
}

func TestExtractDraftNodesSkillPin(t *testing.T) {
	// use_skill 工具调用按 stepID 钉到叶子环节
	nodes := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 20, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evSkill(2, 20, "diagnosis-sop")),
	})
	if len(nodes) != 1 || nodes[0].Skill == nil || nodes[0].Skill.Name != "diagnosis-sop" {
		t.Fatalf("use_skill 应钉扎到同环节: %+v", nodes)
	}
}

func TestExtractDraftNodesShellOnlyAndMultiGroup(t *testing.T) {
	// 纯壳（编排入口形态）→ 0 节点
	only := extractDraftNodes([]promoteEv{promoteEvOf(evStep(1, 1, "workflow/system-patrol", "巡检"))})
	if len(only) != 0 {
		t.Fatalf("纯编排壳不应落节点: %+v", only)
	}
	// 壳-叶-壳-叶：两组各 1 叶 → 2 个线性 agent 节点（壳分隔不合并）
	nodes := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "engine/heal-plan", "方案")),
		promoteEvOf(evStep(2, 11, "specialists/memory-analysis", "")),
		promoteEvOf(evStep(3, 20, "workflow/fault-diagnosis", "编排")),
		promoteEvOf(evStep(4, 21, "specialists/io-analysis", "")),
	})
	if len(nodes) != 2 || nodes[0].Agent != "specialists/memory-analysis" || nodes[1].Agent != "specialists/io-analysis" {
		t.Fatalf("壳应分隔分组: %+v", nodes)
	}
}

func TestPromoteEligibility(t *testing.T) {
	ok := &model.Session{Status: model.SessionSucceeded, Entry: "incident", Creator: "user:1"}
	if issues := promoteEligibility(ok); len(issues) != 0 {
		t.Fatalf("合格会话不应有 issues: %v", issues)
	}
	cases := []struct {
		sess model.Session
		want string
	}{
		{model.Session{Status: model.SessionFailed, Entry: "incident", Creator: "user:1"}, "succeeded"},
		{model.Session{Status: model.SessionSucceeded, Entry: "chain", Creator: "user:1"}, "incident"},
		{model.Session{Status: model.SessionSucceeded, Entry: "incident", Creator: "automation:9"}, "机器身份"},
	}
	for i, c := range cases {
		issues := promoteEligibility(&c.sess)
		if len(issues) == 0 || !strings.Contains(issues[0], c.want) {
			t.Fatalf("用例 %d 应含 %q: %v", i, c.want, issues)
		}
	}
}

func TestChainSourceExists(t *testing.T) {
	// 空 deps（无 DB/无包链缝）：内置编排 slug（fault-diagnosis）放行——沉淀主草稿源。
	s := &ChainSvc{}
	ctx := context.Background()
	if s.chainSourceExists(ctx, "workflow/fault-diagnosis") {
		t.Fatal("内置编排不应判为模板来源")
	}
	if s.chainSourceExists(ctx, "") {
		t.Fatal("空 slug 应判不存在")
	}
}

// TestRenderPromoteYAMLChainHeadParallelProducesMultiRootGraph 链首并行 ⇒ 迁成**多入口图**。
//
// ⚠️ 这条用例**两次改写**（平台规则演进 ⇒ 判据必须跟着演进，否则会加固错误）：
//   · 第一次（批次二百零三）：断言「链首 parallel ⇒ 产出 v2 树草稿」——那把**死路
//     回退**钉成了期望行为 ⇒ 沉淀通道对任何多专家会话不可用长期无人发现（§8.69）。
//   · 第二次（批次四百二十四）：断言「迁移失败 ⇒ 响亮失败 + 不产出 YAML」——治好了
//     误导性归因，但功能仍不可用（归因指向「链首并行需单入口」）。
//   · 第三次（批次四百三十一，用户拍板方案 B）：**多入口 = 并行起跑** ⇒ 链首并行
//     迁得动 ⇒ 沉淀通道**恢复可用** ⇒ 判据钉「成功产出多入口图」。
func TestRenderPromoteYAMLChainHeadParallelProducesMultiRootGraph(t *testing.T) {
	steps := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "workflow/fault-diagnosis", "诊断编排")),
		promoteEvOf(evStep(2, 11, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evSkill(3, 11, "diagnosis-sop")),
		promoteEvOf(evStep(4, 12, "specialists/io-analysis", "")),
	})
	yamlStr, probs := renderPromoteYAML("workflow/custom/promote-sess-1007-ab12", "内存沉淀链", steps)
	if len(probs) > 0 {
		t.Fatalf("链首并行应迁成多入口图（并行起跑），实际问题清单: %v", probs)
	}
	if yamlStr == "" {
		t.Fatalf("应产出图模型草稿 YAML")
	}
	def, err := ParseChainSpec("workflow/custom/promote-sess-1007-ab12", []byte(yamlStr))
	if err != nil {
		t.Fatalf("草稿应能回解: %v\n%s", err, yamlStr)
	}
	if !def.IsGraph() {
		t.Fatalf("产出应是 v3 图模型，实际回解为非图: %+v", def.Steps)
	}
	if len(def.Graph.Nodes) != 2 {
		t.Fatalf("图节点数应为 2（两个专家环节各成入口），实际 %d: %+v",
			len(def.Graph.Nodes), def.Graph.Nodes)
	}
}

// TestRenderPromoteYAMLLinearProducesGraph 单专家环节 ⇒ 迁成 v3 图（单入口）⇒ 产出图 YAML。
//
// ⚠️ 注意「线性」的真实含义：抽取器把**同一壳下 ≥2 个连续叶子环节折叠成一个
// parallel 节点**（chain_promote.go 的 fanout 规则）⇒ **两专家以上的会话一律
// 抽成 parallel** ⇒ 迁移必因多入口失败。⇒ 本用例只能用**单个**专家环节。
func TestRenderPromoteYAMLLinearProducesGraph(t *testing.T) {
	steps := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evSkill(2, 10, "diagnosis-sop")),
	})
	yamlStr, probs := renderPromoteYAML("workflow/custom/promote-sess-2007-cd34", "线性沉淀链", steps)
	if len(probs) > 0 {
		t.Fatalf("单环节链应迁移成功，实际问题清单: %v", probs)
	}
	if strings.Contains(yamlStr, `type: ""`) {
		t.Fatalf("agent 节点不应打出空 type 键:\n%s", yamlStr)
	}
	def, err := ParseChainSpec("workflow/custom/promote-sess-2007-cd34", []byte(yamlStr))
	if err != nil {
		t.Fatalf("草稿应能回解: %v\n%s", err, yamlStr)
	}
	if !def.IsGraph() {
		t.Fatalf("产出应是 v3 图模型，实际回解为非图: %+v", def.Steps)
	}
	if len(def.Graph.Nodes) != 1 {
		t.Fatalf("图节点数应为 1，实际 %d: %+v", len(def.Graph.Nodes), def.Graph.Nodes)
	}
	n0 := def.Graph.Nodes[0]
	if n0.Agent != "specialists/memory-analysis" {
		t.Fatalf("节点专家不符: %+v", n0)
	}
	if n0.Skill == nil || n0.Skill.Name != "diagnosis-sop" {
		t.Fatalf("技能钉扎未带进图节点: %+v", n0)
	}
}

// TestExtractDraftNodesMultiExpertBecomesParallel 钉住「≥2 专家 ⇒ 折叠成 parallel」这一事实。
//
// 这条是**沉淀通道不可用面的判据**：折叠 ⇒ 链首 parallel ⇒ 迁移多入口失败 ⇒
// 「会话沉淀」对任何多专家诊断会话都产不出可用的图模型草稿。
func TestExtractDraftNodesMultiExpertBecomesParallel(t *testing.T) {
	steps := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evStep(2, 11, "specialists/io-analysis", "")),
	})
	if len(steps) != 1 || steps[0].Type != "parallel" || len(steps[0].Branches) != 2 {
		t.Fatalf("两个连续专家环节应折叠为一个 2 分支 parallel 节点，实际: %+v", steps)
	}
}

func TestPromoteSlugPart(t *testing.T) {
	if got := promoteSlugPart("sess-1005-QS89ydjr"); got != "sess-1005-qs89ydjr" {
		t.Fatalf("slug 净化不符: %q", got)
	}
	if got := promoteSlugPart("sess/1005#x"); got != "sess-1005-x" {
		t.Fatalf("非法字符应折叠为中划线: %q", got)
	}
}
