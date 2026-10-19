// 会话产物服务单测（批次八十六）：登记校验/版本链/聚合视图/版本取回/发布缝。
// 批次八十七追加：模型策略门 + 用户 token 预算。
package content

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"

	"git.enjoye.top/enjoydream/bianque/internal/service/settings"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newArtifactSvc(t *testing.T) (*ArtifactSvc, *[]map[string]any) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Artifact{}, &model.ArtifactVersion{}, &model.Session{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Create(&model.Session{SessionID: "sess-art", CaseID: "case-art", Status: "succeeded", Creator: "tester"}).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}
	svc := NewArtifactSvc(db)
	events := &[]map[string]any{}
	svc.SetPublisher(func(sessionID, caseID string, payload map[string]any) {
		*events = append(*events, payload)
	})
	return svc, events
}

func TestArtifactRegisterValidation(t *testing.T) {
	svc, _ := newArtifactSvc(t)
	ctx := context.Background()

	if _, _, err := svc.Register(ctx, RegisterInput{SessionID: "sess-art", Kind: "wat", Title: "t", Content: "c"}); err == nil {
		t.Error("非法 kind 应 400")
	}
	if _, _, err := svc.Register(ctx, RegisterInput{SessionID: "sess-art", Kind: "script", Title: "", Content: "c"}); err == nil {
		t.Error("空 title 应 400")
	}
	if _, _, err := svc.Register(ctx, RegisterInput{SessionID: "sess-art", Kind: "script", Title: "t", Content: ""}); err == nil {
		t.Error("空 content 应 400")
	}
	if _, _, err := svc.Register(ctx, RegisterInput{
		SessionID: "sess-art", Kind: "script", Title: "t",
		Content: strings.Repeat("x", 256*1024+1),
	}); err == nil {
		t.Error("超 256KB 应 400")
	}
	if _, _, err := svc.Register(ctx, RegisterInput{SessionID: "sess-nope", Kind: "script", Title: "t", Content: "c"}); err == nil {
		t.Error("会话不存在应报错")
	}
}

func TestArtifactVersionChain(t *testing.T) {
	svc, events := newArtifactSvc(t)
	ctx := context.Background()

	id1, seq1, err := svc.Register(ctx, RegisterInput{
		SessionID: "sess-art", Kind: "report", Title: "诊断报告",
		Content: "# v1", MimeType: "text/markdown", Reason: "export", Creator: "tester",
	})
	if err != nil || seq1 != 1 {
		t.Fatalf("首版登记异常: %v seq=%d", err, seq1)
	}
	id2, seq2, err := svc.Register(ctx, RegisterInput{
		SessionID: "sess-art", Kind: "report", Title: "诊断报告",
		Content: "# v2 修复版", MimeType: "text/markdown", Reason: "export", Creator: "tester",
	})
	if err != nil {
		t.Fatalf("二版登记失败: %v", err)
	}
	if id1 != id2 || seq2 != 2 {
		t.Fatalf("同 (session,kind,title) 应同产物追加版本: %s/%s seq=%d", id1, id2, seq2)
	}
	// 不同 title = 新产物
	if _, seq3, _ := svc.Register(ctx, RegisterInput{
		SessionID: "sess-art", Kind: "report", Title: "另一份", Content: "x",
	}); seq3 != 1 {
		t.Errorf("不同 title 应新产物 seq=1")
	}

	// 聚合视图：两产物、诊断报告两版本最新在前
	views, err := svc.List(ctx, "sess-art")
	if err != nil || len(views) != 2 {
		t.Fatalf("聚合视图异常: %v %+v", err, views)
	}
	var report *ArtifactView
	for i := range views {
		if views[i].Title == "诊断报告" {
			report = &views[i]
		}
	}
	if report == nil || len(report.Versions) != 2 || report.Versions[0].Seq != 2 || report.Versions[1].Seq != 1 {
		t.Fatalf("版本序异常: %+v", report)
	}

	// 版本取回：最新/指定/缺失
	latest, err := svc.OpenVersion(ctx, id1, 0)
	if err != nil || latest.Content != "# v2 修复版" || latest.Seq != 2 {
		t.Fatalf("最新版本取回异常: %+v", latest)
	}
	v1, err := svc.OpenVersion(ctx, id1, 1)
	if err != nil || v1.Content != "# v1" {
		t.Fatalf("指定版本取回异常: %+v", v1)
	}
	if _, err := svc.OpenVersion(ctx, id1, 9); err == nil {
		t.Error("缺失版本应 404")
	}
	if _, err := svc.OpenVersion(ctx, "deadbeef", 0); err == nil {
		t.Error("未知产物应 404")
	}

	// 发布缝：三次登记三条事件，payload 带 artifact_id/seq（不同 title 的新产物也发布）
	if len(*events) != 3 {
		t.Fatalf("发布缝应三条事件: %d", len(*events))
	}
	if (*events)[0]["seq"] != 1 || (*events)[1]["seq"] != 2 || (*events)[1]["artifact_id"] != id1 {
		t.Errorf("事件 payload 异常: %+v", *events)
	}
}

