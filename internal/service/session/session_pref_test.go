package session

// 助手偏好 → 新会话缺省值（0.20）：规则/思考档/策略档三面；显式请求压过偏好；
// 机器身份与匿名不吃个人偏好。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestCreateAppliesUserPrefDefaults(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.UserPref{}); err != nil {
		t.Fatalf("migrate user_pref: %v", err)
	}
	if err := repo.UpsertUserPref(context.Background(), db, &model.UserPref{
		Username: "alice", CustomRules: "默认规则：回答用中文", Thinking: "on", PolicyMode: "plan",
	}); err != nil {
		t.Fatalf("写偏好: %v", err)
	}
	svc := newIsoSvcOn(t, db, false, nil)

	// 未显式给三项 ⇒ 全部取偏好缺省。
	sess, err := svc.Create(context.Background(), "incident", "磁盘告警", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if sess.CustomInstruction != "默认规则：回答用中文" || sess.Thinking != "on" || sess.PolicyMode != "plan" {
		t.Fatalf("偏好未落地: rules=%q thinking=%q policy=%q", sess.CustomInstruction, sess.Thinking, sess.PolicyMode)
	}

	// 显式请求压过偏好（规则/策略；思考档创建面没有显式参数，走偏好）。
	sess2, err := svc.Create(context.Background(), "incident", "网络告警", "h1", "", "", "confirm", "显式规则", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话2: %v", err)
	}
	if sess2.CustomInstruction != "显式规则" || sess2.PolicyMode != "confirm" {
		t.Fatalf("显式请求被偏好覆盖: rules=%q policy=%q", sess2.CustomInstruction, sess2.PolicyMode)
	}
}

func TestCreateSkipsUserPrefForMachineCreator(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.UserPref{}); err != nil {
		t.Fatalf("migrate user_pref: %v", err)
	}
	machine := model.CreatorAlerts + "webhook"
	if err := repo.UpsertUserPref(context.Background(), db, &model.UserPref{
		Username: machine, CustomRules: "机器不该吃", Thinking: "on", PolicyMode: "plan",
	}); err != nil {
		t.Fatalf("写偏好: %v", err)
	}
	svc := newIsoSvcOn(t, db, false, nil)
	sess, err := svc.Create(context.Background(), "incident", "告警", "h1", "", "", "", "", machine, vAdmin)
	if err != nil {
		t.Fatalf("建机器会话: %v", err)
	}
	if sess.CustomInstruction != "" || sess.Thinking != "" || sess.PolicyMode == "plan" {
		t.Fatalf("机器身份吃到了个人偏好: rules=%q thinking=%q policy=%q", sess.CustomInstruction, sess.Thinking, sess.PolicyMode)
	}
}

func TestCreateWithExplicitThinking(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.UserPref{}); err != nil {
		t.Fatalf("migrate user_pref: %v", err)
	}
	if err := repo.UpsertUserPref(context.Background(), db, &model.UserPref{
		Username: "alice", Thinking: "on",
	}); err != nil {
		t.Fatalf("写偏好: %v", err)
	}
	svc := newIsoSvcOn(t, db, false, nil)

	// 显式 thinking 压过偏好。
	sess, err := svc.CreateWithThinking(context.Background(), "incident", "显式速答", "h1", "", "", "", "", "off", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if sess.Thinking != "off" {
		t.Fatalf("显式 thinking 应压过偏好，实得 %q", sess.Thinking)
	}
	// 非法值创建前拒绝。
	if _, err := svc.CreateWithThinking(context.Background(), "incident", "非法档", "h1", "", "", "", "", "deep", "", "alice", vAlice); err == nil {
		t.Fatal("非法 thinking 应拒绝")
	}
	// 匿名 + anon_force_fast：显式 on 也被钳成 off。
	svc.SetAnonForceFast(true)
	anon := identity.Viewer{Identity: "anon:c9", Role: "anonymous"}
	sess2, err := svc.CreateWithThinking(context.Background(), "incident", "匿名深思", "h1", "", "", "", "", "on", "", "anon:c9", anon)
	if err != nil {
		t.Fatalf("建匿名会话: %v", err)
	}
	if sess2.Thinking != "off" {
		t.Fatalf("匿名应强制快档，实得 %q", sess2.Thinking)
	}
}

func TestCreateWithProject(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.UserPref{}, &model.Project{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&model.Project{ID: "proj-a", Name: "支付网关", Creator: "alice"}).Error; err != nil {
		t.Fatalf("project fixture: %v", err)
	}
	svc := newIsoSvcOn(t, db, false, nil)
	sess, err := svc.CreateWithThinking(context.Background(), "incident", "项目归属", "h1", "", "", "", "", "", "proj-a", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if sess.ProjectID != "proj-a" {
		t.Fatalf("project_id 未落: %q", sess.ProjectID)
	}
	// 不可见项目拒绝（bob 非创建者/非团队成员）。
	if _, err := svc.CreateWithThinking(context.Background(), "incident", "越权项目", "h1", "", "", "", "", "", "proj-a", "bob", vBob); err == nil {
		t.Fatal("不可见项目应拒绝")
	}
	if _, err := svc.CreateWithThinking(context.Background(), "incident", "不存在项目", "h1", "", "", "", "", "", "proj-x", "alice", vAlice); err == nil {
		t.Fatal("不存在项目应拒绝")
	}
}
