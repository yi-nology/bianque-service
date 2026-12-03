package runner

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// TestDispatchAgentRespectsSpawnCapacity **接线级**判据：dispatch_agent 单派面必须
// 真的经过容量闸——唯一名额已被占满时必须被拒。
//
// ⭐ 为什么要有这条（判据只测辅助函数的同款缺陷）：容量闸的单元测试只测闸本身
//
//	（spawn_capacity_test.go），**测不到入口是否接线**——把 dispatch_agent 里的
//	acquire 判断改成恒假，闸的单测照样全绿（实弹：变异 M9 SURVIVED）。
//	⇒ 必须有一层「从入口打进去」的判据。
func TestDispatchAgentRespectsSpawnCapacity(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	// 上限 1，且**先占满**唯一名额 ⇒ 本次单派必被拒。
	r.spawnCapacity = &spawnCapacityState{limit: 1}
	if _, ok := r.spawnCapacity.acquire(context.Background()); !ok {
		t.Fatal("预占名额失败（夹具问题）")
	}
	_, err := r.DispatchAgent(spawnCtx(1), "sess-1009-spawn", "platform/generalist", "localhost", "",
		"specialists/memory-analysis", "查该主机内存水位并给出结论")
	if err == nil {
		t.Fatal("容量已满时单派仍被放行（入口未接容量闸）")
	}
	// ⚠️ 钉**语义要素**（容量语义 + 上限数字 + 处置指引），**不钉具体措辞**——
	//   改文案不该让门禁变红（实弹：等价改写 E2 改措辞即假红）。
	//   但「容量」语义词要保留：读者必须知道这是**容量**问题（该等还是该减并发）。
	if !strings.Contains(err.Error(), "容量") {
		t.Fatalf("拒绝文本未说明容量语义: %v", err)
	}
	if !strings.Contains(err.Error(), "1") {
		t.Fatalf("拒绝文本未带上限数字: %v", err)
	}
	// 名额不得被拒掉的调用占用（active 仍应是预占的那 1 个）。
	if got := r.SpawnCapacityStats().Active; got != 1 {
		t.Fatalf("active=%d，期望 1（被拒的派工不得占名额）", got)
	}
}

// TestDispatchExploreRespectsSpawnCapacity **接线级**判据：dispatch_explore 扇出面
// 必须真的经过容量闸——上限不足以容纳全部路数时，超出的路必须被拒并**如实呈现**
// （不得静默丢弃：静默丢弃会让调用方以为「只跑了 N 路」）。
func TestDispatchExploreRespectsSpawnCapacity(t *testing.T) {
	r := testRunner(t, llm.NewMockChatModel())
	// 上限 1 且**测试预占**唯一名额 ⇒ 三路全拒（确定性——原版靠「3 路并发在飞」
	// 假设：mock 秒回时三路串行拿放同一槽位 ⇒ 零拒绝假败形态，负载下实测两红；
	// 与姊妹用例 dispatch_agent 的预占法同款判据形态）。
	r.spawnCapacity = &spawnCapacityState{limit: 1}
	if _, ok := r.spawnCapacity.acquire(context.Background()); !ok {
		t.Fatal("预占名额失败（夹具问题）")
	}
	out, err := r.DispatchExplore(spawnCtx(9), "sess-1009-spawn", "localhost", "",
		[]string{"命题甲", "命题乙", "命题丙"})
	if err != nil {
		t.Fatalf("勘探整体失败: %v", err)
	}
	if !strings.Contains(out, "容量") {
		t.Fatalf("扇出结果未如实呈现容量拒绝: %s", out)
	}
	// 拒绝必须**计数**（可观测面：静默丢弃最坏）。
	if r.SpawnCapacityStats().Rejected == 0 {
		t.Fatal("拒绝未计数（静默丢弃 ⇒ 排障时看不见容量已满）")
	}
	// 全部路都被拒时，仍应回「失败」的诚实结果而不是空摘要。
	if !strings.Contains(out, "失败") {
		t.Fatalf("全部被拒时未如实呈现失败: %s", out)
	}
}
