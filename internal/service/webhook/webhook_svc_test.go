// 通用 webhook 事件源单测（批次八十四）：签名/token 鉴权、限频窗口、过滤匹配、
// 模板渲染、Ingest 全链（内存 SQLite + 直构 SessionSvc）。
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	content "git.enjoye.top/enjoydream/bianque/internal/service/content"
	servicetest "git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/goagent-kernel/eventbus"
	"github.com/yi-nology/gopkg/eventsrc"

	llm "git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newWhSvc(t *testing.T) (*WebhookSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.WebhookSource{}, &model.WebhookEvent{}, &model.Session{}, &model.SessionInput{}, &model.MemoryAtom{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// scheduler+bus 最小装配（Create 尾部 PublishUserInput 留痕依赖；alert_svc_test 先例）。
	sessions := session.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
	// 假时钟注入：限频窗口按测试时钟判定（上游 Service 的窗口表无 Delete 面，
	// 用例用「推进 1 分钟以上」代替旧实现的 svc.rl.Delete 清窗）。
	svc := newWebhookSvc(db, sessions, eventsrc.WithClock(func() time.Time { return whTestNow }))
	svc.SetTeams(identity.NewTeamSvc(db))
	return svc, db
}

// whTestNow 包级测试时钟（用例通过 advanceWhClock 推进）。
var whTestNow = time.Now()

// advanceWhClock 推进测试时钟（跨过 1min 限频窗口）。
func advanceWhClock(d time.Duration) { whTestNow = whTestNow.Add(d) }

func mustSource(t *testing.T, svc *WebhookSvc, in WebhookSourceInput) *model.WebhookSource {
	t.Helper()
	row, err := svc.Create(context.Background(), in, adminViewerOf())
	if err != nil {
		t.Fatalf("建源失败: %v", err)
	}
	return row
}

func TestWebhookCRUDAndValidation(t *testing.T) {
	svc, _ := newWhSvc(t)
	ctx := context.Background()

	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "Bad_Name", Entry: "incident"}, adminViewerOf()); err == nil {
		t.Error("非法 slug 应 400")
	}
	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "ok-src", Entry: "nope"}, adminViewerOf()); err == nil {
		t.Error("非法 entry 应 400")
	}
	if _, err := svc.Create(ctx, WebhookSourceInput{
		Name: "ok-src", Entry: "incident",
		Filters: `[{"path":"a","op":"wat"}]`,
	}, adminViewerOf()); err == nil {
		t.Error("非法过滤 op 应 400")
	}
	if _, err := svc.Create(ctx, WebhookSourceInput{
		Name: "ok-src", Entry: "incident",
		Filters: `[{"path":"a","op":"regex","value":"(["}]`,
	}, adminViewerOf()); err == nil {
		t.Error("坏 regex 应 400")
	}
	row := mustSource(t, svc, WebhookSourceInput{Name: "ok-src", Entry: "incident", Host: "localhost"})
	if row.Secret == "" || len(row.Secret) != 32 {
		t.Errorf("密钥未生成: %q", row.Secret)
	}
	if !row.Enabled {
		t.Error("创建缺省启用")
	}
	// 重名冲突
	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "ok-src", Entry: "query"}, adminViewerOf()); err == nil {
		t.Error("重名应 409")
	}
	// 更新改档 + 密钥重置后旧密钥串失效
	upd := WebhookSourceInput{Name: "ok-src", Entry: "query", RatePerMin: 3, Enabled: whBool(false)}
	if _, err := svc.Update(ctx, "ok-src", upd, adminViewerOf()); err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	got, _ := repo.GetWebhookSource(ctx, svc.db, "ok-src")
	if got.Entry != "query" || got.RatePerMin != 3 || got.Enabled {
		t.Errorf("更新未落: %+v", got)
	}
	newSecret, err := svc.ResetSecret(ctx, "ok-src", adminViewerOf())
	if err != nil || newSecret == row.Secret {
		t.Errorf("密钥重置异常: %v", err)
	}
	// 删除
	if ok, _ := svc.Delete(ctx, "ok-src", adminViewerOf()); !ok {
		t.Error("删除应命中")
	}
}

