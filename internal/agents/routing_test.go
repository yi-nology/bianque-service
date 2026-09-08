package agents_test

// 路由表校验矩阵测试：规范 §8 每一项至少一个坏例（配错=启动失败），外加内嵌表整体通过。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// testReg 最小拓扑：调度主节点（allow 边）+ 5 个可路由 LLM 目标（hidden 未开权限）+ 2 个 stub 专家。
// KindLLM 的 prompt 存在性仅 LoadFS 检查，NewRegistry 不查——可直接构造。
func testReg(t *testing.T) *agents.Registry {
	t.Helper()
	llm := func(slug string) *agents.AgentDef {
		return &agents.AgentDef{Slug: slug, Name: slug, Layer: "expert", Kind: agents.KindLLM, PromptFile: "x.md", MaxIterations: 1}
	}
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "ops-scheduler", Name: "调度", Layer: "primary", Kind: agents.KindEngine,
			DispatchAllow: []string{"specialists/foo", "specialists/bar", "specialists/foo2", "specialists/foo3", "specialists/foo4", "specialists/stub1", "specialists/stub2"}},
		llm("specialists/foo"), llm("specialists/bar"), llm("specialists/foo2"), llm("specialists/foo3"), llm("specialists/foo4"), llm("specialists/hidden"),
		{Slug: "specialists/stub1", Name: "stub1", Layer: "expert", Kind: agents.KindStub},
		{Slug: "specialists/stub2", Name: "stub2", Layer: "expert", Kind: agents.KindStub},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// baseEntries 满足 P0-P4 覆盖的合法条目（每个 slug 只登记一条——校验矩阵隐含约束）。
const baseEntries = `  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }
  - { slug: specialists/bar, route_priority: P1, route_keywords: [巡检] }
  - { slug: specialists/foo2, route_priority: P2, route_keywords: [日志] }
  - { slug: specialists/foo3, route_priority: P3, route_keywords: [] }
  - { slug: specialists/foo4, route_priority: P4, route_keywords: [写脚本] }
`

// goodTable 满足全部校验项的最小表。
const goodTable = `agents:
` + baseEntries + `  - { slug: specialists/stub2, route_priority: P6, route_group: system, route_keywords: [磁盘满], symptoms: [磁盘] }
`

func TestLoadRoutingTableGood(t *testing.T) {
	tbl, err := agents.LoadRoutingTable([]byte(goodTable), testReg(t))
	if err != nil {
		t.Fatalf("合法表不应报错: %v", err)
	}
	// 排序：P0 → P6。
	if tbl.Entries()[0].RoutePriority != "P0" || tbl.Entries()[len(tbl.Entries())-1].RoutePriority != "P6" {
		t.Fatalf("条目应按优先级排序: %s → %s", tbl.Entries()[0].RoutePriority, tbl.Entries()[len(tbl.Entries())-1].RoutePriority)
	}
	if _, ok := tbl.BySlug("specialists/foo"); !ok {
		t.Fatal("BySlug 应可查到条目")
	}
}