// ── 批次八十七：模型策略门 + 用户 token 预算 ──

func TestCheckRolePolicy(t *testing.T) {
	// 空允许集=不限
	if err := settings.CheckRolePolicy("fast", "任意档案", nil); err != nil {
		t.Errorf("空集应不限: %v", err)
	}
	// 空分配=不限（角色回落缺省链是合法态）
	if err := settings.CheckRolePolicy("fast", "", []string{"p1"}); err != nil {
		t.Errorf("空分配应不限: %v", err)
	}
	if err := settings.CheckRolePolicy("fast", "p1", []string{"p1", "p2"}); err != nil {
		t.Errorf("集内分配应放行: %v", err)
	}
	if err := settings.CheckRolePolicy("deep", "p9", []string{"p1", "p2"}); err == nil {
		t.Error("集外分配应 400")
	}
}

func TestModelPolicyRoundtripAndGate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	svc := settings.NewSettingsSvc(db, &conf.Config{}, nil) // resolveLLMProfiles 读文件基座（零值即无覆盖）
	ctx := context.Background()

	// 无存档=全不限
	set, err := svc.GetModelPolicies(ctx)
	if err != nil || (set.Fast != nil || set.Deep != nil || set.Judge != nil) {
		t.Fatalf("无存档应零值: %+v %v", set, err)
	}
	// 幽灵档案拒绝
	if _, err := svc.UpdateModelPolicies(ctx, settings.ModelPolicySet{Fast: []string{"ghost"}}, "tester", ""); err == nil {
		t.Error("幽灵档案应 400")
	}
	// 存档案（llm.profiles 最小存档）+ 策略回环
	if err := repo.PutSetting(ctx, db, "llm.profiles", `{"version":1,"profiles":[{"name":"cheap","base_url":"http://x","model":"m"}],"roles":{"fast":"cheap"}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateModelPolicies(ctx, settings.ModelPolicySet{Judge: []string{"cheap"}}, "tester", ""); err != nil {
		t.Fatalf("策略保存失败: %v", err)
	}
	got, _ := svc.GetModelPolicies(ctx)
	if len(got.Judge) != 1 || got.Judge[0] != "cheap" {
		t.Fatalf("策略回读异常: %+v", got)
	}
	// 换装门：judge→cheap 放行、judge→其他（存档无该档案，先撞存在性检查）
	// 直接验证 settings.CheckRolePolicy 与策略联动的语义面（UpdateLLM 全链需 LLM 装配，门逻辑已单测钉死）
	if err := settings.CheckRolePolicy("judge", "cheap", got.For("judge")); err != nil {
		t.Errorf("集内应放行: %v", err)
	}
}

func TestUserTokenBudget(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.QuotaUsage{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Session{SessionID: "s1", Creator: "alice", Status: "succeeded",
		PromptTokens: 600, CompletionTokens: 500}).Error; err != nil {
		t.Fatal(err)
	}
	used, err := repo.SumSessionTokensByCreatorSince(context.Background(), db, "alice", identity.QuotaDayStart())
	if err != nil || used != 1100 {
		t.Fatalf("汇总异常: used=%d err=%v", used, err)
	}
	// 预算 1000 → 429；预算 2000 → 放行；他人不受影响
	svc := identity.NewUserSvc(db, time.Hour).SetUserTokenBudget(1000)
	viewer := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	if err := svc.CheckQuestionQuota(context.Background(), viewer); err == nil {
		t.Error("超预算应 429")
	}
	svc2 := identity.NewUserSvc(db, time.Hour).SetUserTokenBudget(2000)
	if err := svc2.CheckQuestionQuota(context.Background(), viewer); err != nil {
		t.Errorf("预算内应放行: %v", err)
	}
	bob := identity.Viewer{Identity: "bob", Role: bianqueauth.RoleUser}
	if err := svc.CheckQuestionQuota(context.Background(), bob); err != nil {
		t.Errorf("他人应不受影响: %v", err)
	}
}
