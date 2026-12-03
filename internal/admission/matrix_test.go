package admission

import "testing"

// TestMatrixDefaults 三格 + 特例的缺省档位——**默认值是授权语义**，逐格钉住。
func TestMatrixDefaults(t *testing.T) {
	base := Input{Actor: "u1", ScopeTakesAllMessages: true}
	cases := []struct {
		name string
		in   Input
		want Decision
	}{
		{
			name: "白名单+点名=explicit",
			in:   func() Input { i := base; i.Allowlisted = true; i.Addressed = true; return i }(),
			want: Decision{DispositionExplicit, ReasonAddressedExplicit, CellListedAddressed},
		},
		{
			name: "白名单+未点名=inferred（作用域接收全部消息）",
			in:   func() Input { i := base; i.Allowlisted = true; return i }(),
			want: Decision{DispositionInferred, ReasonListedInferred, CellListedUnaddressed},
		},
		{
			name: "非白名单+点名=ignore（缺省保守）",
			in:   func() Input { i := base; i.Addressed = true; return i }(),
			want: Decision{DispositionIgnore, ReasonUnlistedAddressed, CellUnlistedAddressed},
		},
		{
			name: "非白名单+未点名=ignore",
			in:   base,
			want: Decision{DispositionIgnore, ReasonUnlistedUnaddressed, CellUnlistedUnaddressed},
		},
	}
	for _, c := range cases {
		if got := Decide(c.in, Config{}); got != c.want {
			t.Errorf("%s: 期望 %+v，实得 %+v", c.name, c.want, got)
		}
	}
}

// TestBotNeverExplicit 机器人在任何格子都不能构成授权——包括「白名单 + 点名」。
// 若这里放行，任何能往群里发消息的人都能借通知 bot 提权。
func TestBotNeverExplicit(t *testing.T) {
	for _, listed := range []bool{true, false} {
		for _, addressed := range []bool{true, false} {
			in := Input{Scope: ScopeIMGroup, Actor: "bot:relay", IsBot: true,
				Allowlisted: listed, Addressed: addressed, ScopeTakesAllMessages: true}
			got := Decide(in, Config{UnlistedAddressed: DispositionExplicit})
			if got.Disposition != DispositionIgnore {
				t.Fatalf("机器人 listed=%v addressed=%v 得到 %q，必须 ignore", listed, addressed, got.Disposition)
			}
			if got.Reason != ReasonBotNeverAccepts {
				t.Fatalf("原因码应为 %q，实得 %q", ReasonBotNeverAccepts, got.Reason)
			}
		}
	}
}

// TestNoSenderOnlyAddressed 无发送者（CI/告警/定时）只有点名格可用。
func TestNoSenderOnlyAddressed(t *testing.T) {
	noSender := Input{Actor: "", ScopeTakesAllMessages: true}
	if got := Decide(noSender, Config{}); got.Disposition != DispositionIgnore || got.Reason != ReasonNoSenderAddressOnly {
		t.Fatalf("无发送者未点名应 ignore/no_sender，实得 %+v", got)
	}
	// 无发送者但被点名（例：CI 把 bot 明确指派）：走点名格，缺省仍 ignore。
	addressed := noSender
	addressed.Addressed = true
	if got := Decide(addressed, Config{}); got.Reason != ReasonUnlistedAddressed {
		t.Fatalf("无发送者点名应走点名格，实得 %+v", got)
	}
	// 无发送者 + 点名 + 白名单：explicit（白名单可以在作用域侧登记 CI 身份）。
	listed := addressed
	listed.Allowlisted = true
	if got := Decide(listed, Config{}); got.Disposition != DispositionExplicit {
		t.Fatalf("白名单 CI 点名应 explicit，实得 %+v", got)
	}
}

// TestScopeDirectOnly 只收指派的来源不允许「未点名推断」。
func TestScopeDirectOnly(t *testing.T) {
	in := Input{Scope: ScopeJiraProject, Actor: "u1", Allowlisted: true, ScopeTakesAllMessages: false}
	got := Decide(in, Config{})
	if got.Disposition != DispositionIgnore || got.Reason != ReasonScopeDirectOnly {
		t.Fatalf("只收指派的作用域不应推断授权，实得 %+v", got)
	}
	// 点名仍然工作。
	in.Addressed = true
	if got := Decide(in, Config{}); got.Disposition != DispositionExplicit {
		t.Fatalf("只收指派 + 点名应 explicit，实得 %+v", got)
	}
}

// TestConfigOverrides 三格可配，且只影响自己那一格。
func TestConfigOverrides(t *testing.T) {
	base := Input{Actor: "u1", ScopeTakesAllMessages: true}
	cases := []struct {
		name string
		in   Input
		cfg  Config
		want Disposition
	}{
		{"非白名单点名放开到 inferred",
			func() Input { i := base; i.Addressed = true; return i }(),
			Config{UnlistedAddressed: DispositionInferred}, DispositionInferred},
		{"非白名单点名放开到 explicit",
			func() Input { i := base; i.Addressed = true; return i }(),
			Config{UnlistedAddressed: DispositionExplicit}, DispositionExplicit},
		{"白名单未点名收紧到 ignore",
			func() Input { i := base; i.Allowlisted = true; return i }(),
			Config{ListedUnaddressed: DispositionIgnore}, DispositionIgnore},
		{"非白名单未点名放开到 inferred",
			base, Config{UnlistedUnaddressed: DispositionInferred}, DispositionInferred},
	}
	for _, c := range cases {
		if got := Decide(c.in, c.cfg); got.Disposition != c.want {
			t.Errorf("%s: 期望 %q，实得 %q（%+v）", c.name, c.want, got.Disposition, got)
		}
	}
}

