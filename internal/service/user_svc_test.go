package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func openUserSvcDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1) // :memory: 随连接生灭（repo 侧同坑）
	if err := db.AutoMigrate(&model.User{}, &model.InviteCode{}, &model.QuotaUsage{}, &model.Session{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func newUserSvc(t *testing.T) (*UserSvc, *gorm.DB) {
	t.Helper()
	bianqueauth.New(bianqueauth.Config{Enabled: false, JWTSecret: "user-svc-test-secret-0123456789", TokenTTL: time.Hour})
	db := openUserSvcDB(t)
	return NewUserSvc(db, time.Hour).SetSeed("boss", "seedpass"), db
}

func httpStatus(t *testing.T, err error) int {
	t.Helper()
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("非业务错误: %v", err)
	}
	if be.HTTPCode != 0 {
		return be.HTTPCode
	}
	return be.BizCode
}

// T5：播种幂等 + 播种口令标记 + 登录成功/失败。
func TestSeedAndLogin(t *testing.T) {
	// 未配置播种（SetSeed 空）→ 随机口令（SeedPassword 取出），admin/admin 不再可用
	//（2026-09-22 安全批）；随机播种不是众所周知缺省值，无改密标记。
	bianqueauth.New(bianqueauth.Config{Enabled: false, JWTSecret: "user-svc-test-secret-0123456789", TokenTTL: time.Hour})
	db := openUserSvcDB(t)
	svc := NewUserSvc(db, time.Hour).SetSeed("", "")
	ctx := context.Background()

	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatalf("首播: %v", err)
	}
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatalf("重播应幂等: %v", err)
	}
	if n := countUsers(t, db); n != 1 {
		t.Fatalf("应恰 1 账户, got %d", n)
	}

	res, err := svc.Login(ctx, "admin", svc.SeedPassword(), "c1", "9.9.9.9")
	if err != nil {
		t.Fatalf("随机播种口令登录失败: %v", err)
	}
	if res.Role != "admin" || res.Token == "" || res.DefaultPassword {
		t.Fatalf("随机播种登录不应带改密标记: %+v", res)
	}
	// 旧缺省 admin/admin → 401（随机播种后不再是有效口令）。
	if _, err := svc.Login(ctx, "admin", "admin", "", "9.9.9.9"); err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("admin/admin 应 401（随机播种）, got %v", err)
	}

	// 错口令 → 401。
	if _, err := svc.Login(ctx, "admin", "wrong", "", "9.9.9.9"); err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("错口令应 401, got %v", err)
	}

	// 登录失败限频：同 用户名+IP 连续失败达阈值 → 429 锁定；其他键不受连带。
	for i := 0; i < loginFailMax; i++ {
		if _, err := svc.Login(ctx, "admin", "wrong", "", "7.7.7.7"); err == nil || httpStatus(t, err) != 401 {
			t.Fatalf("第 %d 次错口令应 401, got %v", i+1, err)
		}
	}
	if _, err := svc.Login(ctx, "admin", "wrong", "", "7.7.7.7"); err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("连续失败后应 429 锁定, got %v", err)
	}
	if _, err := svc.Login(ctx, "admin", svc.SeedPassword(), "", "8.8.8.8"); err != nil {
		t.Fatalf("其他 IP 不应被连带锁定: %v", err)
	}

	// 显式配置播种 → 无改密标记。
	svc2 := NewUserSvc(openUserSvcDB(t), time.Hour).SetSeed("boss", "seedpass")
	_ = svc2.SeedAdmin(ctx)
	if res2, err := svc2.Login(ctx, "boss", "seedpass", "", "9.9.9.9"); err != nil || res2.DefaultPassword {
		t.Fatalf("显式播种不应带改密标记: %+v err=%v", res2, err)
	}

	// 显式播种口令为 admin → 登录带改密标记（按生效值判定）。
	svc4 := NewUserSvc(openUserSvcDB(t), time.Hour).SetSeed("", "admin")
	_ = svc4.SeedAdmin(ctx)
	if res4, err := svc4.Login(ctx, "admin", "admin", "", "9.9.9.9"); err != nil || !res4.DefaultPassword {
		t.Fatalf("显式 admin 播种应带改密标记: %+v err=%v", res4, err)
	}
}

