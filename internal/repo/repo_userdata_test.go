// repo_userdata 单测（批次二百六十八）：导出分组齐全、删除级联干净、user 行匿名化、
// 豁免面（audit_log）不删。
package repo

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/goagent-kernel/invocation"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func openUserDataDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(
		&model.User{}, &model.Session{}, &model.Event{}, &model.CaseStep{},
		&model.Feedback{}, &model.AccessLog{}, &model.AuditLog{}, &model.TeamMember{},
		&model.MemoryAtom{}, &model.Attachment{}, &model.QuotaUsage{}, &model.InviteCode{},
		&model.SessionInput{}, &model.SessionTarget{}, &model.SessionCompact{},
		&model.SessionTodo{}, &model.SessionGrant{}, &model.SessionShare{}, &model.Credential{},
		&model.ImBinding{}, &model.Setting{}, &model.UserAssetToggle{},
		&model.UserPref{},
		&model.Invocation{},
		&model.ChainNodeResult{},
		&model.ChainArtifactDecl{},
		&model.KnowledgeReview{},
		&model.EffectAction{}, &model.EffectResource{},
	); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedUserData(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	if err := CreateUser(ctx, db, &model.User{Username: "alice", PwdHash: "h", Role: "user", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", Creator: "alice", Status: "done", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s2", Creator: "bob", Status: "done", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := InsertEvent(ctx, db, &model.Event{SessionID: "s1", Type: "delta", Payload: MustPayload(map[string]any{"x": 1}), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := InsertEvent(ctx, db, &model.Event{SessionID: "s2", Type: "delta", Payload: MustPayload(map[string]any{"x": 2}), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Feedback{SessionID: "s1", Creator: "alice", Kind: "helpful", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := InsertAccessLogs(ctx, db, []model.AccessLog{{Ts: now, Identity: "alice", Path: "/api/v1/sessions"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TeamMember{TeamSlug: "t1", Username: "alice", Role: "member", Source: "manual"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.MemoryAtom{SubjectKind: "host", Subject: "h1", Assertion: "a",
		Kind: "fact", Signature: "sig-1", Status: "active", SourceSessionID: "s1", CreatedBy: "distill", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Attachment{FileID: "f1", SessionID: "s1", Creator: "alice",
		Filename: "a.txt", Kind: "text", Size: 1, Path: "2026/10/f1.txt", CreatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	// 审计行（豁免面：删除不得触碰）。
	if err := AppendAuditLog(ctx, db, &model.AuditLog{Ts: NormalizeAuditTs(now), Actor: "alice",
		Action: "auth.login", Detail: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	// 用户资产作用域（批 680）：个人可用面配置属于用户数据，导出可见、删除必清。
	if err := db.Create(&model.UserAssetToggle{Username: "alice", Layer: model.AssetLayerSelf,
		Kind: model.AssetKindExpert, AssetKey: "specialists/k8s-health", Disabled: true, UpdatedAt: now}).Error; err != nil {
		t.Fatal(err)
	}
	// 助手个人偏好（0.20）：用户数据，导出可见、删除必清。
	if err := db.Create(&model.UserPref{Username: "alice", CustomRules: "回答用中文", Thinking: "on"}).Error; err != nil {
		t.Fatal(err)
	}
	// 工具调用账本（批691）：作用域=会话#环节（经生产路径落库 ⇒ 基会话列由剥壳填充）。
	st := NewInvocationStore(db)
	for _, e := range []invocation.Entry{
		{SessionID: model.InvocationScope("s1", 3), CallID: "call-a1", Tool: "shell_exec",
			ArgsDigest: invocation.Digest([]byte(`{"cmd":"uptime"}`)), State: invocation.StatePlanned},
		{SessionID: model.InvocationScope("s2", 1), CallID: "call-b1", Tool: "shell_exec",
			ArgsDigest: invocation.Digest([]byte(`{"cmd":"uptime"}`)), State: invocation.StatePlanned},
	} {
		if err := st.Plan(ctx, e); err != nil {
			t.Fatalf("账本夹具落库失败: %v", err)
		}
	}
	// 副作用闸（批694）：动作行 key=调用 ID（与上面账本行对应）、资源行是
	// 「会话#环节/工具」串——删除面分别按调用 ID 与前缀圈定。
	for _, row := range []model.EffectAction{
		{Tenant: "", Key: "call-a1", Done: true, HasResult: true, Result: []byte("alice-tool-output")},
		{Tenant: "", Key: "call-b1", Done: true, HasResult: true, Result: []byte("bob-tool-output")},
	} {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("副作用闸动作行夹具失败: %v", err)
		}
	}
	for _, res := range []string{
		model.InvocationScope("s1", 3) + "/shell_exec",
		model.InvocationScope("s2", 1) + "/shell_exec",
	} {
		if err := db.Create(&model.EffectResource{Tenant: "", Resource: res}).Error; err != nil {
			t.Fatalf("副作用闸资源行夹具失败: %v", err)
		}
	}
}

func TestExportUserData(t *testing.T) {
	db := openUserDataDB(t)
	seedUserData(t, db)
	bundle, err := ExportUserData(context.Background(), db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"user", "sessions", "events", "feedback", "im_bindings",
		"attachments", "access_log_recent", "quota_usage", "team_memberships", "memory_atoms_derived",
		"user_asset_toggles"} {
		if _, ok := bundle[key]; !ok {
			t.Fatalf("导出缺分组 %s", key)
		}
	}
	if ids, _ := bundle["session_ids"].([]string); len(ids) != 1 || ids[0] != "s1" {
		t.Fatalf("会话应仅本人 s1: %v", bundle["session_ids"])
	}
	if evs, _ := bundle["events"].([]model.Event); len(evs) != 1 || evs[0].SessionID != "s1" {
		t.Fatalf("事件应仅 s1 级联: %d", len(evs))
	}
	if u, _ := bundle["user"].(map[string]any); u == nil || u["username"] != "alice" {
		t.Fatal("user 分组形态不符")
	} else if _, has := u["pwd_hash"]; has {
		t.Fatal("口令哈希不得导出")
	}
	if prefs, _ := bundle["user_prefs"].([]model.UserPref); len(prefs) != 1 || prefs[0].CustomRules != "回答用中文" {
		t.Fatalf("个人偏好应导出: %+v", bundle["user_prefs"])
	}
	if _, err := ExportUserData(context.Background(), db, "ghost"); err == nil {
		t.Fatal("不存在账号应报错")
	}
}

func TestEraseUserData(t *testing.T) {
	db := openUserDataDB(t)
	seedUserData(t, db)
	ctx := context.Background()

	paths, err := AttachmentPathsByCreator(ctx, db, "alice")
	if err != nil || len(paths) != 1 || paths[0] != "2026/10/f1.txt" {
		t.Fatalf("附件路径应先行可取: %v %v", paths, err)
	}

	rep, anonymized, err := EraseUserData(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if anonymized != "erased-1" {
		t.Fatalf("匿名化名不符: %s", anonymized)
	}
	if rep["bq_session"] != 1 || rep["bq_event"] != 1 || rep["bq_feedback"] != 1 ||
		rep["bq_access_log"] != 1 || rep["bq_team_member"] != 1 || rep["bq_memory_atom"] != 1 ||
		rep["bq_attachment"] != 1 || rep["bq_user_asset_toggle"] != 1 || rep["bq_invocation"] != 1 ||
		rep["bq_user_pref"] != 1 ||
		rep["bq_effect_action"] != 1 || rep["bq_effect_resource"] != 1 {
		t.Fatalf("回执计数不符: %+v", rep)
	}
	// 副作用闸随会话级联（批694：动作行按调用 ID、资源行按会话前缀）。
	var effectActionN int64
	db.Model(&model.EffectAction{}).Where("key = ?", "call-a1").Count(&effectActionN)
	var aliceEffects int64
	db.Model(&model.EffectResource{}).
		Where("resource LIKE ?", model.InvocationScope("s1", 3)+"/%").Count(&aliceEffects)
	if effectActionN != 0 || aliceEffects != 0 {
		t.Fatalf("副作用闸行未清理: action=%d resource=%d", effectActionN, aliceEffects)
	}
	// 工具调用账本随会话级联（批691：作用域含环节后缀 ⇒ 删除面按基会话列匹配）。
	var invN int64
	db.Model(&model.Invocation{}).Where("base_session_id = ?", "s1").Count(&invN)
	if invN != 0 {
		t.Fatalf("账本行未随会话清理: %d", invN)
	}
	// 个人可用面配置随删除清空（批 680：此前漏注册 ⇒ 同名账号重建会继承旧天花板）。
	var toggleN int64
	db.Model(&model.UserAssetToggle{}).Where("username = ?", "alice").Count(&toggleN)
	if toggleN != 0 {
		t.Fatalf("用户资产作用域行未清理: %d", toggleN)
	}

	// 他人数据零波及。
	var bobSess int64
	db.Model(&model.Session{}).Where("creator = ?", "bob").Count(&bobSess)
	if bobSess != 1 {
		t.Fatal("bob 会话被波及")
	}
	var bobEvents int64
	db.Model(&model.Event{}).Where("session_id = ?", "s2").Count(&bobEvents)
	if bobEvents != 1 {
		t.Fatal("bob 事件被波及")
	}
	var bobInv int64
	db.Model(&model.Invocation{}).Where("base_session_id = ?", "s2").Count(&bobInv)
	if bobInv != 1 {
		t.Fatalf("bob 账本被波及: %d", bobInv)
	}
	var bobEffects int64
	db.Model(&model.EffectAction{}).Where("key = ?", "call-b1").Count(&bobEffects)
	if bobEffects != 1 {
		t.Fatalf("bob 副作用闸动作行被波及: %d", bobEffects)
	}
	// 豁免面：审计行原样。
	var auditN int64
	db.Model(&model.AuditLog{}).Count(&auditN)
	if auditN != 1 {
		t.Fatal("audit_log 豁免面被删")
	}
	// user 行匿名化保留且不可登录。
	var u model.User
	if err := db.First(&u, 1).Error; err != nil {
		t.Fatal(err)
	}
	if u.Username != "erased-1" || u.PwdHash != "!" || u.DisabledAt == nil || u.OidcSub != nil {
		t.Fatalf("匿名化不完整: %+v", u)
	}
	// 二次删除：账号不存在（用户名已改）。
	if _, _, err := EraseUserData(ctx, db, "alice"); err == nil {
		t.Fatal("二次删除应报账号不存在")
	}
}