func TestLoadRoutingTableValidationMatrix(t *testing.T) {
	cases := []struct {
		name    string
		disamb  string
		entries string
		wantErr string
	}{
		{name: "悬空路由目标", entries: "  - { slug: specialists/ghost, route_priority: P0, route_keywords: [安全基线] }\n" + baseEntries, wantErr: "悬空路由目标"},
		{name: "未开权限边", entries: "  - { slug: specialists/hidden, route_priority: P0, route_keywords: [安全基线] }\n" + baseEntries, wantErr: "不在调度主节点 allow 边"},
		{name: "P0-P5路由stub专家", entries: "  - { slug: specialists/stub1, route_priority: P0, route_keywords: [安全基线] }\n" + baseEntries, wantErr: "不得路由 stub"},
		{name: "条目重复", entries: baseEntries + "  - { slug: specialists/foo, route_priority: P5, route_keywords: [x] }\n", wantErr: "条目重复"},
		{
			name: "P0-P5关键词重叠且无消歧",
			entries: `  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }
  - { slug: specialists/bar, route_priority: P1, route_keywords: [磁盘满] }
  - { slug: specialists/foo2, route_priority: P2, route_keywords: [日志, 磁盘满] }
  - { slug: specialists/foo3, route_priority: P3, route_keywords: [] }
  - { slug: specialists/foo4, route_priority: P4, route_keywords: [写脚本] }
`,
			wantErr: "重叠",
		},
		{name: "消歧缺星号兜底", disamb: "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [日志], target: specialists/foo, note: 日志类报错 }\n", entries: baseEntries, wantErr: "兜底"},
		{name: "消歧悬空目标", disamb: "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], target: specialists/ghost, note: x }\n", entries: baseEntries, wantErr: "悬空目标"},
		{name: "消歧目标未开权限", disamb: "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], target: specialists/hidden, note: x }\n", entries: baseEntries, wantErr: "不在调度主节点 allow 边"},
		{name: "clarify缺澄清话术", disamb: "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], action: clarify }\n", entries: baseEntries, wantErr: "clarify"},
		{name: "P4层无覆盖", entries: baseEntries[:len(baseEntries)-len("  - { slug: specialists/foo4, route_priority: P4, route_keywords: [写脚本] }\n")], wantErr: "P4 层无任何路由条目"},
		{name: "分组合法枚举", entries: baseEntries + "  - { slug: specialists/stub2, route_priority: P6, route_group: cloud, route_keywords: [磁盘满] }\n", wantErr: "route_group 非法"},
		{name: "P6裸泛词", entries: baseEntries + "  - { slug: specialists/stub2, route_priority: P6, route_group: storage, route_keywords: [磁盘] }\n", wantErr: "裸泛词"},
		{name: "优先级非法", entries: "  - { slug: specialists/foo, route_priority: P9, route_keywords: [安全基线] }\n", wantErr: "优先级非法"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := agents.LoadRoutingTable([]byte(tc.disamb+"agents:\n"+tc.entries), testReg(t))
			if err == nil {
				t.Fatalf("期望报错含 %q，实际无错误", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("错误信息应含 %q，实际: %v", tc.wantErr, err)
			}
		})
	}
}

// TestLoadRoutingTableOverlapWithDisambigOK P0-P5 关键词重叠但有同名消歧规则 → 合法（规范：重叠必须补充消歧）。
func TestLoadRoutingTableOverlapWithDisambigOK(t *testing.T) {
	tbl := `disambiguation:
  - keyword: 磁盘满
    rules:
      - { context: ["*"], target: specialists/bar, note: 默认块IO }
agents:
  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }
  - { slug: specialists/bar, route_priority: P1, route_keywords: [磁盘满] }
  - { slug: specialists/foo2, route_priority: P2, route_keywords: [日志, 磁盘满] }
  - { slug: specialists/foo3, route_priority: P3, route_keywords: [] }
  - { slug: specialists/foo4, route_priority: P4, route_keywords: [写脚本] }
`
	if _, err := agents.LoadRoutingTable([]byte(tbl), testReg(t)); err != nil {
		t.Fatalf("有消歧覆盖的重叠不应报错: %v", err)
	}
}

// TestEmbeddedRoutingTableValid 内嵌 agents.yaml 必须通过全部校验（LoadFS 启动路径）。
func TestEmbeddedRoutingTableValid(t *testing.T) {
	reg, err := agents.LoadFS(5)
	if err != nil {
		t.Fatalf("内嵌路由表校验失败: %v", err)
	}
	tbl := reg.Routing()
	if tbl == nil || len(tbl.Entries()) == 0 {
		t.Fatal("路由表为空")
	}
	slugs := map[string]bool{}
	prios := map[string]bool{}
	for _, e := range tbl.Entries() {
		if slugs[e.Slug] {
			t.Errorf("条目重复 %s", e.Slug)
		}
		slugs[e.Slug] = true
		prios[e.RoutePriority] = true
	}
	for _, p := range []string{"P0", "P1", "P2", "P3", "P4", "P6"} {
		if !prios[p] {
			t.Errorf("内嵌表缺 %s 条目", p)
		}
	}
}