func TestWebhookFilterAndTemplate(t *testing.T) {
	payload := map[string]any{
		"level": "critical", "count": float64(3),
		"labels": map[string]any{"job": "apiserver", "ns": "prod"},
		"items":  []any{"a", "b"},
	}
	// 过滤：AND 组合 + 数组下标 + exists
	fs := `[{"path":"level","op":"eq","value":"critical"},{"path":"labels.job","op":"contains","value":"api"},{"path":"items.0","op":"eq","value":"a"},{"path":"missing","op":"exists","value":"false"}]`
	if ok, _ := matchFilters(fs, payload); !ok {
		t.Error("应全命中")
	}
	if ok, op := matchFilters(`[{"path":"level","op":"eq","value":"warn"}]`, payload); ok || op != "eq" {
		t.Errorf("eq 不命中应返回 false+op: %v %s", ok, op)
	}
	if ok, _ := matchFilters(`[{"path":"level","op":"ne","value":"critical"}]`, payload); ok {
		t.Error("ne 不应命中")
	}
	// 模板：占位/未知路径/_raw/_source
	out := renderTemplate("告警 {{labels.ns}}/{{labels.job}} 级别 {{level}} 缺失[{{nope}}] 全文 {{_raw}} 源 {{_source}}", "ops-hook", payload)
	for _, want := range []string{"prod/apiserver", "级别 critical", "缺失[]", `"count":3`, "源 ops-hook"} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染缺 %q: %s", want, out)
		}
	}
	// 空模板缺省形态
	def := renderTemplate("", "s", payload)
	if !strings.Contains(def, "webhook 源: s") || !strings.Contains(def, `"level":"critical"`) {
		t.Errorf("缺省渲染异常: %s", def)
	}
	// 超长截断
	big := renderTemplate(strings.Repeat("x", 20000), "s", payload)
	if !strings.Contains(big, "超限截断") {
		t.Error("渲染超限未截断")
	}
}

