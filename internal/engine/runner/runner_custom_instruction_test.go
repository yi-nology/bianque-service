package runner

// 会话设定段注入语义（批次二百三十五「灵魂设定」）：空=零注入零漂移；非空居专家
// prompt 之后、防线之前；seg 计数含 custom_instruction 段；超长防御截断。

import (
	"context"
	"strings"
	"testing"
)

func TestAssembleCustomInstruction(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	// 空=零注入（存量行为零漂移，段与 seg 计数都不出现）
	system, _, _, segs := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1"})
	if strings.Contains(system, customInstructionHeader) {
		t.Fatal("空设定不应注入会话设定段")
	}
	if _, ok := segs["custom_instruction"]; ok {
		t.Fatalf("空设定不应进 seg 计数: %+v", segs)
	}
	// 非空：段居灵魂/角色之后、防线之前，原文随段注入
	ci := "答复口吻从简，先给一句话结论。"
	system, _, _, segs = r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1", CustomInstruction: ci})
	ciAt := strings.Index(system, customInstructionHeader)
	defAt := strings.Index(system, "## 注入防线（引擎强制注入")
	soulAt := strings.Index(system, "## 平台灵魂")
	if ciAt < 0 || defAt < 0 || ciAt > defAt {
		t.Fatalf("会话设定应居防线之前: ci=%d defense=%d", ciAt, defAt)
	}
	if soulAt < 0 || soulAt > ciAt {
		t.Fatalf("会话设定应在灵魂段之后: soul=%d ci=%d", soulAt, ciAt)
	}
	if !strings.Contains(system, ci) {
		t.Fatal("设定原文应随段注入")
	}
	if segs["custom_instruction"] <= 0 {
		t.Fatalf("seg 计数应含 custom_instruction 段: %+v", segs)
	}
}

func TestAssembleCustomInstructionTruncated(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	long := strings.Repeat("长", customInstructionMaxRunes+100)
	system, _, _, _ := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1", CustomInstruction: long})
	ciAt := strings.Index(system, customInstructionHeader)
	defAt := strings.Index(system, "## 注入防线（引擎强制注入")
	if ciAt < 0 || defAt < 0 {
		t.Fatal("段应存在")
	}
	between := system[ciAt:defAt]
	got := len([]rune(between)) - len([]rune(customInstructionHeader)) - 3 // 减段头+段头后换行+防线前空行
	if got != customInstructionMaxRunes {
		t.Fatalf("超长设定应截断到 %d rune: got %d", customInstructionMaxRunes, got)
	}
}
