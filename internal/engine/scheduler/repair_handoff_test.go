package scheduler

// 修复接力逃逸用例（批次一百五十）：续轮修复词族 + 上轮有结论 → 改派 heal-plan。
//
// 归属说明：本用例**测的是 dispatch 簇的出域判定**（classifyFor），不是目标簇——
// 目标簇迁包时它随用例留在本包（跨包 _test.go 不可互相 import）。
import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 批次一百五十：修复意图接力——续轮修复词族+上轮有结论 → 改派 heal-plan；首轮/无修复
// 词不触发（诊断诉求的「修复」字样不抢）。追加四：接力=链出域第三形态口径成文，trace
// 留痕与另两种逃逸同台（恒一 winner）。
func TestRepairHandoffEscape(t *testing.T) {
	s := &Scheduler{}
	sess := &model.Session{SessionID: "rh", PinnedExpert: "specialists/k8s-health",
		Cluster: "106", FinalReport: "## 诊断报告\n\n**结论**：etcd 慢盘", TargetPending: false}
	dec := s.Dispatcher().ClassifyFor(context.Background(), sess, "你看看你能否帮我修复一些", "上一轮历史")
	if dec.Target != "workflow/heal-plan" || !dec.WantPlan {
		t.Fatalf("续轮修复词应改派 heal-plan: %+v", dec)
	}
	winner := 0
	for _, n := range dec.Trace {
		if n.Winner {
			winner++
		}
	}
	if winner != 1 || len(dec.Trace) == 0 || dec.Trace[len(dec.Trace)-1].Target != "workflow/heal-plan" {
		t.Fatalf("接力应留痕且恒一 winner: %+v", dec.Trace)
	}
	dec2 := s.Dispatcher().ClassifyFor(context.Background(), sess, "帮我看看 CPU 情况", "上一轮历史")
	if dec2.Target == "workflow/heal-plan" {
		t.Fatalf("非修复诉求不得改派: %+v", dec2)
	}
	fresh := &model.Session{SessionID: "rh2", PinnedExpert: "specialists/k8s-health", Cluster: "106"}
	dec3 := s.Dispatcher().ClassifyFor(context.Background(), fresh, "帮我修复这个问题", "")
	if dec3.Target == "workflow/heal-plan" {
		t.Fatalf("首轮（上轮无结论）不得改派: %+v", dec3)
	}
	// 链锚点会话（追加四口径）：修复词接力改派而非滞留链重跑——heal-plan 词表为空，
	// 既有出域口径（概念题/显式路由词）覆盖不了修复词，接力即出域第三形态。
	chain := &model.Session{SessionID: "rh3", PinnedExpert: "os-basics/quick-check",
		FinalReport: "## 巡检报告\n\n**结论**：负载偏高", TargetPending: false}
	dec4 := s.Dispatcher().ClassifyFor(context.Background(), chain, "按结论执行修复", "上一轮历史")
	if dec4.Target != "workflow/heal-plan" || dec4.Source != "repair_handoff" {
		t.Fatalf("链锚点会话修复词应接力改派: %+v", dec4)
	}
	if !intent.HasRepairCue("帮忙修一下这个告警") || intent.HasRepairCue("帮我看看内存") {
		t.Fatal("词族判定异常")
	}
}