func TestWebhookIngestPipeline(t *testing.T) {
	svc, _ := newWhSvc(t)
	ctx := context.Background()

	// 更新是整对象语义（name/secret 不可变）：filters/template 随全量提交覆写，不带的字段清空。
	const filtersJSON = `[{"path":"level","op":"eq","value":"critical"}]`
	const tmplText = "生产告警：{{labels.job}} 级别 {{level}}"
	mustSource(t, svc, WebhookSourceInput{
		Name: "ops", Entry: "incident", Host: "localhost", RatePerMin: 2,
		Filters: filtersJSON, Template: tmplText,
	})
	secret := whSourceSecret(t, svc, "ops")

	// 负路径：未知源 404 / 坏 token 401
	if _, err := svc.Ingest(ctx, "nope", "", "", "", nil2Bytes(`{}`)); err == nil {
		t.Error("未知源应 404")
	}
	if _, err := svc.Ingest(ctx, "ops", "Bearer wrong", "", "", nil2Bytes(`{}`)); err == nil {
		t.Error("坏 token 应 401")
	}
	// 停用 403（整对象更新：filters/template 全量带上防被清）
	fullUpd := WebhookSourceInput{
		Name: "ops", Entry: "incident", Host: "localhost", RatePerMin: 2,
		Filters: filtersJSON, Template: tmplText,
	}
	disabled := fullUpd
	disabled.Enabled = whBool(false)
	if _, err := svc.Update(ctx, "ops", disabled, adminViewerOf()); err != nil {
		t.Fatalf("停用更新失败: %v", err)
	}
	body := []byte(`{"level":"critical","labels":{"job":"apiserver"}}`)
	if _, err := svc.Ingest(ctx, "ops", "Bearer "+secret, "", "", body); err == nil {
		t.Error("停用应 403")
	}
	enabled := fullUpd
	enabled.Enabled = whBool(true)
	if _, err := svc.Update(ctx, "ops", enabled, adminViewerOf()); err != nil {
		t.Fatalf("启用更新失败: %v", err)
	}

	// 正路径 ×2 → 第 3 次 429；过滤不命中 → filtered
	advanceWhClock(time.Minute + time.Second) // 清窗
	for i := 0; i < 2; i++ {
		res, err := svc.Ingest(ctx, "ops", "Bearer "+secret, "", "", body)
		if err != nil || !res.Accepted {
			t.Fatalf("第 %d 次触发失败: %v %+v", i+1, err, res)
		}
	}
	if _, err := svc.Ingest(ctx, "ops", "Bearer "+secret, "", "", body); err == nil {
		t.Error("超限应 429")
	}
	advanceWhClock(time.Minute + time.Second) // 清窗：filtered 判定在限频之后，防串扰
	res, err := svc.Ingest(ctx, "ops", "Bearer "+secret, "", "", []byte(`{"level":"warn"}`))
	if err != nil {
		t.Fatalf("filtered 不应报错: %v", err)
	}
	if res.Accepted || res.Reason == "" {
		t.Errorf("filtered 形态异常: %+v", res)
	}

	// 留痕：accepted 与各 rejected 原因均在案
	evs, _ := svc.ListEvents(ctx, "ops", 50)
	seen := map[string]bool{}
	for _, e := range evs {
		seen[e.Status+"/"+e.Reason] = true
	}
	for _, want := range []string{"accepted/", "rejected/rate_limited", "rejected/bad_token", "rejected/disabled", "rejected/filtered"} {
		if !seen[want] {
			t.Errorf("留痕缺 %s: %v", want, seen)
		}
	}
	// 建出的会话是机器身份 + 模板已渲染
	var sess model.Session
	if err := svc.db.Where("creator = ?", model.CreatorWebhook+"ops").Order("id DESC").First(&sess).Error; err != nil {
		t.Fatalf("机器会话未建: %v", err)
	}
	if qtext := queuedInputText(t, svc.db, sess.SessionID); !strings.Contains(qtext, "apiserver") || !strings.Contains(qtext, "critical") {
		t.Errorf("模板未渲染进会话输入: %s", qtext)
	}
	if !model.IsMachineCreator(sess.Creator) {
		t.Error("creator 应为机器身份")
	}
}

func TestWebhookSignature(t *testing.T) {
	svc, _ := newWhSvc(t)
	ctx := context.Background()
	src := mustSource(t, svc, WebhookSourceInput{
		Name: "sig-src", Entry: "query", Host: "localhost", SignatureRequired: whBool(true),
	})
	body := []byte(`{"q":"磁盘使用率"}`)
	mac := hmac.New(sha256.New, []byte(src.Secret))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if _, err := svc.Ingest(ctx, "sig-src", "Bearer "+src.Secret, "", sig, body); err != nil {
		t.Fatalf("正签名应通过（签名模式下裸 token 不收）: %v", err)
	}
	if _, err := svc.Ingest(ctx, "sig-src", "", "", "sha256=deadbeef", body); err == nil {
		t.Error("坏签名应 401")
	}
	if _, err := svc.Ingest(ctx, "sig-src", "Bearer "+src.Secret, "", "", body); err == nil {
		t.Error("签名模式下裸 token 应 401")
	}
}

// 测试助手（避免测试内直接依赖 gorm 细节）。
func nil2Bytes(s string) []byte { return []byte(s) }

// whSourceSecret 取源当前密钥（更新/重置后重读）。
func whSourceSecret(t *testing.T, svc *WebhookSvc, name string) string {
	t.Helper()
	row, err := repo.GetWebhookSource(context.Background(), svc.db, name)
	if err != nil || row == nil {
		t.Fatalf("取源失败: %v", err)
	}
	return row.Secret
}

