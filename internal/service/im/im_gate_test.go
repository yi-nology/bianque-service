// IM 侧准入适配（批次五百二十五，方案 §3.2 / §3.3）。
//
// 判据重点是**两段式的第二段真的接上了**：闸判定 → 会话建成 → 回填 session_id。
// 这段断掉不会报错，台账照样有行，只是永远连不上会话——复盘时看见的是一张
// 「判成什么但落到哪不知道」的表，而它看起来完全正常。
package im

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	channel "git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/intake"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func gateDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.AdmissionLog{}, &model.Mandate{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// TestAdapterTwoStageBackfill 判定带回台账 id；会话建成后回填成功合并立快照。
func TestAdapterTwoStageBackfill(t *testing.T) {
	db := gateDB(t)
	g := intake.NewGate(intake.ModeObserve, admission.Config{}, db, func() string { return "v1" })
	a := NewIntakeGate(g)
	if a == nil {
		t.Fatal("observe 档必须装配（不装配就永远没有数据集）")
	}
	ctx := context.Background()
	v := a.AdmitInbound(ctx, channel.InboundMessage{
		Channel: "lark-1", ChatType: "group", Sender: "u1", Text: "帮我看下",
	})
	if !v.Allow || v.Reason != "" {
		t.Fatalf("observe 档必须放行，got allow=%v reason=%q", v.Allow, v.Reason)
	}
	if v.LogID == 0 {
		t.Fatal("observe 档必须带回台账 id（否则第二段无从回填）")
	}
	// 强度存判定原话，不翻译：observe 档把 inferred 也接下，快照如实记。
	if v.Strength != string(admission.DispositionInferred) {
		t.Fatalf("强度必须是判定原话，got %q", v.Strength)
	}
	if !strings.HasPrefix(v.Basis, "admission:") {
		t.Fatalf("依据要能追回是哪一格判的，got %q", v.Basis)
	}
	if v.Scope == "" {
		t.Fatal("作用域快照不得为空（否则快照无从复核作用面）")
	}
	if err := a.OnAccepted(ctx, v, "sess-42"); err != nil {
		t.Fatalf("接单落地失败: %v", err)
	}
	var row model.AdmissionLog
	if err := db.First(&row, v.LogID).Error; err != nil {
		t.Fatalf("读台账失败: %v", err)
	}
	if row.SessionID != "sess-42" {
		t.Fatalf("台账必须连上会话，got %q", row.SessionID)
	}
	if row.PolicyVersion != "v1" {
		t.Fatalf("策略版本未落账，got %q", row.PolicyVersion)
	}
	// 事实面从既有数据取：群聊不点名 => Addressed=false，但通道已接入 => Allowlisted。
	if row.Addressed || !row.Allowlisted {
		t.Fatalf("事实面取值不对，got addressed=%v allowlisted=%v", row.Addressed, row.Allowlisted)
	}
	m, err := repo.GetMandate(ctx, db, "session", "sess-42")
	if err != nil || m == nil {
		t.Fatalf("接单必须立授权快照，got err=%v m=%v", err, m)
	}
	if m.Strength != v.Strength || m.Basis != v.Basis || m.ScopeJSON != v.Scope {
		t.Fatalf("快照必须逐字复制判定产物，got %+v", m)
	}
	if m.FacetsJSON == "" {
		t.Fatal("快照必须登记受影响的面（否则重校验只能整面判变更）")
	}
}

// TestAdapterEnforceBlocksUnaddressedGroup 群聊不点名在 enforce 档被拦，且有原因码。
func TestAdapterEnforceBlocksUnaddressedGroup(t *testing.T) {
	db := gateDB(t)
	g := intake.NewGate(intake.ModeEnforce,
		admission.Config{ListedUnaddressed: admission.DispositionIgnore}, db, func() string { return "v1" })
	a := NewIntakeGate(g).(*intakeAdapter)
	ctx := context.Background()
	v := a.AdmitInbound(ctx, channel.InboundMessage{
		Channel: "lark-1", ChatType: "group", Sender: "u1", Text: "@bot 你好",
	})
	if v.Allow {
		t.Fatal("enforce 档 + listed_unaddressed=ignore 必须拦下群聊未点名")
	}
	if !strings.Contains(v.Reason, string(admission.ReasonListedInferred)) {
		t.Fatalf("回投必须带原因码（支持侧要能 grep），got %q", v.Reason)
	}
	if v.Reason == string(admission.ReasonListedInferred) {
		t.Fatalf("回投不得只给内部英文码，got %q", v.Reason)
	}
	if v.LogID == 0 {
		t.Fatal("拒绝行同样要留账（「拦了多少」要可数）")
	}
	var row model.AdmissionLog
	if err := db.First(&row, v.LogID).Error; err != nil {
		t.Fatalf("读台账失败: %v", err)
	}
	if row.SessionID != "" {
		t.Fatalf("未接单的行不该有会话，got %q", row.SessionID)
	}
	if row.Disposition != string(admission.DispositionIgnore) {
		t.Fatalf("台账要记挡在哪一档，got %q", row.Disposition)
	}
}

// TestAdapterPrivateChatIsAddressed 私聊天然「对着 bot 说」，是 explicit 的最强格。
func TestAdapterPrivateChatIsAddressed(t *testing.T) {
	db := gateDB(t)
	g := intake.NewGate(intake.ModeEnforce, admission.Config{}, db, func() string { return "v1" })
	a := NewIntakeGate(g).(*intakeAdapter)
	v := a.AdmitInbound(context.Background(), channel.InboundMessage{
		Channel: "lark-1", ChatType: "p2p", Sender: "u1", Text: "你好",
	})
	if !v.Allow {
		t.Fatalf("私聊必须放行，got reason=%q", v.Reason)
	}
	if v.Strength != string(admission.DispositionExplicit) {
		t.Fatalf("私聊应判 explicit，got %q", v.Strength)
	}
}

// TestOnAcceptedMandateIsImmutable 同一会话再落一次不等于扩大授权：快照不可变。
func TestOnAcceptedMandateIsImmutable(t *testing.T) {
	db := gateDB(t)
	g := intake.NewGate(intake.ModeObserve, admission.Config{}, db, func() string { return "v1" })
	a := NewIntakeGate(g).(*intakeAdapter)
	ctx := context.Background()
	v1 := a.AdmitInbound(ctx, channel.InboundMessage{Channel: "c", ChatType: "group", Sender: "u1"})
	if err := a.OnAccepted(ctx, v1, "sess-x"); err != nil {
		t.Fatalf("首次落地失败: %v", err)
	}
	// 第二次带着「更强」的判定来，快照必须原样不动（扩大范围只能开新会话）。
	v2 := v1
	v2.Strength = string(admission.DispositionExplicit)
	v2.Basis = "admission:unlisted_addressed"
	v2.LogID = 0
	if err := a.OnAccepted(ctx, v2, "sess-x"); err != nil {
		t.Fatalf("二次落地失败: %v", err)
	}
	m, err := repo.GetMandate(ctx, db, "session", "sess-x")
	if err != nil || m == nil {
		t.Fatalf("读快照失败: %v", err)
	}
	if m.Strength != v1.Strength || m.Basis != v1.Basis {
		t.Fatalf("快照被改写了（不可变被破坏），got strength=%q basis=%q", m.Strength, m.Basis)
	}
	total, _, _, err := repo.MandateStats(ctx, db, "v1")
	if err != nil {
		t.Fatalf("统计失败: %v", err)
	}
	if total != 1 {
		t.Fatalf("同一会话只该有一份快照，got %d", total)
	}
}

// TestLegacyConfDoesNotAssemble 缺省档不装配：装了是空转，还会让人以为闸在生效。
func TestLegacyConfDoesNotAssemble(t *testing.T) {
	if g := NewIntakeGateFromConf(&conf.Config{}, gateDB(t)); g != nil {
		t.Fatalf("缺省（legacy）档不得装配闸，got %T", g)
	}
	cfg := &conf.Config{}
	cfg.Intake.Mode = "observe"
	if g := NewIntakeGateFromConf(cfg, gateDB(t)); g == nil {
		t.Fatal("observe 档必须装配")
	}
	if g := NewIntakeGate(nil); g != nil {
		t.Fatalf("nil 闸不得装配，got %T", g)
	}
}