// T5：注册——邀请码核销/收编/重名/码失效回滚/IP 限频。
func TestRegisterFlow(t *testing.T) {
	svc, db := newUserSvc(t)
	ctx := context.Background()
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatalf("播种: %v", err)
	}
	inv, err := svc.CreateInvite(ctx, "boss")
	if err != nil {
		t.Fatalf("建码: %v", err)
	}

	// 匿名期会话（client_id=c9）。
	db.Create(&model.Session{SessionID: "s-anon", Creator: "anon:c9", Status: "succeeded"})

	res, err := svc.Register(ctx, "alice", "pass123", inv.Code, "c9", "1.2.3.4")
	if err != nil {
		t.Fatalf("注册失败: %v", err)
	}
	if res.Role != "user" || res.Token == "" {
		t.Fatalf("注册结果不符: %+v", res)
	}
	var sess model.Session
	db.Where("session_id = ?", "s-anon").First(&sess)
	if sess.Creator != "alice" {
		t.Fatalf("匿名会话应被收编为 alice, got %q", sess.Creator)
	}

	// 同码二用 → 拒绝且不留号；重名 → 冲突。
	if _, err := svc.Register(ctx, "bob", "pass123", inv.Code, "", "1.2.3.5"); err == nil {
		t.Fatal("已用码应拒绝")
	}
	var bn int64
	db.Model(&model.User{}).Where("username = ?", "bob").Count(&bn)
	if bn != 0 {
		t.Fatal("码失效注册应回滚建号")
	}
	if _, err := svc.Register(ctx, "alice", "pass123", mustInvite(t, svc, ctx), "", "1.2.3.6"); err == nil || httpStatus(t, err) != 409 {
		t.Fatalf("重名应 409, got %v", err)
	}

	// 无码 → 400。
	if _, err := svc.Register(ctx, "carol", "pass123", "", "", "1.2.3.7"); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("无码应 400, got %v", err)
	}

	// IP 限频：SetQuotas(0,0,0,2) 后第 3 次注册尝试 → 429。
	svc3 := NewUserSvc(db, time.Hour).SetSeed("boss", "seedpass").SetQuotas(0, 0, 0, 2)
	code1 := mustInvite(t, svc3, ctx)
	code2 := mustInvite(t, svc3, ctx)
	if _, err := svc3.Register(ctx, "dave", "pass123", code1, "", "9.9.9.9"); err != nil {
		t.Fatalf("限频内注册不应失败: %v", err)
	}
	_, _ = svc3.Register(ctx, "edgar", "pass123", "bogus-code", "", "9.9.9.9") // 消耗第 2 次尝试
	if _, err := svc3.Register(ctx, "frank", "pass123", code2, "", "9.9.9.9"); err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("超限注册应 429, got %v", err)
	}
}

