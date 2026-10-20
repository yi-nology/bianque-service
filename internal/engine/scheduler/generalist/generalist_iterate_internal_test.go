package generalist

// GE2 迭代勘探单测（批次二百零八）：天花板钳制/缺口钳制/镜头装配/提示词通道——
// 迭代环本体由开关缺省关零漂移（存量测试全绿即证），on 路径集成随 215 实弹与 golden 增补。

import (
	"strings"
	"testing"

	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

func TestGeneralistMaxExploreRounds(t *testing.T) {
	cases := map[int]int{
		0:  2, // 缺省
		-1: 2, // 非正值按缺省
		1:  1,
		2:  2,
		5:  3, // 代码钳 ≤3：天花板不随 conf 松动
	}
	for in, want := range cases {
		g := New(fakeCore{deps: &contract.Deps{GeneralistMaxExploreRounds: in}})
		if got := g.GeneralistMaxExploreRounds(); got != want {
			t.Fatalf("maxExploreRounds(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestCapExploreGaps(t *testing.T) {
	gaps := []protocol.ExploreGap{
		{Aspect: "成本"}, {Aspect: "  "}, // 空白剔除
		{Aspect: "合规"}, {Aspect: "迁移"}, {Aspect: "回滚"}, {Aspect: "第四个"}, // 超取前 3
	}
	out := capExploreGaps(gaps)
	if len(out) != 3 {
		t.Fatalf("应钳到 3: %v", out)
	}
	want := []string{"成本", "合规", "迁移"} // 空白剔除+超取前 3
	for i, g := range out {
		if g.Aspect != want[i] {
			t.Fatalf("第 %d 个缺口应為 %q: %v", i, want[i], out)
		}
	}
	if len(capExploreGaps(nil)) != 0 {
		t.Fatal("空缺口应返回空")
	}
}

func TestGapLenses(t *testing.T) {
	lenses := gapLenses([]protocol.ExploreGap{{Aspect: "成本", Query: "许可费用"}, {Aspect: "合规"}}, "评估诉求X")
	if len(lenses) != 2 {
		t.Fatalf("镜头数不符: %v", lenses)
	}
	if lenses[0].Label != "勘探·成本" || lenses[0].Slug != intent.TargetGeneralist {
		t.Fatalf("镜头标签/成员不符: %+v", lenses[0])
	}
	if !strings.Contains(lenses[0].Instruction, "许可费用") {
		t.Fatal("query 应进指令")
	}
	if !strings.Contains(lenses[1].Instruction, "原始诉求：评估诉求X") {
		t.Fatal("指令应携带诉求载体")
	}
}

func TestAssessSynthesisInstructionIterative(t *testing.T) {
	if strings.Contains(assessSynthesisInstruction("x", 3, false), "explore_gaps") {
		t.Fatal("开关关不应有缺口通道提示（零漂移）")
	}
	if !strings.Contains(assessSynthesisInstruction("x", 3, true), "explore_gaps") {
		t.Fatal("开关开应有缺口通道提示")
	}
}