func whBool(v bool) *bool { return &v }

// 批次九十一：sink=memory 事件→事实卡候选（不建会话；无锚点拒收；重复事件幂等）。
func TestWebhookSinkMemory(t *testing.T) {
	svc, db := newWhSvc(t)
	svc.SetMemory(NewMemorySvc(db, nil))
	ctx := context.Background()
	row := mustSource(t, svc, WebhookSourceInput{
		Name: "mem-src", Entry: "query", Host: "web-7", Sink: webhookSinkMemory,
		Template: "发布事件：{{version}}",
	})
	res, err := svc.Ingest(ctx, row.Name, row.Secret, "", "", []byte(`{"version":"v2.3.1"}`))
	if err != nil || !res.Accepted || res.SessionID != "" {
		t.Fatalf("sink=memory 应受理且不建会话: %+v err=%v", res, err)
	}
	var atoms []model.MemoryAtom
	db.Where("created_by=?", "event").Find(&atoms)
	if len(atoms) != 1 || atoms[0].Status != model.MemoryAtomNeedsReview ||
		atoms[0].Subject != "web-7" || !strings.Contains(atoms[0].Assertion, "v2.3.1") {
		t.Fatalf("事实卡候选形态错: %+v", atoms)
	}
	// 重复事件：签名幂等不重复留痕
	if _, err := svc.Ingest(ctx, row.Name, row.Secret, "", "", []byte(`{"version":"v2.3.1"}`)); err != nil {
		t.Fatal(err)
	}
	db.Where("created_by=?", "event").Find(&atoms)
	if len(atoms) != 1 {
		t.Fatalf("重复事件应幂等，得 %d 张", len(atoms))
	}
	// 无锚点源：拒收 + no_anchor 留痕
	bad := mustSource(t, svc, WebhookSourceInput{Name: "mem-bad", Entry: "query", Sink: "memory"})
	if _, err := svc.Ingest(ctx, bad.Name, bad.Secret, "", "", []byte(`{}`)); err == nil {
		t.Fatal("无锚点应拒收")
	}
	var evt model.WebhookEvent
	db.Where("source=? AND status=?", "mem-bad", "rejected").Order("id desc").First(&evt)
	if evt.Reason != whRejNoAnchor {
		t.Fatalf("留痕原因应为 no_anchor: %q", evt.Reason)
	}
	// 非法 sink 建源被拒
	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "mem-bad2", Entry: "query", Sink: "redis"}, adminViewerOf()); err == nil {
		t.Fatal("非法 sink 应拒")
	}
}