// TestInvalidConfigFailsClosed 非法档位必须 fail-closed 且留原因码。
// 若回落缺省，则「写错配置」会静默变成 inferred（放行），是 fail-open。
func TestInvalidConfigFailsClosed(t *testing.T) {
	bad := Disposition("bogus")
	inputs := []struct {
		name string
		in   Input
		cfg  Config
	}{
		{"非白名单点名", Input{Actor: "u1", Addressed: true, ScopeTakesAllMessages: true},
			Config{UnlistedAddressed: bad}},
		{"非白名单未点名", Input{Actor: "u1", ScopeTakesAllMessages: true},
			Config{UnlistedUnaddressed: bad}},
		{"白名单未点名", Input{Actor: "u1", Allowlisted: true, ScopeTakesAllMessages: true},
			Config{ListedUnaddressed: bad}},
	}
	for _, c := range inputs {
		got := Decide(c.in, c.cfg)
		if got.Disposition != DispositionIgnore || got.Reason != ReasonInvalidConfig {
			t.Errorf("%s: 非法配置应 fail-closed，实得 %+v", c.name, got)
		}
	}
}

// TestDecideTotal 全组合穷举：任何输入都产出三值之一 + 非空原因码 + 非空格子。
func TestDecideTotal(t *testing.T) {
	valid := map[Disposition]bool{
		DispositionExplicit: true, DispositionInferred: true, DispositionIgnore: true,
	}
	reasons := map[Reason]bool{
		ReasonAddressedExplicit: true, ReasonListedInferred: true, ReasonScopeDirectOnly: true,
		ReasonUnlistedAddressed: true, ReasonUnlistedUnaddressed: true, ReasonBotNeverAccepts: true,
		ReasonNoSenderAddressOnly: true, ReasonInvalidConfig: true,
	}
	cells := map[Cell]bool{
		CellListedAddressed: true, CellListedUnaddressed: true,
		CellUnlistedAddressed: true, CellUnlistedUnaddressed: true,
	}
	for _, actor := range []string{"", "u1"} {
		for _, listed := range []bool{true, false} {
			for _, addressed := range []bool{true, false} {
				for _, bot := range []bool{true, false} {
					for _, takesAll := range []bool{true, false} {
						in := Input{Actor: actor, Allowlisted: listed, Addressed: addressed,
							IsBot: bot, ScopeTakesAllMessages: takesAll}
						got := Decide(in, Config{})
						if !valid[got.Disposition] {
							t.Fatalf("非三值处置 %q（输入 %+v）", got.Disposition, in)
						}
						if !reasons[got.Reason] {
							t.Fatalf("未登记原因码 %q（输入 %+v）", got.Reason, in)
						}
						if !cells[got.Cell] {
							t.Fatalf("未登记格子 %q（输入 %+v）", got.Cell, in)
						}
					}
				}
			}
		}
	}
}

// TestEveryReasonAndDispositionReachable 每个常量都必须真的能被产出（防装饰常量）。
func TestEveryReasonAndDispositionReachable(t *testing.T) {
	seenR := map[Reason]bool{}
	seenD := map[Disposition]bool{}
	probes := []struct {
		in  Input
		cfg Config
	}{
		{Input{Actor: "u1", Allowlisted: true, Addressed: true, ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "u1", Allowlisted: true, ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "u1", Allowlisted: true, ScopeTakesAllMessages: false}, Config{}},
		{Input{Actor: "u1", Addressed: true, ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "u1", ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "bot", IsBot: true, Addressed: true, ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "", ScopeTakesAllMessages: true}, Config{}},
		{Input{Actor: "u1", Addressed: true, ScopeTakesAllMessages: true}, Config{UnlistedAddressed: Disposition("x")}},
	}
	for _, p := range probes {
		d := Decide(p.in, p.cfg)
		seenR[d.Reason] = true
		seenD[d.Disposition] = true
	}
	for _, r := range []Reason{
		ReasonAddressedExplicit, ReasonListedInferred, ReasonScopeDirectOnly,
		ReasonUnlistedAddressed, ReasonUnlistedUnaddressed, ReasonBotNeverAccepts,
		ReasonNoSenderAddressOnly, ReasonInvalidConfig,
	} {
		if !seenR[r] {
			t.Errorf("原因码 %q 无法被任何输入产出（装饰常量）", r)
		}
	}
	for _, d := range []Disposition{DispositionExplicit, DispositionInferred, DispositionIgnore} {
		if !seenD[d] {
			t.Errorf("处置 %q 无法被产出（装饰常量）", d)
		}
	}
}
