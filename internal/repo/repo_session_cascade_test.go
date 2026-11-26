package repo

// 级联完备性守卫（反射）：每个带会话引用字段（*SessionID）的模型，其表必须在
// cascadeSessionTables（随会话删除）或 keepSessionRefTables（台账/审计显式保留）
// 之一登记——新增会话派生表漏登记在测试期暴露，而不是留下孤儿行/幽灵数据。

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oagentkit/goagent-kernel/invocation"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func allModels() []any {
	return []any{
		model.Session{}, model.CaseStep{}, model.Approval{}, model.Event{},
		model.ExpertToggle{}, model.McpToggle{}, model.Plugin{}, model.Credential{},
		model.EvalSet{}, model.EvalRun{}, model.EvalCaseResult{},
		model.TicketSource{}, model.TicketLink{}, model.Automation{}, model.AutomationRun{},
		model.Alert{}, model.ChainTemplate{}, model.Setting{},
		model.SessionInput{}, model.SessionTarget{}, model.SessionShare{}, model.SessionCompact{},
		model.User{}, model.Team{}, model.TeamMember{}, model.InviteCode{}, model.QuotaUsage{},
		model.AccessLog{}, model.ChainResume{}, model.Feedback{}, model.SessionTodo{},
		model.SessionGrant{}, model.MemoryAtom{}, model.MemorySubjectPage{},
		model.ImBinding{}, model.ImChannel{}, model.Attachment{},
		model.WebhookSource{}, model.WebhookEvent{}, model.Artifact{}, model.ArtifactVersion{},
		model.Invocation{},
	}
}

func TestSessionRefTablesRegistered(t *testing.T) {
	cascade := map[string]bool{}
	for _, tb := range cascadeSessionTables {
		cascade[tb.name] = true
	}
	keep := map[string]bool{}
	for _, tb := range keepSessionRefTables {
		keep[tb] = true
	}
	// 附件走 service 层文件级联（atts.DeleteForSession），不进 DB 级联清单。
	keep[model.Attachment{}.TableName()] = true

	for _, m := range allModels() {
		tabler, ok := m.(interface{ TableName() string })
		if !ok {
			t.Fatalf("%T 缺 TableName()", m)
		}
		table := tabler.TableName()
		if table == (model.Session{}.TableName()) {
			continue // 会话主表本身是级联删除的删除目标，非「派生表」
		}
		tref := reflect.TypeOf(m)
		refField := ""
		for i := 0; i < tref.NumField(); i++ {
			if strings.Contains(tref.Field(i).Name, "SessionID") {
				refField = tref.Field(i).Name
				break
			}
		}
		if refField == "" {
			continue // 非会话引用表
		}
		if !cascade[table] && !keep[table] {
			t.Errorf("%s.%s 未登记：既不在 cascadeSessionTables 也不在 keepSessionRefTables——删除会话将留孤儿行", table, refField)
		}
	}
	// 清单互斥：一张表不能同时既删又留。
	for tb := range cascade {
		if keep[tb] {
			t.Errorf("%s 同时出现在级联与保留清单", tb)
		}
	}
}