// TestWebhookSourceTeamScope 团队作用域（批次一百一十二入口收官）：成员建管本队源/
// 全局仅 admin/读过滤/事件产出会话随源落团（Ingest stamp）。
func TestWebhookSourceTeamScope(t *testing.T) {
	svc, db := newWhSvc(t)
	ctx := context.Background()
	if err := db.AutoMigrate(&model.Team{}, &model.TeamMember{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	admin := identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	alice := identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	teams := identity.NewTeamSvc(db)
	if _, err := teams.Create(ctx, "sre", "SRE", "boss"); err != nil {
		t.Fatal(err)
	}
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := teams.AddMember(ctx, "sre", "alice", model.TeamRoleMember); err != nil {
		t.Fatal(err)
	}
	// 成员建全局：拒；挂他队：拒
	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "g-src", Entry: "query"}, alice); err == nil {
		t.Fatal("成员建全局源应拒")
	}
	if _, err := svc.Create(ctx, WebhookSourceInput{Name: "x-src", Entry: "query", TeamID: "dev"}, alice); err == nil {
		t.Fatal("成员挂他队应拒")
	}
	// 成员建本队：过；admin 建全局对照
	teamSrc, err := svc.Create(ctx, WebhookSourceInput{Name: "sre-src", Entry: "query", TeamID: "sre"}, alice)
	if err != nil {
		t.Fatalf("成员建本队源: %v", err)
	}
	glbSrc, err := svc.Create(ctx, WebhookSourceInput{Name: "glb-src", Entry: "query"}, admin)
	if err != nil {
		t.Fatalf("admin 建全局源: %v", err)
	}
	// 读过滤
	got, err := svc.ListSources(ctx, alice)
	if err != nil || len(got) != 2 {
		t.Fatalf("成员应见全局+本队两源: %+v %v", got, err)
	}
	// 写守卫：成员改/删/重置全局源 403
	upd := WebhookSourceInput{Name: "glb-src", Entry: "query"}
	if _, err := svc.Update(ctx, "glb-src", upd, alice); err == nil {
		t.Fatal("成员改全局源应拒")
	}
	if _, err := svc.ResetSecret(ctx, "glb-src", alice); err == nil {
		t.Fatal("成员重置全局源密钥应拒")
	}
	if ok, _ := svc.Delete(ctx, "glb-src", alice); ok {
		t.Fatal("成员删全局源应拒")
	}
	// 写守卫（**降级方向**，2026-10-23 安全评测补的缺口）：成员不得把本队源改成全局。
	// 缺陷形态：Update 先按**旧** team_id 判写权（成员在队内 ⇒ 通过），再拿可为空的新
	// team_id 走 EntryTeamClaimable——而该原语对「空」直接放行（其不变式「空=回全局仅
	// admin 达此分支，调用方保证」只写在注释里，调用方没保证）⇒ 成员把本队源降级成全局
	// ⇒ 读侧 TeamRowVisible("") 恒真 ⇒ 全体登录用户可读。修法：降级闸收进原语。
	if _, err := svc.Update(ctx, "sre-src", WebhookSourceInput{Name: "sre-src", Entry: "query"}, alice); err == nil {
		t.Fatal("成员把本队源降级为全局应拒")
	}
	// 降级被拒后作用域仍是本队（未被悄悄改成全局）
	if row, err := repo.GetWebhookSource(ctx, db, "sre-src"); err != nil || row.TeamID != "sre" {
		t.Fatalf("作用域应仍为本队: %+v %v", row, err)
	}
	// Ingest 产出会话随源落团（stamp）：本队源走通鉴权与建会话，验会话行 team_id
	sess, err := svc.sessions.Create(ctx, "query", "事件探针", "localhost", "", "", "", "",
		model.CreatorWebhook+"seed", identity.Viewer{}) // 伪装基线：确认 SessionSvc 可用
	if err != nil {
		t.Fatalf("会话面不可用: %v", err)
	}
	_ = sess
	res, err := svc.Ingest(ctx, teamSrc.Name, teamSrc.Secret, "", "", []byte(`{"k":"v"}`))
	if err != nil || !res.Accepted {
		t.Fatalf("本队源 Ingest: %+v %v", res, err)
	}
	row, err := repo.GetSession(ctx, db, res.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if row.TeamID != "sre" {
		t.Fatalf("事件产出会话应落团队 sre: %q", row.TeamID)
	}
	// 全局源产出不挂团
	res2, err := svc.Ingest(ctx, glbSrc.Name, glbSrc.Secret, "", "", []byte(`{"k":"v"}`))
	if err != nil || !res2.Accepted {
		t.Fatalf("全局源 Ingest: %+v %v", res2, err)
	}
	row2, _ := repo.GetSession(ctx, db, res2.SessionID)
	if row2.TeamID != "" {
		t.Fatalf("全局源产出会话不挂团: %q", row2.TeamID)
	}
}

func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}

func queuedInputText(t *testing.T, db *gorm.DB, sessionID string) string {
	t.Helper()
	rows, err := repo.ListAdmittedInputs(context.Background(), db, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, r.Content)
	}
	return strings.Join(parts, "\n")
}

func NewMemorySvc(db *gorm.DB, router *llm.ModelRouter) *content.MemorySvc {
	return content.NewMemorySvc(db, router)
}
