// 数据主体权利面守卫单测（批次二百六十八）：export=admin 或本人；erase=admin-only
// +最后一个 admin 保护；审计留痕先于删除；附件闭包被调。
package identity

import (
	"context"
	audit "git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"testing"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestUserDataRightsGuards(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.Session{}, &model.Event{}, &model.AuditLog{},
		&model.Setting{}, &model.Attachment{}, &model.CaseStep{}, &model.Feedback{},
		&model.AccessLog{}, &model.TeamMember{}, &model.MemoryAtom{}, &model.QuotaUsage{},
		&model.InviteCode{}, &model.SessionInput{}, &model.SessionTarget{}, &model.SessionCompact{},
		&model.SessionTodo{}, &model.SessionGrant{}, &model.SessionShare{}, &model.Credential{},
		&model.ImBinding{}, &model.UserAssetToggle{},
		// 助手个人偏好（0.20）：GDPR 导出/删除面按 username 直取——夹具缺表会整批失败。
		&model.UserPref{},
		// 工具调用账本（批691）：删除面按 base_session_id 级联——夹具缺表会让
		// GDPR 删除整批失败（批691 全量门禁管道掩盖了这处红，批692 补）。
		&model.Invocation{},
		// 副作用闸（批694）：动作行经账本调用 ID 圈定、资源行按会话前缀清。
		&model.EffectAction{}, &model.EffectResource{},
		// M3-C2 节点产物（bq_chain_node_result）与 M4-D 链产物声明（bq_chain_artifact_decl）：
		// GDPR 删除面按 session_id 级联，夹具缺表会让删除整批失败（与批691 Invocation 缺表同型）。
		&model.ChainNodeResult{}, &model.ChainArtifactDecl{},
		// M5-D 知识审核（bq_knowledge_review）：GDPR 删除面按会话/提交人级联。
		&model.KnowledgeReview{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	auditSvc := audit.NewAuditSvc(db, 0, audit.AuditForwardConfig{})
	svc := NewUserSvc(db, 0).SetAudit(auditSvc)
	var erasedPaths []string
	svc.SetAttachmentEraser(func(ps []string) { erasedPaths = append(erasedPaths, ps...) })

	for _, u := range []string{"root", "alice"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.User{}).Where("username = ?", "root").
		Update("role", bianqueauth.RoleAdmin).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", Creator: "alice", Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Attachment{FileID: "f1", Creator: "alice", Filename: "a.txt",
		Kind: "text", Path: "2026/10/f1.txt"}).Error; err != nil {
		t.Fatal(err)
	}

	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}
	aliceV := Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	bobV := Viewer{Identity: "bob", Role: bianqueauth.RoleUser}

	// export：本人可、admin 可、他人拒。
	if _, err := svc.ExportUserData(ctx, aliceV, "alice"); err != nil {
		t.Fatalf("本人导出应放行: %v", err)
	}
	if _, err := svc.ExportUserData(ctx, adminV, "alice"); err != nil {
		t.Fatalf("admin 导出应放行: %v", err)
	}
	if _, err := svc.ExportUserData(ctx, bobV, "alice"); err == nil {
		t.Fatal("他人导出应拒")
	}

	// erase：非 admin 拒。
	if _, _, err := svc.EraseUserData(ctx, aliceV, "alice"); err == nil {
		t.Fatal("非 admin 删除应拒")
	}
	// 最后一个 admin 不可删。
	if _, _, err := svc.EraseUserData(ctx, adminV, "root"); err == nil {
		t.Fatal("最后一个 admin 删除应拒")
	}
	// admin 删 alice：成功+附件闭包被调+审计留痕。
	rep, anonymized, err := svc.EraseUserData(ctx, adminV, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if anonymized == "" || rep["bq_session"] != 1 {
		t.Fatalf("回执不符: %s %+v", anonymized, rep)
	}
	if len(erasedPaths) != 1 || erasedPaths[0] != "2026/10/f1.txt" {
		t.Fatalf("附件闭包应被调: %v", erasedPaths)
	}
	rows, err := auditSvc.List(ctx, repo.AuditLogFilter{ActionPrefix: "user."})
	if err != nil {
		t.Fatal(err)
	}
	var sawExport, sawErase bool
	for _, r := range rows {
		switch r.Action {
		case audit.AuditUserExport:
			sawExport = true
		case audit.AuditUserErase:
			sawErase = true
		}
	}
	if !sawExport || !sawErase {
		t.Fatalf("导出与删除都应留痕: %+v", rows)
	}
	// 删除后导出报账号不存在。
	if _, err := svc.ExportUserData(ctx, adminV, "alice"); err == nil {
		t.Fatal("已删账号导出应拒")
	}
}
