package session

import (
	"context"
	"strings"
	"testing"
	"time"

	repo "git.enjoye.top/enjoydream/bianque/internal/repo"

	mw "github.com/oekit/middleware/contrib"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func newIsoSvcOn(t *testing.T, db *gorm.DB, isolation bool, quota func(identity.Viewer) error) *SessionSvc {
	t.Helper()
	s := NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	s.SetIsolation(isolation)
	if quota != nil {
		s.SetQuotaGate(quota)
	}
	return s
}

func newIsoSvc(t *testing.T, isolation bool, quota func(identity.Viewer) error) *SessionSvc {
	return newIsoSvcOn(t, servicetest.OpenIsoDB(t), isolation, quota)
}

var (
	vAlice = identity.Viewer{Identity: "alice", Role: bianqueauth.RoleUser, IP: "1.1.1.1"}
	vBob   = identity.Viewer{Identity: "bob", Role: bianqueauth.RoleUser, IP: "1.1.1.2"}
	vAdmin = identity.Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}
	vAnon  = identity.Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "2.2.2.2"}
)

// T7：归属可见判定——属主真/他人假/admin 恒真/分享豁免/系统会话仅 admin/关=全真。
func TestCanView(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	ctx := context.Background()
	sess, err := svc.Create(ctx, "incident", "内存告警排查", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	sysSess, err := svc.Create(ctx, "incident", "告警", "h1", "", "", "", "", model.CreatorAlerts+"webhook", identity.Viewer{})
	if err != nil {
		t.Fatalf("建系统会话: %v", err)
	}

	if ok, _ := svc.CanView(ctx, sess.SessionID, vAlice); !ok {
		t.Fatal("属主应可见")
	}
	if ok, _ := svc.CanView(ctx, sess.SessionID, vBob); ok {
		t.Fatal("他人不可见")
	}
	if ok, _ := svc.CanView(ctx, sess.SessionID, vAdmin); !ok {
		t.Fatal("admin 恒可见")
	}
	if ok, _ := svc.CanView(ctx, sysSess.SessionID, vBob); ok {
		t.Fatal("系统会话对普通用户不可见")
	}

	// 分享豁免：建活跃分享后 bob 可见；撤销即失效。
	if _, err := svc.Share(ctx, sess.SessionID, "alice"); err != nil {
		t.Fatalf("建分享: %v", err)
	}
	if ok, _ := svc.CanView(ctx, sess.SessionID, vBob); !ok {
		t.Fatal("分享后他人应可见")
	}
	if err := svc.RevokeShare(ctx, sess.SessionID); err != nil {
		t.Fatalf("撤销: %v", err)
	}
	if ok, _ := svc.CanView(ctx, sess.SessionID, vBob); ok {
		t.Fatal("撤销后他人不可见")
	}

	// isolation 关=旧行为全可见（同一库换服务实例验证，避免新空库假阴）。
	off := newIsoSvcOn(t, svc.db, false, nil)
	if ok, _ := off.CanView(ctx, sysSess.SessionID, vBob); !ok {
		t.Fatal("isolation off 应全可见")
	}
}

// T7：列表过滤——普通身份只见本人；admin/关=全量（含系统会话）。
func TestListSummariesFilter(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	ctx := context.Background()
	for _, c := range []string{"alice", "bob", model.CreatorAutomation + "7"} {
		if _, err := svc.Create(ctx, "incident", "输入"+c, "h1", "", "", "", "", c, identity.Viewer{}); err != nil {
			t.Fatalf("建会话: %v", err)
		}
	}
	aliceList, err := svc.ListSummaries(ctx, 20, vAlice)
	if err != nil {
		t.Fatalf("列表: %v", err)
	}
	if len(aliceList) != 1 {
		t.Fatalf("alice 应只见 1 条, got %d", len(aliceList))
	}
	adminList, err := svc.ListSummaries(ctx, 20, vAdmin)
	if err != nil {
		t.Fatalf("admin 列表: %v", err)
	}
	if len(adminList) != 3 {
		t.Fatalf("admin 应见全量 3 条, got %d", len(adminList))
	}
}

// T7：配额闸门——Create 与 InjectInput 都过闸；拒绝为 429 业务错误。
func TestQuotaGateOnCreateAndInject(t *testing.T) {
	calls := 0
	denied := false
	gate := func(v identity.Viewer) error {
		calls++
		if denied {
			return ekiterrors.NewBizErrorWithStatus(429, 429, "触顶")
		}
		return nil
	}
	svc := newIsoSvc(t, true, gate)
	ctx := context.Background()

	sess, err := svc.Create(ctx, "incident", "排查磁盘", "h1", "", "", "", "", "anon:c1", vAnon)
	if err != nil {
		t.Fatalf("创建: %v", err)
	}
	if calls != 1 {
		t.Fatalf("Create 应过闸一次, got %d", calls)
	}
	if _, _, err := svc.InjectInput(ctx, sess.SessionID, "再看看内存", false, vAnon); err != nil {
		t.Fatalf("注入: %v", err)
	}
	if calls != 2 {
		t.Fatalf("InjectInput 应过闸, got %d", calls)
	}

	denied = true
	if _, err := svc.Create(ctx, "incident", "再建一个", "h1", "", "", "", "", "anon:c1", vAnon); err == nil {
		t.Fatal("触顶应拒绝")
	} else if be, ok := err.(*ekiterrors.BizError); !ok || be.HTTPCode != 429 {
		t.Fatalf("应 429, got %v", err)
	}

	// 机器路径（零值 Viewer）不过闸：role 空直接放行。
	denied = false
	calls = 0
	if _, err := svc.Create(ctx, "incident", "告警输入", "h1", "", "", "", "", model.CreatorAlerts+"webhook", identity.Viewer{}); err != nil || calls != 0 {
		t.Fatalf("机器路径不应过闸: calls=%d err=%v", calls, err)
	}
}

// T7：匿名创建强制快档（thinking=off），登录用户保持 auto（空）。
func TestAnonForcedFastThinking(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	svc.SetAnonForceFast(true)
	ctx := context.Background()
	anonSess, err := svc.Create(ctx, "incident", "帮我看下", "h1", "", "", "", "", "anon:c1", vAnon)
	if err != nil {
		t.Fatalf("匿名创建: %v", err)
	}
	if anonSess.Thinking != "off" {
		t.Fatalf("匿名会话应强制 off, got %q", anonSess.Thinking)
	}
	userSess, err := svc.Create(ctx, "incident", "帮我看下", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("用户创建: %v", err)
	}
	if userSess.Thinking != "" {
		t.Fatalf("登录用户档位应空(auto), got %q", userSess.Thinking)
	}
}

// T-share-jwt（2026-09-22 安全批补口）：resolve 签发的只读分享 JWT 必须可解析为
// anonymous + share_session claim——auth.enabled 下匿名持有者靠它过 Bearer 中间件
// 读取分享会话（撤销分享后 canView 豁免失效即自动断读）。
func TestResolveShareIssuesReadOnlyJWT(t *testing.T) {
	bianqueauth.New(bianqueauth.Config{Enabled: true, JWTSecret: "share-jwt-test-secret-0123456789", TokenTTL: time.Hour})
	s := newIsoSvc(t, true, nil)
	ctx := context.Background()
	sess := &model.Session{SessionID: "sess-share-jwt", CaseID: "0922-sharejwt", Status: model.SessionSucceeded, Creator: "admin"}
	if err := s.db.Create(sess).Error; err != nil {
		t.Fatalf("建会话: %v", err)
	}
	shareRow, err := s.Share(ctx, sess.SessionID, "admin")
	if err != nil {
		t.Fatalf("建分享: %v", err)
	}
	shareToken := shareRow.Token
	sid, shareJWT, err := s.ResolveShare(ctx, shareToken)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if sid != sess.SessionID || shareJWT == "" {
		t.Fatalf("resolve 应返回 sid+shareJWT: %q %q", sid, shareJWT)
	}
	claims, err := mw.JWTParse(shareJWT)
	if err != nil {
		t.Fatalf("share JWT 应可解析: %v", err)
	}
	if got := claims["role"]; got != "anonymous" {
		t.Fatalf("role 应为 anonymous, got %v", got)
	}
	if got := claims["share_session"]; got != sess.SessionID {
		t.Fatalf("share_session 应指向会话, got %v", got)
	}
	// 分享撤销 → resolve 404（token 与会话读豁免同步失效）
	if err := s.RevokeShare(ctx, sess.SessionID); err != nil {
		t.Fatalf("撤销: %v", err)
	}
	if _, _, err := s.ResolveShare(ctx, shareToken); err == nil {
		t.Fatal("撤销后 resolve 应 404")
	}
}

// ── 批次九十八：会话分叉 ──

func TestSessionFork(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.ChainResume{}); err != nil {
		t.Fatal(err)
	}
	svc := newIsoSvcOn(t, db, true, nil)
	ctx := context.Background()
	src, err := svc.Create(ctx, "incident", "原始探针", "web-1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	// 源读权限即可分叉：属主 alice 成功、他人 bob 403（CanView 闸）
	fk, err := svc.Fork(ctx, src.SessionID, "", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	if fk.ParentSessionID != src.SessionID || fk.Creator != "alice" || fk.Status != model.SessionCreated {
		t.Fatalf("fork 行形态错: %+v", fk)
	}
	if _, err := svc.Fork(ctx, src.SessionID, "", vBob); err == nil {
		t.Fatal("无读权者 fork 应 403")
	}
	if fk.Entry != src.Entry || fk.Host != src.Host {
		t.Fatalf("应继承 entry/host: %+v", fk)
	}
	// 承接上下文：原会话无 FinalReport 时队列承接原输入（输入单源：fork 承接走
	// bq_session_input，PendingInput 列已退役）
	if qtext := queuedInputText(t, db, fk.SessionID); qtext == "" {
		t.Fatal("fork 应承接上下文（队列首输入）")
	}
	// 匿名 fork 他人会话：403（CanView 闸）
	if _, err := svc.Fork(ctx, src.SessionID, "", vAnon); err == nil {
		t.Fatal("匿名 fork 他人会话应 403（isolation 收紧）")
	}
	// 锚点接管：源有 bq_chain_resume 行 → fork 后新会话同名锚点行
	if err := db.Create(&model.ChainResume{SessionID: src.SessionID, ChainSlug: "workflow/custom/x",
		InputSHA: "abc", Nodes: `[{"path":"1","ref":"specialists/io-analysis","report":"{}"}]`}).Error; err != nil {
		t.Fatal(err)
	}
	fk3, err := svc.Fork(ctx, src.SessionID, "换个方向查网络", vAlice)
	if err != nil {
		t.Fatal(err)
	}
	var cr model.ChainResume
	if err := db.Where("session_id = ?", fk3.SessionID).First(&cr).Error; err != nil {
		t.Fatalf("锚点未接管: %v", err)
	}
	if cr.ChainSlug != "workflow/custom/x" {
		t.Fatalf("锚点内容错: %+v", cr)
	}
	// 显式 input 覆写承接
	if qtext := queuedInputText(t, db, fk3.SessionID); qtext != "换个方向查网络" {
		t.Fatalf("显式 input 应覆写: %q", qtext)
	}
}

// T-share-bind（批次一百六十攻击面收敛）：分享 token 主体（ShareSession claim 非空）
// 只豁免 claim 绑定的那个会话——此前任意分享 token 可读任意有活跃分享的会话（跨会话
// 越权）。普通登录用户/匿名锚点维持「会话有活跃分享即可见」原语义不收紧。
func TestCanViewShareTokenBound(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	ctx := context.Background()
	s1, err := svc.Create(ctx, "incident", "会话一", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话一: %v", err)
	}
	s2, err := svc.Create(ctx, "incident", "会话二", "h1", "", "", "", "", "bob", vBob)
	if err != nil {
		t.Fatalf("建会话二: %v", err)
	}
	if _, err := svc.Share(ctx, s1.SessionID, "alice"); err != nil {
		t.Fatalf("分享一: %v", err)
	}
	if _, err := svc.Share(ctx, s2.SessionID, "bob"); err != nil {
		t.Fatalf("分享二: %v", err)
	}

	vShare1 := identity.Viewer{Identity: "share-reader", Role: bianqueauth.RoleAnonymous, ShareSession: s1.SessionID}
	if ok, _ := svc.CanView(ctx, s1.SessionID, vShare1); !ok {
		t.Fatal("分享 token 应可读其绑定的会话")
	}
	if ok, _ := svc.CanView(ctx, s2.SessionID, vShare1); ok {
		t.Fatal("分享 token 不得跨会话读取（即便目标会话也有活跃分享）")
	}
	if err := svc.RevokeShare(ctx, s1.SessionID); err != nil {
		t.Fatalf("撤销: %v", err)
	}
	if ok, _ := svc.CanView(ctx, s1.SessionID, vShare1); ok {
		t.Fatal("撤销后分享 token 不可读")
	}
	// 无 claim 的普通身份维持原语义：活跃分享即可见（TestCanView 覆盖 user 角色，
	// 此处补匿名锚点形态）。
	if ok, _ := svc.CanView(ctx, s2.SessionID, vAnon); !ok {
		t.Fatal("匿名锚点应维持活跃分享可见原语义")
	}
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
