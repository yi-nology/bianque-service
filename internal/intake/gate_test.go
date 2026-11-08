// 入口准入闸语义（批次五百二十五，方案 §3.2）：三档 × 矩阵格子 × 台账落库。
//
// 判据的重点不在「Decide 算得对」（那是 admission 包的事，已独立钉住），而在
// **配对关系**：判定了就必须记账、observe 必须不改行为、enforce 必须真的拦。
// 这三条任意一条断掉都不报错——只让复盘数据悄悄失真，故逐条钉死。
package intake

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newGateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.AdmissionLog{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func rows(t *testing.T, db *gorm.DB) []model.AdmissionLog {
	t.Helper()
	var out []model.AdmissionLog
	if err := db.Order("id").Find(&out).Error; err != nil {
		t.Fatalf("读台账失败: %v", err)
	}
	return out
}

func versionFunc(v string) func() string { return func() string { return v } }

// TestLegacyModeDoesNotJudgeOrLog legacy 是唯一的回退档：不判、不记，放行。
func TestLegacyModeDoesNotJudgeOrLog(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeLegacy, admission.Config{}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u1"})
	if !res.Allow {
		t.Fatal("legacy 档必须放行（接线前行为）")
	}
	if res.Logged {
		t.Fatal("legacy 档不得写台账（写了就是「有判定」的假象）")
	}
	if res.Decision.Disposition != "" {
		t.Fatalf("legacy 档不得伪造判定，got %q", res.Decision.Disposition)
	}
	if n := len(rows(t, db)); n != 0 {
		t.Fatalf("legacy 档台账应为 0 行，got %d", n)
	}
}

// TestObserveLogsButNeverBlocks observe 的存在理由就是「照常研判、只写台账、什么都
// 不改变」；它若能拦，就与 enforce 无差别，也失去「放权前的证据」这个用途。
func TestObserveLogsButNeverBlocks(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeObserve, admission.Config{}, db, versionFunc("v1"))
	// 不在白名单 + 未点名 = 矩阵里最该被拒的一格。
	res := g.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u1"})
	if !res.Allow {
		t.Fatal("observe 档不得拦截")
	}
	if !res.Logged {
		t.Fatal("observe 档必须写台账（否则与 legacy 无差别，且没有数据集）")
	}
	got := rows(t, db)
	if len(got) != 1 {
		t.Fatalf("台账应恰 1 行，got %d", len(got))
	}
	if got[0].Disposition != string(admission.DispositionIgnore) {
		t.Fatalf("判定应如实记录为 ignore，got %q", got[0].Disposition)
	}
	if got[0].WouldAccept {
		t.Fatal("would_accept 必须随处置档：ignore 不得记为正")
	}
	if got[0].SessionID != "" {
		t.Fatalf("observe 档不得回填会话（那是 enforce 的事），got %q", got[0].SessionID)
	}
	if got[0].PolicyVersion != "v1" {
		t.Fatalf("策略版本未落账，got %q", got[0].PolicyVersion)
	}
}

// TestEnforceBlocksIgnore enforce 是唯一会真的拦的档。
func TestEnforceBlocksIgnore(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeEnforce, admission.Config{}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u1"})
	if res.Allow {
		t.Fatal("enforce 档必须拦下 ignore 格")
	}
	if string(res.Decision.Reason) != string(admission.ReasonUnlistedUnaddressed) {
		t.Fatalf("原因码应是 unlisted_unaddressed，got %q", res.Decision.Reason)
	}
	if !res.Logged {
		t.Fatal("enforce 档同样必须记账（拦了多少要可数）")
	}
}

// TestEnforceAllowsExplicit 白名单 + 点名 = 最强格，任何档都必须放行。
func TestEnforceAllowsExplicit(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeEnforce, admission.Config{UnlistedUnaddressed: admission.DispositionIgnore}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{
		Scope: admission.ScopeIMGroup, Actor: "u1", Addressed: true, Allowlisted: true,
		ScopeTakesAllMessages: true,
	})
	if !res.Allow || res.Decision.Disposition != admission.DispositionExplicit {
		t.Fatalf("白名单+点名必须放行且记 explicit，got allow=%v d=%q", res.Allow, res.Decision.Disposition)
	}
}

// TestWouldAcceptFollowsDisposition would_accept 必须**由处置档推出**，不许另写一套
// 判断——那正是本仓「两处判定必漂」的形态（这里漂了，复盘会得出与拦截不一致的结论）。
func TestWouldAcceptFollowsDisposition(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeObserve, admission.Config{}, db, versionFunc("v1"))
	cases := []struct {
		name  string
		facts Facts
		want  bool
	}{
		{"白名单+点名", Facts{Scope: admission.ScopeIMGroup, Actor: "u", Addressed: true, Allowlisted: true, ScopeTakesAllMessages: true}, true},
		{"白名单+未点名(收全部)", Facts{Scope: admission.ScopeIMGroup, Actor: "u", Allowlisted: true, ScopeTakesAllMessages: true}, true},
		{"不在白名单+未点名", Facts{Scope: admission.ScopeIMGroup, Actor: "u"}, false},
	}
	for _, c := range cases {
		res := g.Admit(context.Background(), c.facts)
		if !res.Logged {
			t.Fatalf("%s: 台账未落", c.name)
		}
		if got := res.Decision.Disposition != admission.DispositionIgnore; got != c.want {
			t.Fatalf("%s: would_accept 与处置档不一致（got decision=%q want=%v）", c.name, res.Decision.Disposition, c.want)
		}
	}
	got := rows(t, db)
	if len(got) != len(cases) {
		t.Fatalf("台账行数 %d != 用例 %d", len(got), len(cases))
	}
	for i, c := range cases {
		if got[i].WouldAccept != c.want {
			t.Fatalf("%s: 落库 would_accept=%v want=%v", c.name, got[i].WouldAccept, c.want)
		}
	}
}

