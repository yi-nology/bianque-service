// 批次二百零三沉淀通道抽取器单测：纯函数簇（资格判定/事件抽取/YAML 组装回解）。
// DB 缝（repo.ListEventsByType/GetSession）不加桩——服务主体路径由沙盘实弹与 e2e 覆盖。
package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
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

func TestRenderPromoteYAMLRoundTrip(t *testing.T) {
	steps := extractDraftNodes([]promoteEv{
		promoteEvOf(evStep(1, 10, "workflow/fault-diagnosis", "诊断编排")),
		promoteEvOf(evStep(2, 11, "specialists/memory-analysis", "内存维度")),
		promoteEvOf(evSkill(3, 11, "diagnosis-sop")),
		promoteEvOf(evStep(4, 12, "specialists/io-analysis", "")),
	})
	yamlStr := renderPromoteYAML("workflow/custom/promote-sess-1007-ab12", "内存沉淀链", steps)
	if strings.Contains(yamlStr, `type: ""`) {
		t.Fatalf("agent 节点不应打出空 type 键:\n%s", yamlStr)
	}
	def, err := ParseChainSpec("workflow/custom/promote-sess-1007-ab12", []byte(yamlStr))
	if err != nil {
		t.Fatalf("草稿应能回解: %v\n%s", err, yamlStr)
	}
	if len(def.Steps) != 1 || def.Steps[0].Type != "parallel" {
		t.Fatalf("回解形态不符: %+v", def.Steps)
	}
	b0 := def.Steps[0].Branches[0].Steps[0]
	if b0.Agent != "specialists/memory-analysis" || b0.Skill == nil || b0.Skill.Name != "diagnosis-sop" {
		t.Fatalf("分支专家/技能钉扎回解不符: %+v", b0)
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
