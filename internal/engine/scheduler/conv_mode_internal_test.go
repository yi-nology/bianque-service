package scheduler

// 对话模式单测（批次四十）：模式归一 / 模式分诊（quick 直派、deep 三级优先）/ 模式
// 声明包裹（contract.SystemReminder 单源防伪）。HandleTask 集成路径由 e2e A77 覆盖。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSessionConvMode(t *testing.T) {
	cases := map[string]string{
		"":        ConvModeAuto,
		"auto":    ConvModeAuto,
		"quick":   ConvModeQuick,
		"deep":    ConvModeDeep,
		"general": ConvModeGeneral, // 双轨扩档（批次二百零五）
		"explore": ConvModeExplore,
		"turbo":   ConvModeAuto, // 未知值回落 auto
		"QUICK":   ConvModeAuto, // 大写不认（写入侧已统一小写）
	}
	for in, want := range cases {
		if got := sessionConvMode(&model.Session{ConvMode: in}); got != want {
			t.Fatalf("sessionConvMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModeDecision(t *testing.T) {
	s := New(Deps{})

	// quick：直派问答专家
	dec := s.clarify().modeDecision(&model.Session{ConvMode: ConvModeQuick})
	if dec.Target != "platform/ask-ops" || dec.Source != "mode" {
		t.Fatalf("quick 应直派问答专家: %+v", dec)
	}

	// deep 无绑定：强制故障链
	dec = s.clarify().modeDecision(&model.Session{ConvMode: ConvModeDeep})
	if dec.Target != TargetFault {
		t.Fatalf("deep 无绑定应强制故障链: %+v", dec)
	}

	// deep + 粘性专家：直派绑定专家
	dec = s.clarify().modeDecision(&model.Session{ConvMode: ConvModeDeep, PinnedExpert: "specialists/memory-analysis"})
	if dec.Target != "specialists/memory-analysis" {
		t.Fatalf("deep 粘性专家应直派: %+v", dec)
	}

	// auto：零值 Target，调用方回落 routeInput
	if dec := s.clarify().modeDecision(&model.Session{}); dec.Target != "" {
		t.Fatalf("auto 应回落 routeInput: %+v", dec)
	}

	// explore（批次二百零五）：patrol 编排无前置守卫，直锁
	dec = s.clarify().modeDecision(&model.Session{ConvMode: ConvModeExplore})
	if dec.Target != TargetPatrol || dec.Source != "mode" {
		t.Fatalf("explore 应直锁巡检编排: %+v", dec)
	}

	// general（批次二百零五）：空 Deps 无注册表 → 显性化守卫回落 auto（零漂移路径）
	if dec := s.clarify().modeDecision(&model.Session{ConvMode: ConvModeGeneral}); dec.Target != "" {
		t.Fatalf("general 无通用顾问在册应回落 auto: %+v", dec)
	}
}

func TestConversationModeReminder(t *testing.T) {
	if conversationModeReminder(ConvModeAuto) != "" {
		t.Fatal("auto 不应声明模式")
	}
	for _, m := range []string{ConvModeQuick, ConvModeDeep, ConvModeGeneral, ConvModeExplore} {
		got := conversationModeReminder(m)
		if !strings.HasPrefix(got, `<system-reminder source="conversation_mode">`) {
			t.Fatalf("%s 声明缺 source 包裹: %q", m, got)
		}
		if !strings.Contains(got, "模式") {
			t.Fatalf("%s 声明缺模式文案: %q", m, got)
		}
	}
}
