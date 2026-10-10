// 分层记忆召回注入（批次八十；批次二百七十九段序移位=动态段后置保前缀缓存，
// 现序：envNotes 之后/system 尾部）：防回声标记、空记忆/未装配不注入。
package runner

import (
	"strings"
	"testing"
)

// TestAssembleMemoryRecall 记忆段注入位置与内容：技能段之后、段头带数据声明。
func TestAssembleMemoryRecall(t *testing.T) {
	r := testRunnerForTools(t).WithMemoryRecall(func(_, host, cluster string) string {
		if host != "h1" {
			t.Errorf("锚点 host 应透传: %q", host)
		}
		return "- [high|decision] 该主机 sdb 盘已于 2026-09-28 更换（C-1）"
	})
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	headAt := strings.Index(system, memoryRecallHeader)
	if headAt < 0 {
		t.Fatal("应注入患者档案段头")
	}
	if !strings.Contains(system, "该主机 sdb 盘已于 2026-09-28 更换") {
		t.Fatal("应含召回正文")
	}
	if defAt := strings.Index(system, "注入防线"); defAt < 0 || headAt < defAt {
		t.Fatalf("记忆段应在防线段之后: memory=%d defense=%d", headAt, defAt)
	}
}

// TestAssembleMemoryRecallEmpty 闭包返回空=无记忆不注入（不出现空段头）。
func TestAssembleMemoryRecallEmpty(t *testing.T) {
	r := testRunnerForTools(t).WithMemoryRecall(func(string, string, string) string { return "" })
	def, _ := r.reg.Get("specialists/io-analysis")
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if strings.Contains(system, memoryRecallHeader) {
		t.Fatal("空记忆不应注入段头")
	}
}

// TestAssembleMemoryRecallDefault 未装配（nil 闭包）= 存量行为。
func TestAssembleMemoryRecallDefault(t *testing.T) {
	r := testRunnerForTools(t)
	def, _ := r.reg.Get("specialists/io-analysis")
	system, _, _ := r.assemble(def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if strings.Contains(system, memoryRecallHeader) {
		t.Fatal("未装配召回不应注入")
	}
}

// TestMemoryRecallEcho 防回声判定（蒸馏器消费）。
func TestMemoryRecallEcho(t *testing.T) {
	if !MemoryRecallEcho("报告……\n" + memoryRecallHeader + "\n- 历史事实") {
		t.Fatal("含段头应判回声")
	}
	if MemoryRecallEcho("报告……\n## 患者档案（别的语境）") {
		t.Fatal("不含段头不应判回声")
	}
}