func TestDeleteSessionCascadeCoversAllDerivations(t *testing.T) {
	db, ctx := transitionFixture(t)
	// 全家桶迁移 + 种数据：级联后所有派生表对该会话归零。
	if err := db.AutoMigrate(&model.SessionShare{}, &model.SessionCompact{}, &model.SessionTarget{},
		&model.ChainResume{}, &model.SessionTodo{}, &model.Feedback{}, &model.SessionGrant{},
		&model.ImBinding{}, &model.TicketLink{}, &model.Artifact{}, &model.ArtifactVersion{},
		&model.CaseStep{}, &model.Approval{}, &model.Invocation{},
		&model.EffectAction{}, &model.EffectResource{}); err != nil {
		t.Fatal(err)
	}
	mkSession(t, db, "s-del", model.SessionSucceeded)
	seed := []struct {
		exec  func() error
		table string
	}{
		{func() error { return db.Create(&model.SessionShare{SessionID: "s-del", Token: "tok"}).Error }, model.SessionShare{}.TableName()},
		{func() error { return db.Create(&model.SessionCompact{SessionID: "s-del"}).Error }, model.SessionCompact{}.TableName()},
		{func() error { return db.Create(&model.SessionTarget{SessionID: "s-del", Status: "active"}).Error }, model.SessionTarget{}.TableName()},
		{func() error { return db.Create(&model.ChainResume{SessionID: "s-del"}).Error }, model.ChainResume{}.TableName()},
		{func() error { return db.Create(&model.SessionTodo{SessionID: "s-del"}).Error }, model.SessionTodo{}.TableName()},
		{func() error { return db.Create(&model.Feedback{SessionID: "s-del"}).Error }, model.Feedback{}.TableName()},
		{func() error { return db.Create(&model.SessionGrant{SessionID: "s-del", GrantKey: "*"}).Error }, model.SessionGrant{}.TableName()},
		{func() error { return db.Create(&model.ImBinding{SessionID: "s-del"}).Error }, model.ImBinding{}.TableName()},
		{func() error { return db.Create(&model.TicketLink{SessionID: "s-del"}).Error }, model.TicketLink{}.TableName()},
		{func() error {
			return db.Create(&model.Artifact{SessionID: "s-del", ArtifactID: "art-1", Kind: "script", Title: "t"}).Error
		}, model.Artifact{}.TableName()},
		{func() error { return db.Create(&model.CaseStep{SessionID: "s-del", CaseID: "c1"}).Error }, model.CaseStep{}.TableName()},
		{func() error { return db.Create(&model.Approval{SessionID: "s-del"}).Error }, model.Approval{}.TableName()},
		{func() error {
			return db.Create(&model.Event{SessionID: "s-del", Type: "x", Payload: MustPayload(nil)}).Error
		}, model.Event{}.TableName()},
		{func() error {
			return db.Create(&model.SessionInput{SessionID: "s-del", Status: InputConsumed, Content: "x"}).Error
		}, model.SessionInput{}.TableName()},
	}
	for i, sd := range seed {
		if err := sd.exec(); err != nil {
			t.Fatalf("种 %s 失败: %v", sd.table, err)
		}
		_ = i
	}
	if err := db.Create(&model.ArtifactVersion{ArtifactID: "art-1", Seq: 1}).Error; err != nil {
		t.Fatal(err)
	}
	// 工具调用账本（批691）：作用域是会话#环节 ⇒ 级联必须按基会话列命中。
	if err := NewInvocationStore(db).Plan(ctx, invocation.Entry{
		SessionID: model.InvocationScope("s-del", 5), CallID: "c-del", Tool: "shell_exec",
		ArgsDigest: invocation.Digest([]byte(`{"cmd":"uptime"}`)), State: invocation.StatePlanned,
	}); err != nil {
		t.Fatalf("账本夹具落库失败: %v", err)
	}
	// 副作用闸（批694）：动作行 key=账本调用 ID、资源行=会话#环节/工具。
	if err := db.Create(&model.EffectAction{Tenant: "", Key: "c-del", Done: true, HasResult: true,
		Result: []byte("tool-output")}).Error; err != nil {
		t.Fatalf("副作用闸动作行夹具失败: %v", err)
	}
	if err := db.Create(&model.EffectResource{Tenant: "",
		Resource: model.InvocationScope("s-del", 5) + "/shell_exec"}).Error; err != nil {
		t.Fatalf("副作用闸资源行夹具失败: %v", err)
	}
	if err := DeleteSessionCascade(ctx, db, "s-del"); err != nil {
		t.Fatalf("级联删除失败: %v", err)
	}
	for _, sd := range seed {
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM "+sd.table+" WHERE session_id = ?", "s-del").Row().Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s 未级联清理（残留 %d 行）", sd.table, n)
		}
	}
	var vn int64
	if err := db.Raw("SELECT COUNT(*) FROM "+model.ArtifactVersion{}.TableName()+" WHERE artifact_id = ?", "art-1").Row().Scan(&vn); err != nil {
		t.Fatal(err)
	}
	if vn != 0 {
		t.Fatalf("产物版本未级联清理（残留 %d 行）", vn)
	}
	// 账本按基会话列级联（session_id 列是作用域值，裸等值匹配不到）。
	var invN int64
	if err := db.Raw("SELECT COUNT(*) FROM "+model.Invocation{}.TableName()+" WHERE base_session_id = ?", "s-del").
		Row().Scan(&invN); err != nil {
		t.Fatal(err)
	}
	if invN != 0 {
		t.Fatalf("工具调用账本未级联清理（残留 %d 行）", invN)
	}
	// 副作用闸两表按各自关联面级联（动作行经调用 ID、资源行经前缀）。
	var effectActionN, effectResourceN int64
	db.Model(&model.EffectAction{}).Where("key = ?", "c-del").Count(&effectActionN)
	db.Model(&model.EffectResource{}).
		Where("resource LIKE ?", model.InvocationScope("s-del", 5)+"/%").Count(&effectResourceN)
	if effectActionN != 0 || effectResourceN != 0 {
		t.Fatalf("副作用闸未级联清理（action=%d resource=%d）", effectActionN, effectResourceN)
	}
}