// TestBotNeverAcceptsEvenListedAddressed 机器人的安全底线不随档位与配置改变。
func TestBotNeverAcceptsEvenListedAddressed(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeEnforce, admission.Config{UnlistedAddressed: admission.DispositionExplicit}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{
		Scope: admission.ScopeIMGroup, Actor: "bot", Addressed: true, Allowlisted: true, IsBot: true,
		ScopeTakesAllMessages: true,
	})
	if res.Allow {
		t.Fatal("机器人永不接单（借 bot 提权是这条规则的唯一目的）")
	}
	if string(res.Decision.Reason) != string(admission.ReasonBotNeverAccepts) {
		t.Fatalf("原因码应是 bot_never_accepts，got %q", res.Decision.Reason)
	}
}

// TestNoSenderRequiresAddress 无发送者的来源（CI 回执/告警 webhook）只有点名格可用。
func TestNoSenderRequiresAddress(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeEnforce, admission.Config{}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{Scope: admission.ScopeAlertSource})
	if res.Allow {
		t.Fatal("无发送者 + 未点名必须 ignore")
	}
	if string(res.Decision.Reason) != string(admission.ReasonNoSenderAddressOnly) {
		t.Fatalf("原因码应是 no_sender_requires_address，got %q", res.Decision.Reason)
	}
}

// TestInvalidMatrixFailsClosed 配置写坏的档位不得静默变成缺省（缺省里有放行格）。
func TestInvalidMatrixFailsClosed(t *testing.T) {
	db := newGateDB(t)
	g := NewGate(ModeEnforce, admission.Config{ListedUnaddressed: admission.Disposition("maybe")}, db, versionFunc("v1"))
	res := g.Admit(context.Background(), Facts{
		Scope: admission.ScopeIMGroup, Actor: "u", Allowlisted: true, ScopeTakesAllMessages: true,
	})
	if res.Allow {
		t.Fatal("非法档位必须 fail-closed")
	}
	if string(res.Decision.Reason) != string(admission.ReasonInvalidConfig) {
		t.Fatalf("原因码应是 invalid_config_fail_closed，got %q", res.Decision.Reason)
	}
}

// TestPolicyVersionTakenAtAdmitTime 版本必须**判定时取**：装配早于规则登记时，
// 值拷贝会把空版本永久钉进台账（之后就再也看不出「这条判定是哪版策略下做的」）。
func TestPolicyVersionTakenAtAdmitTime(t *testing.T) {
	db := newGateDB(t)
	v := "v1"
	g := NewGate(ModeObserve, admission.Config{}, db, func() string { return v })
	g.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u"})
	v = "v2"
	g.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u"})
	got := rows(t, db)
	if len(got) != 2 || got[0].PolicyVersion != "v1" || got[1].PolicyVersion != "v2" {
		t.Fatalf("策略版本必须按行取当时值，got %+v", got)
	}
}

// TestNilGateAndNilDB nil 闸放行；台账面缺失时判定照做但不阻断。
func TestNilGateAndNilDB(t *testing.T) {
	var g *Gate
	if !g.Admit(context.Background(), Facts{}).Allow {
		t.Fatal("nil 闸必须放行（未装配 = 存量行为）")
	}
	if g.Mode() != ModeLegacy {
		t.Fatalf("nil 闸的档位应报 legacy，got %q", g.Mode())
	}
	noDB := NewGate(ModeEnforce, admission.Config{}, nil, versionFunc("v1"))
	res := noDB.Admit(context.Background(), Facts{Scope: admission.ScopeIMGroup, Actor: "u"})
	if res.Allow {
		t.Fatal("无台账也必须照常判定（enforce 仍要拦）")
	}
	if res.Logged || res.LogErr != nil {
		t.Fatalf("无 db 时 Logged=false 且不报错，got logged=%v err=%v", res.Logged, res.LogErr)
	}
}

// TestParseModeUnknownFallsToLegacy 写错的档位回到「接线前」，而不是收窄所有入口。
func TestParseModeUnknownFallsToLegacy(t *testing.T) {
	for _, in := range []string{"", "auto", "ENFORCE", "on"} {
		if got := ParseMode(in); got != ModeLegacy {
			t.Fatalf("ParseMode(%q) = %q，必须回落 legacy", in, got)
		}
	}
	if ParseMode("observe") != ModeObserve || ParseMode("enforce") != ModeEnforce {
		t.Fatal("已知档位必须原样识别")
	}
}
