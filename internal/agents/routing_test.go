package agents_test

// 路由表校验矩阵测试：规范 §8 每一项至少一个坏例（配错=启动失败），外加内嵌表整体通过。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// testReg 最小拓扑：调度主节点（allow 边）+ 2 个 LLM 专家 + 2 个 stub 专家。
// KindLLM 的 prompt 存在性仅 LoadFS 检查，NewRegistry 不查——可直接构造。
func testReg(t *testing.T) *agents.Registry {
	t.Helper()
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "ops-scheduler", Name: "调度", Layer: "primary", Kind: agents.KindEngine,
			DispatchAllow: []string{"specialists/foo", "specialists/bar", "specialists/stub1", "specialists/stub2"}},
		{Slug: "specialists/foo", Name: "foo", Layer: "expert", Kind: agents.KindLLM, PromptFile: "x.md", MaxIterations: 1},
		{Slug: "specialists/bar", Name: "bar", Layer: "expert", Kind: agents.KindLLM, PromptFile: "x.md", MaxIterations: 1},
		{Slug: "specialists/hidden", Name: "hidden", Layer: "expert", Kind: agents.KindLLM, PromptFile: "x.md", MaxIterations: 1},
		{Slug: "specialists/stub1", Name: "stub1", Layer: "expert", Kind: agents.KindStub},
		{Slug: "specialists/stub2", Name: "stub2", Layer: "expert", Kind: agents.KindStub},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

// goodTable 满足全部校验项的最小表（P0-P4 覆盖 + P6 + 消歧兜底）。
const goodTable = `
disambiguation:
  - keyword: 报错
    rules:
      - { context: [日志], target: specialists/foo, note: 日志类报错 }
      - { context: ["*"], target: specialists/foo, note: 默认故障 }
agents:
  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }
  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }
  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }
  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }
  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }
  - { slug: specialists/foo, route_priority: P6, route_group: system, route_keywords: [磁盘满], symptoms: [磁盘] }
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
		yaml    string
		wantErr string // 错误信息须包含的关键片段
	}{
		{
			name:    "悬空路由目标",
			yaml:    "agents:\n  - { slug: specialists/ghost, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "悬空路由目标",
		},
		{
			name:    "未开权限边",
			yaml:    "agents:\n  - { slug: specialists/hidden, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "不在调度主节点 allow 边",
		},
		{
			name:    "P0-P5 路由 stub 专家",
			yaml:    "agents:\n  - { slug: specialists/stub1, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "不得路由 stub",
		},
		{
			name:    "P0-P5 关键词重叠且无消歧",
			yaml:    "agents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [磁盘满] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }\n  - { slug: specialists/bar, route_priority: P5, route_keywords: [磁盘满] }",
			wantErr: "重叠",
		},
		{
			name:    "消歧缺星号兜底",
			yaml:    "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [日志], target: specialists/foo, note: 日志类报错 }\nagents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "兜底",
		},
		{
			name:    "消歧悬空目标",
			yaml:    "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], target: specialists/ghost, note: x }\nagents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "悬空目标",
		},
		{
			name:    "clarify 缺澄清话术",
			yaml:    "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], action: clarify }\nagents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "clarify",
		},
		{
			name:    "消歧关键词兼作路由关键词",
			yaml:    "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context: [\"*\"], target: specialists/foo, note: 默认故障 }\nagents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [报错] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }",
			wantErr: "遮蔽",
		},
		{
			name:    "P4 层无覆盖",
			yaml:    "agents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }",
			wantErr: "P4 层无任何路由条目",
		},
		{
			name:    "分组合法枚举",
			yaml:    "agents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }\n  - { slug: specialists/stub2, route_priority: P6, route_group: cloud, route_keywords: [磁盘满] }",
			wantErr: "route_group 非法",
		},
		{
			name:    "P6 裸泛词",
			yaml:    "agents:\n  - { slug: specialists/foo, route_priority: P0, route_keywords: [安全基线] }\n  - { slug: specialists/foo, route_priority: P1, route_keywords: [巡检] }\n  - { slug: specialists/foo, route_priority: P2, route_keywords: [日志] }\n  - { slug: specialists/foo, route_priority: P3, route_keywords: [] }\n  - { slug: specialists/foo, route_priority: P4, route_keywords: [写脚本] }\n  - { slug: specialists/stub2, route_priority: P6, route_group: storage, route_keywords: [磁盘] }",
			wantErr: "裸泛词",
		},
		{
			name:    "优先级非法",
			yaml:    "agents:\n  - { slug: specialists/foo, route_priority: P9, route_keywords: [安全基线] }",
			wantErr: "优先级非法",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := agents.LoadRoutingTable([]byte(tc.yaml), testReg(t))
			if err == nil {
				t.Fatalf("期望报错含 %q，实际无错误", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("错误信息应含 %q，实际: %v", tc.wantErr, err)
			}
		})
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
	seen := map[string]bool{}
	for _, e := range tbl.Entries() {
		seen[e.RoutePriority] = true
	}
	for _, p := range []string{"P0", "P1", "P2", "P3", "P4", "P6"} {
		if !seen[p] {
			t.Errorf("内嵌表缺 %s 条目", p)
		}
	}
}
