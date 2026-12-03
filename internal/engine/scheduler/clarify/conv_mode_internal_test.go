package clarify

// 对话模式单测（批次四十）：模式归一 / 模式分诊（quick 直派、deep 三级优先）/ 模式
// 声明包裹（contract.SystemReminder 单源防伪）。HandleTask 集成路径由 e2e A77 覆盖。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestSessionConvMode(t *testing.T) {
	cases := map[string]string{
		"":        contract.ConvModeAuto,
		"auto":    contract.ConvModeAuto,
		"quick":   contract.ConvModeQuick,
		"deep":    contract.ConvModeDeep,
		"general": contract.ConvModeGeneral, // 双轨扩档（批次二百零五）
		"explore": contract.ConvModeExplore,
		"turbo":   contract.ConvModeAuto, // 未知值回落 auto
		"QUICK":   contract.ConvModeAuto, // 大写不认（写入侧已统一小写）
	}
	for in, want := range cases {
		if got := contract.SessionConvMode(&model.Session{ConvMode: in}); got != want {
			t.Fatalf("contract.SessionConvMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModeDecision(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})

	// quick：直派问答专家
	dec := s.ModeDecision(context.Background(), &model.Session{ConvMode: contract.ConvModeQuick})
	if dec.Target != "platform/ask-ops" || dec.Source != "mode" {
		t.Fatalf("quick 应直派问答专家: %+v", dec)
	}

	// deep 无绑定：强制故障链
	dec = s.ModeDecision(context.Background(), &model.Session{ConvMode: contract.ConvModeDeep})
	if dec.Target != contract.TargetFault {
		t.Fatalf("deep 无绑定应强制故障链: %+v", dec)
	}

	// deep + 粘性专家：直派绑定专家
	dec = s.ModeDecision(context.Background(), &model.Session{ConvMode: contract.ConvModeDeep, PinnedExpert: "specialists/memory-analysis"})
	if dec.Target != "specialists/memory-analysis" {
		t.Fatalf("deep 粘性专家应直派: %+v", dec)
	}

	// auto：零值 Target，调用方回落 routeInput
	if dec := s.ModeDecision(context.Background(), &model.Session{}); dec.Target != "" {
		t.Fatalf("auto 应回落 routeInput: %+v", dec)
	}

	// explore（批次二百零五）：patrol 编排无前置守卫，直锁
	dec = s.ModeDecision(context.Background(), &model.Session{ConvMode: contract.ConvModeExplore})
	if dec.Target != contract.TargetPatrol || dec.Source != "mode" {
		t.Fatalf("explore 应直锁巡检编排: %+v", dec)
	}

	// general（批次二百零五）：空 contract.Deps 无注册表 → 显性化守卫回落 auto（零漂移路径）
	if dec := s.ModeDecision(context.Background(), &model.Session{ConvMode: contract.ConvModeGeneral}); dec.Target != "" {
		t.Fatalf("general 无通用顾问在册应回落 auto: %+v", dec)
	}
}

func TestConversationModeReminder(t *testing.T) {
	if contract.ConversationModeReminder(contract.ConvModeAuto) != "" {
		t.Fatal("auto 不应声明模式")
	}
	for _, m := range []string{contract.ConvModeQuick, contract.ConvModeDeep, contract.ConvModeGeneral, contract.ConvModeExplore} {
		got := contract.ConversationModeReminder(m)
		if !strings.HasPrefix(got, `<system-reminder source="conversation_mode">`) {
			t.Fatalf("%s 声明缺 source 包裹: %q", m, got)
		}
		if !strings.Contains(got, "模式") {
			t.Fatalf("%s 声明缺模式文案: %q", m, got)
		}
	}
}
