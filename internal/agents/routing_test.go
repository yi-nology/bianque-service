package agents_test

// 路由表校验矩阵测试：规范 §8 每一项至少一个坏例（配错=启动失败），外加内嵌表整体通过。

import (
	"slices"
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
	locked := func(slug string) *agents.AgentDef { // P0 红线条目须锁定（校验矩阵新增项）
		d := llm(slug)
		f := false
		d.Pluggable = &f
		return d
	}
	reg, err := agents.NewRegistry([]*agents.AgentDef{
		{Slug: "ops-scheduler", Name: "调度", Layer: "primary", Kind: agents.KindEngine,
			DispatchAllow: []string{"specialists/foo", "specialists/bar", "specialists/foo2", "specialists/foo3", "specialists/foo4", "specialists/stub1", "specialists/stub2"}},
		locked("specialists/foo"), llm("specialists/bar"), llm("specialists/foo2"), llm("specialists/foo3"), llm("specialists/foo4"), llm("specialists/hidden"),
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
		{name: "消歧派生源不在表", disamb: "disambiguation:\n  - keyword: 报错\n    rules:\n      - { context_from_symptoms: specialists/ghost, context: [\"*\"], target: specialists/foo, note: x }\n", entries: baseEntries, wantErr: "派生源"},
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
	reg := loadSeed(t, 8)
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

// TestSymptomsHit 巡检域裁剪判据（patrolFlow 用）：symptoms 词表命中即 true，
// 词表数据来自内嵌 agents.yaml（单一事实源）；未知 slug/无命中 → false。
func TestSymptomsHit(t *testing.T) {
	reg := loadSeed(t, 8)
	tbl := reg.Routing()
	cases := []struct {
		slug, input string
		want        bool
	}{
		{"specialists/io-analysis", "帮我巡检磁盘", true},
		{"specialists/io-analysis", "检查磁盘空间分布", true},
		{"specialists/memory-analysis", "巡检内存", true},
		{"specialists/network-analysis", "巡检网络丢包", true},
		{"specialists/io-analysis", "近三分钟的负载曲线", false}, // 单域裁剪不能误命中无关域
		{"platform/ask-ops", "负载曲线", true},              // ask-ops symptoms 含「负载」
		{"specialists/io-analysis", "变更前巡检", false},
		{"specialists/io-analysis", "没有发现磁盘问题", false}, // 否定守门：被前置否定的症状词不作数
		{"specialists/not-exist", "磁盘", false},
	}
	for _, tc := range cases {
		if got := tbl.SymptomsHit(tc.slug, strings.ToLower(tc.input)); got != tc.want {
			t.Errorf("SymptomsHit(%q, %q) = %v, 期望 %v", tc.slug, tc.input, got, tc.want)
		}
	}
}

// TestKeywordHit 否定前置守门（路由全层共用判定，agents.KeywordHit）：
// 关键词紧前方窗口内出现否定短语即该处命中作废；否定在后不回看；多处出现任一处未否定即命中。
func TestKeywordHit(t *testing.T) {
	cases := []struct {
		input, kw string
		want      bool
	}{
		{"磁盘满了", "磁盘", true},
		{"帮我执行巡检", "执行", true},        // 无否定，正常命中
		{"主机没有被入侵", "入侵", false},      // 「没有」紧前方 → 否定
		{"没有检测到磁盘异常", "磁盘", false},    // 否定词与关键词隔着修饰语，仍在窗口内
		{"先不要执行这个任务", "执行", false},    // 「不要」→ 硬规则同理不触发
		{"磁盘没有问题", "磁盘", true},        // 否定在后，不回看
		{"不是磁盘就是内存，先查磁盘", "磁盘", true}, // 首处被否定，次处未被否定仍命中
	}
	for _, tc := range cases {
		if got := agents.KeywordHit(strings.ToLower(tc.input), tc.kw); got != tc.want {
			t.Errorf("KeywordHit(%q, %q) = %v, 期望 %v", tc.input, tc.kw, got, tc.want)
		}
	}
}

// TestDisambigContextDerivation context_from_symptoms 派生：加载期展开为专家条目的
// symptoms+route_keywords，显式 context 叠加作补充——专家补症状词时消歧自动跟上，不再双份维护。
func TestDisambigContextDerivation(t *testing.T) {
	reg := loadSeed(t, 8)
	ctxOf := map[string][]string{}
	for _, d := range reg.Routing().DisambigRules() {
		if d.Keyword != "检查" {
			continue
		}
		for _, c := range d.Rules {
			if c.Target != "" {
				ctxOf[c.Target] = c.Context
			}
		}
	}
	cases := []struct {
		slug string
		want []string // 派生词与显式补充词都必须在
	}{
		{"specialists/io-analysis", []string{"磁盘", "iowait", "磁盘满", "io慢", "NVMe", "空间", "inode"}}, // 派生 + 显式补充
		{"specialists/memory-analysis", []string{"内存", "swap", "HugePage", "内存告警", "NUMA"}},        // 派生 + 显式补充
		{"specialists/network-analysis", []string{"网络", "丢包", "conntrack", "ping不通"}},              // 纯派生（与旧显式词表等价）
	}
	for _, tc := range cases {
		ctx := ctxOf[tc.slug]
		if len(ctx) == 0 {
			t.Fatalf("消歧「检查」缺 %s 分支", tc.slug)
		}
		for _, w := range tc.want {
			if !slices.Contains(ctx, w) {
				t.Errorf("%s 消歧派生词表缺 %q: %v", tc.slug, w, ctx)
			}
		}
	}
}

// 疑问构式（有没有/是不是/要不要）字面包含否定短语——不得误判为否定（实弹 2026-09-10：
// 「检查有没有后门」曾被「有没有→没有」误判否定，落入巡检兜底）。
func TestKeywordHitInterrogative(t *testing.T) {
	cases := []struct {
		input, kw string
		want      bool
	}{
		{"检查一下有没有后门", "后门", true},
		{"看看是不是有漏洞", "漏洞", true},
		{"要不要做一次弱口令检测", "弱口令", true},
		{"没有后门", "后门", false}, // 真否定仍生效
	}
	for _, tc := range cases {
		if got := agents.KeywordHit(strings.ToLower(tc.input), tc.kw); got != tc.want {
			t.Errorf("KeywordHit(%q, %q) = %v, 期望 %v", tc.input, tc.kw, got, tc.want)
		}
	}
}

// TestKeywordHitExcept 排除构式按命中位置作废（实弹 2026-09-12：硬规则「执行」曾把
// 「怎么执行这个脚本」how-to 询问误判为处置命令）：构式内的命中处作废，构式外的
// 同词命中不受牵连；否定守门与 KeywordHit 一致。
func TestKeywordHitExcept(t *testing.T) {
	excludes := []string{"怎么执行", "可执行", "执行结果"}
	cases := []struct {
		input, kw string
		want      bool
	}{
		{"怎么执行这个脚本", "执行", false},            // 唯一命中落在构式内 → 排除
		{"查看可执行文件权限", "执行", false},           // 名词性构式内 → 排除
		{"先看下执行结果，怎么执行再定", "执行", false},      // 两处均落在构式内
		{"kill 掉进程，稍后看下执行结果", "kill ", true}, // 处置词不受其他构式牵连
		{"确认可执行后立即执行", "执行", true},           // 首处被构式作废，次处构式外仍命中
		{"不要执行结果查询", "执行", false},            // 否定守门优先（双门叠加）
		{"磁盘满了", "磁盘", true},                 // masks 不影响普通词表命中
	}
	for _, tc := range cases {
		if got := agents.KeywordHitExcept(strings.ToLower(tc.input), tc.kw, excludes); got != tc.want {
			t.Errorf("KeywordHitExcept(%q, %q) = %v, 期望 %v", tc.input, tc.kw, got, tc.want)
		}
	}
}
