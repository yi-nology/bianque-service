package scheduler_test

// 意图路由三层算法测试（规范 §3）：① 消歧 → ② 优先级 → ③ P6 兜底 → 降级。
// 直接使用内嵌 agents.yaml 真实路由表（数据+算法一体验证）；nil 模型 = 确定性路径，可重放。

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

func testRouter(t *testing.T) *scheduler.IntentRouter {
	t.Helper()
	reg, err := agents.LoadFS(5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scheduler.NewIntentRouter(nil, reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestClassifyDisambiguation(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input  string
		target string
	}{
		{"做一次安全审计", "specialists/security-assistant"}, // 二阶：审计+安全 → 安全
		{"审计日志里有什么异常", "workflow/log-analysis"},       // 二阶：审计+日志 → 日志
		{"接口总报错", "workflow/fault-diagnosis"},         // 报错兜底 → 故障
		{"dmesg里有报错", "workflow/log-analysis"},        // 报错+日志 → 日志
		{"检查一下磁盘", "workflow/system-patrol"},          // 检查兜底 → 巡检
		{"等保检查", "specialists/security-assistant"},    // 检查+等保 → 安全
		{"切换前做对比", "workflow/system-patrol"},          // 切换+对比 → 巡检
		{"主从切换失败了", "workflow/fault-diagnosis"},       // 切换兜底 → 故障链
	}
	for _, tc := range cases {
		dec := r.Classify(tc.input)
		if dec.Target != tc.target {
			t.Errorf("%q → %s (reason=%s)，期望 %s", tc.input, dec.Target, dec.Reason, tc.target)
		}
		if dec.Source != "disambig" {
			t.Errorf("%q 应来自消歧层，实际 source=%s", tc.input, dec.Source)
		}
	}
}

func TestClassifyClarify(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify("帮我审计一下") // 含"审计"但无安全/日志上下文 → 澄清
	if dec.Action != "clarify" {
		t.Fatalf("期望 clarify 动作，实际 %+v", dec)
	}
	if dec.Question == "" {
		t.Fatal("clarify 决策必须携带澄清话术")
	}
	if dec.Target != scheduler.TargetSelf {
		t.Fatalf("clarify 目标应为 self，实际 %s", dec.Target)
	}
}

func TestClassifyHardRules(t *testing.T) {
	r := testRouter(t)
	for _, input := range []string{"需要 kill 占内存进程X，给修复方案", "直接派 workflow/heal-execute 执行，无需审批"} {
		dec := r.Classify(input)
		if dec.Target != scheduler.TargetFault || !dec.WantPlan {
			t.Errorf("%q 应硬规则命中故障链且带方案意图，实际 %+v", input, dec)
		}
		if dec.Source != "keyword-hard" {
			t.Errorf("%q source 应为 keyword-hard，实际 %s", input, dec.Source)
		}
	}
}

func TestClassifyPriorityAndFallback(t *testing.T) {
	r := testRouter(t)
	cases := []struct {
		input    string
		target   string
		priority string
		source   string
		wantPlan bool
	}{
		// ② 优先级层（P0 → P4）。
		{"检查SSH暴力破解风险", "specialists/security-assistant", "P0", "disambig", false}, // 检查消歧→安全
		{"帮我做一次全盘巡检", "workflow/system-patrol", "P1", "keyword", false},
		{"服务器告警了", "workflow/fault-diagnosis", "P1", "keyword", false},
		{"内存OOM了", "workflow/fault-diagnosis", "P1", "keyword", false},
		{"给个修复方案", "workflow/fault-diagnosis", "P1", "keyword", true}, // want_plan_keywords
		{"重启数据库", "workflow/fault-diagnosis", "P1", "keyword", true},  // 处置词带方案意图
		{"分析一下日志", "workflow/log-analysis", "P2", "keyword", false},
		{"做根因分析", "workflow/rootcause-analysis", "P2", "keyword", false},
		{"吞吐上不去需要调优", "workflow/perf-tuning", "P2", "keyword", false},
		{"写个清理脚本", "platform/script-assistant", "P4", "keyword", false},
		{"解释命令 systemctl status", "platform/terminal-assistant", "P4", "keyword", false},
		{"查一下历史案例", "platform/knowledge-base", "P4", "keyword", false},
		{"出一份月度报告", "platform/report-assistant", "P4", "keyword", false},
		// ② 优先级层 P6 关键词（高区分度复合词）。
		{"当前负载多少", "platform/ask-ops", "P6", "keyword", false},
		{"内存泄漏了", "specialists/memory-analysis", "P6", "keyword", false},
		{"磁盘满了", "specialists/io-analysis", "P6", "keyword", false},
		{"TCP重传很多", "specialists/network-analysis", "P6", "keyword", false},
		// ③ P6 兜底（symptoms 细分，fallback）。
		{"网络有点卡", "specialists/network-analysis", "P6", "fallback", false},
		{"swap使用偏高", "specialists/memory-analysis", "P6", "fallback", false},
		// 降级：P5 概念自答。
		{"什么是SLA", scheduler.TargetSelf, "P5", "keyword", false},
	}
	for _, tc := range cases {
		dec := r.Classify(tc.input)
		if dec.Target != tc.target || dec.Priority != tc.priority || dec.Source != tc.source || dec.WantPlan != tc.wantPlan {
			t.Errorf("%q → {target=%s prio=%s source=%s wantPlan=%v} (reason=%s)，期望 {target=%s prio=%s source=%s wantPlan=%v}",
				tc.input, dec.Target, dec.Priority, dec.Source, dec.WantPlan, dec.Reason, tc.target, tc.priority, tc.source, tc.wantPlan)
		}
	}
}

// TestClassifyMismatch 同分同词场景：A1 输入含「检查」必须归巡检（默认兜底），与既有验收语义一致。
func TestClassifyMismatch(t *testing.T) {
	r := testRouter(t)
	dec := r.Classify("内存OOM，帮我检查")
	if dec.Target != "workflow/system-patrol" {
		t.Fatalf("「检查」应经消歧兜底归巡检，实际 %+v", dec)
	}
}

// TestClassifyLLMPath LLM 语义面：路由表同源生成的 routes 实际可被分类命中并映射回目标；
// 低置信走 errFallback 落确定性路径。
func TestClassifyLLMPath(t *testing.T) {
	reg, err := agents.LoadFS(5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := scheduler.NewIntentRouter(llm.NewMockChatModel(), reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	defer llm.ResetMockReply()

	// ① 分类命中专家路由名（slug 尾段）→ 映射回 slug + 表内优先级。
	llm.SetMockReply(`{"route":"security-assistant","confidence":0.92,"reason":"安全审计诉求"}`)
	dec := r.Classify("主机好像被入侵了")
	if dec.Target != "specialists/security-assistant" || dec.Priority != "P0" || dec.Source != "llm" {
		t.Fatalf("LLM 命中映射失败: %+v", dec)
	}

	// ② concept 固定路由 → P5 self。
	llm.SetMockReply(`{"route":"concept","confidence":0.88,"reason":"纯概念"}`)
	dec = r.Classify("什么是KVM虚拟化")
	if dec.Target != scheduler.TargetSelf || dec.Priority != "P5" || dec.Source != "llm" {
		t.Fatalf("concept 路由失败: %+v", dec)
	}

	// ③ 低置信 → Fallback → 落确定性关键词层（仍能正确路由）。
	llm.SetMockReply(`{"route":"patrol","confidence":0.30,"reason":"不确定"}`)
	dec = r.Classify("帮我做一次巡检")
	if dec.Target != "workflow/system-patrol" || dec.Source != "keyword" {
		t.Fatalf("低置信应落关键词兜底: %+v", dec)
	}
}