// T5：配额——匿名双键（身份层+IP 层）、admin 豁免、user 配额开关。
func TestQuestionQuota(t *testing.T) {
	svc, _ := newUserSvc(t)
	svc.SetQuotas(2, 3, 0, 5)
	ctx := context.Background()
	v := Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "5.6.7.8"}

	for i := 0; i < 2; i++ {
		if err := svc.CheckQuestionQuota(ctx, v); err != nil {
			t.Fatalf("第 %d 问不应限: %v", i+1, err)
		}
	}
	err := svc.CheckQuestionQuota(ctx, v)
	if err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("第 3 问应 429, got %v", err)
	}
	// 身份层触顶但 IP 层独立计数：换身份同 IP 还剩 1 问。
	v2 := Viewer{Identity: "anon:c2", Role: bianqueauth.RoleAnonymous, IP: "5.6.7.8"}
	if err := svc.CheckQuestionQuota(ctx, v2); err != nil {
		t.Fatalf("换身份不应受身份层影响: %v", err)
	}
	if err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "anon:c3", Role: bianqueauth.RoleAnonymous, IP: "5.6.7.8"}); err == nil {
		t.Fatal("IP 层触顶应拒绝")
	}

	// admin 恒过；user 配额关=不限。
	if err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "boss", Role: bianqueauth.RoleAdmin}); err != nil {
		t.Fatalf("admin 应豁免: %v", err)
	}
	svc2 := NewUserSvc(openUserSvcDB(t), time.Hour).SetQuotas(0, 0, 2, 5)
	uv := Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	if err := svc2.CheckQuestionQuota(ctx, uv); err != nil {
		t.Fatalf("user 第 1 问: %v", err)
	}
	if err := svc2.CheckQuestionQuota(ctx, uv); err != nil {
		t.Fatalf("user 第 2 问: %v", err)
	}
	if err := svc2.CheckQuestionQuota(ctx, uv); err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("user 第 3 问应 429, got %v", err)
	}

	// Remaining：匿名额度可视。
	info, err := svc.Me(ctx, Viewer{Identity: "anon:fresh", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"})
	if err != nil || info.Remaining != 2 {
		t.Fatalf("剩余额度应 2: %+v err=%v", info, err)
	}
}

// T5：改密——旧口令错 401、成功后新口令可登录。
func TestChangePassword(t *testing.T) {
	svc, _ := newUserSvc(t)
	ctx := context.Background()
	_ = svc.SeedAdmin(ctx)

	if err := svc.ChangePassword(ctx, "boss", "wrong", "newpass1"); err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("旧口令错应 401, got %v", err)
	}
	if err := svc.ChangePassword(ctx, "boss", "seedpass", "newpass1"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	if _, err := svc.Login(ctx, "boss", "newpass1", "", "9.9.9.9"); err != nil {
		t.Fatalf("新口令应可登录: %v", err)
	}
}

// ── 测试助手 ──

func countUsers(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	db.Model(&model.User{}).Count(&n)
	return n
}

func mustInvite(t *testing.T, svc *UserSvc, ctx context.Context) string {
	t.Helper()
	inv, err := svc.CreateInvite(ctx, "boss")
	if err != nil {
		t.Fatalf("建码: %v", err)
	}
	return inv.Code
}

// ── 批次九十二：LoginOidc 三级账号解析 ──

// createLocalUser 直建本地口令账号（绕开邀请码注册闸门——闸门语义有自己的用例覆盖）。
func createLocalUser(ctx context.Context, db *gorm.DB, username string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte("pass-123456"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return repo.CreateUser(ctx, db, &model.User{Username: username, PwdHash: string(hash),
		Role: bianqueauth.RoleUser, CreatedAt: time.Now()})
}

func TestLoginOidcLifecycle(t *testing.T) {
	svc, db := newUserSvc(t)
	ctx := context.Background()
	// ③ 首登建号：role=user、OidcSub 绑定、无本地口令语义
	r1, err := svc.LoginOidc(ctx, "sub-1", "sso-user", "cid-1")
	if err != nil || r1.Token == "" || r1.Role != "user" {
		t.Fatalf("首登应建号签发: %+v err=%v", r1, err)
	}
	// ① 复登幂等：同 sub 命中绑定，不建新行
	r2, err := svc.LoginOidc(ctx, "sub-1", "sso-user", "cid-1")
	if err != nil || r2.Username != "sso-user" {
		t.Fatalf("复登应幂等: %+v err=%v", r2, err)
	}
	var cnt int64
	db.Model(&model.User{}).Where("username=?", "sso-user").Count(&cnt)
	if cnt != 1 {
		t.Fatalf("同 sub 应单行，得 %d", cnt)
	}
	// ② autoLink：同名本地账号绑定 sub（存量账号零迁移上 SSO）
	if err := createLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	r3, err := svc.LoginOidc(ctx, "sub-2", "alice", "cid-2")
	if err != nil || r3.Username != "alice" {
		t.Fatalf("autoLink 应绑定同名账号: %+v err=%v", r3, err)
	}
	var alice model.User
	db.Where("username=?", "alice").First(&alice)
	if alice.OidcSub == nil || *alice.OidcSub != "sub-2" {
		t.Fatalf("sub 未绑定: %+v", alice.OidcSub)
	}
	// 已绑他 sub 的同名账号：再以新 sub 登录 → 拒（防身份劫持）
	if _, err := svc.LoginOidc(ctx, "sub-3", "alice", ""); err == nil {
		t.Fatal("同名已绑他 sub 应拒")
	}
	// autoLink 关：同名冲突即拒
	db2 := openUserSvcDB(t)
	svc2 := NewUserSvc(db2, time.Hour).SetSeed("boss", "seedpass").SetOidc(false)
	if err := createLocalUser(ctx, db2, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.LoginOidc(ctx, "sub-9", "bob", ""); err == nil {
		t.Fatal("autoLink 关同名应拒")
	}
	// sub/username 缺失拒
	if _, err := svc.LoginOidc(ctx, "", "x", ""); err == nil {
		t.Fatal("缺 sub 应拒")
	}
}

// T-reg-disabled（批次一百六十二攻击面收敛）：部署级注册关闭闸——先于一切校验，
// 带邀请码也不放行；缺省 false=现行注册面（TestRegisterFlow 覆盖）零漂移。
func TestRegisterDisabledGate(t *testing.T) {
	svc, db := newUserSvc(t)
	_ = db
	svc.SetRegisterDisabled(true)
	ctx := context.Background()
	_, err := svc.Register(ctx, "eve", "pass123", "any-invite", "c1", "9.9.9.9")
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("注册关闭应 403, got %v", err)
	}
	if n := countUsers(t, db); n != 0 {
		t.Fatalf("关闭态不应建号, got %d", n)
	}
}

// T-login-ip-window（批次一百六十二）：同 IP 轮换用户名撞库在单账号锁之外的第二道
// 闸——IP 级失败达阈后该 IP 整体锁定（正确口令也拒），其他 IP 不连带；登录成功清零。
func TestLoginIPFailWindow(t *testing.T) {
	svc, _ := newUserSvc(t)
	ctx := context.Background()
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatalf("播种: %v", err)
	}
	// 一次真实错口令走接线（recordIPFail 挂在口令失败路径）。
	if _, err := svc.Login(ctx, "boss", "wrong", "", "7.7.7.7"); err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("错口令应 401, got %v", err)
	}
	for i := 1; i < loginIPFailMax; i++ {
		svc.recordIPFail("7.7.7.7")
	}
	if _, err := svc.Login(ctx, "boss", "seedpass", "", "7.7.7.7"); err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("IP 级窗达阈应 429（正确口令也拒）, got %v", err)
	}
	if _, err := svc.Login(ctx, "boss", "seedpass", "", "8.8.8.8"); err != nil {
		t.Fatalf("其他 IP 不应连带锁定: %v", err)
	}
}
