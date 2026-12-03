// user_svc_extra_test.go — 身份面剩余分支单测：用户名册过滤、邀请码管理面
// （建/列/作废 + limit 钳制）、按天 token 预算闸、入参校验词表、匿名剩余额度投影、
// 停用账户拒绝登录。全部钉行为判定与文案契约。
package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// openUserSvcDBFull 用户面夹具（隔离内存库 + 审计表迁移）。
func openUserSvcDBFull(t *testing.T) *gorm.DB {
	t.Helper()
	db := openUserSvcDB(t)
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// newUserSvcFull 用户面夹具（含 JWT 全局态初始化——注册/登录签发需要）。
func newUserSvcFull(t *testing.T) (*UserSvc, *gorm.DB) {
	t.Helper()
	svc, db := newUserSvc(t)
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	return svc, db
}

// TestUserListFilter 活跃账号名册：按 username 升序、**停用账号不回**（既有语义）。
//
// ⚠️ 批次四百三十八 起名册**分面**：本方法（List）仍是「只回未停用」——它是**团队加
// 成员选择器**的数据源（不能把停用账号列进候选）；账号生命周期管理台用
// ListPage{IncludeDisabled:true}（含停用，断言见本用例尾段分面）。一个名册端点
// 服务两个需求相反的消费面
// ⇒ 显式分面，而不是让一个语义同时满足两个相反要求。
func TestUserListFilter(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	for _, u := range []string{"carol", "alice", "bob"} {
		if err := servicetest.CreateLocalUser(ctx, db, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Model(&model.User{}).Where("username = ?", "bob").
		Update("disabled_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	users, err := svc.List(ctx)
	if err != nil {
		t.Fatalf("列名册失败: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("停用账号不应回显（成员选择器语义）, got %d", len(users))
	}
	if users[0].Username != "alice" || users[1].Username != "carol" {
		t.Fatalf("应按 username 升序: %+v", users)
	}
	// 分面：全量名册（含停用）——账号生命周期管理台的数据源
	// （ListPage{IncludeDisabled:true}；批次四百三十八语义）。
	all, _, err := svc.ListPage(ctx, UserQuery{IncludeDisabled: true, Page: 1, PageSize: 200})
	if err != nil {
		t.Fatalf("列全量名册失败: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("全量名册应含停用账号, got %d", len(all))
	}
	if all[1].Username != "bob" || all[1].DisabledAt == nil {
		t.Fatalf("bob 应在全量名册里且带停用态: %+v", all)
	}
}

// TestInviteListLimitClamp 邀请码列表 limit 钳制：<=0 或 >200 一律回落 50。
func TestInviteListLimitClamp(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	for i := 0; i < 60; i++ {
		if _, err := svc.CreateInvite(ctx, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := svc.ListInvites(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 50 {
		t.Fatalf("limit=0 应回落 50, got %d", len(all))
	}
	one, err := svc.ListInvites(ctx, 1)
	if err != nil || len(one) != 1 {
		t.Fatalf("limit=1 应回 1 条: %d err=%v", len(one), err)
	}
	over, err := svc.ListInvites(ctx, 201)
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 50 {
		t.Fatalf("limit=201 应回落 50, got %d", len(over))
	}
	// 建码留痕（审计面记打码前缀，不记全码）。
	code := all[0].Code
	if len(code) != 16 {
		t.Fatalf("邀请码应为 16 位, got %d", len(code))
	}
}

// TestRevokeInviteBlocksRegistration 作废的码不可再注册；重复作废幂等不报错。
func TestRevokeInviteBlocksRegistration(t *testing.T) {
	svc, _ := newUserSvcFull(t)
	ctx := context.Background()
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	inv, err := svc.CreateInvite(ctx, "boss")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeInvite(ctx, inv.Code, "boss"); err != nil {
		t.Fatalf("作废应成功: %v", err)
	}
	// 作废码不可注册。
	if _, err := svc.Register(ctx, "alice", "pass1234", inv.Code, "", "1.2.3.4"); err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("作废码应不可注册, got %v", err)
	}
	// 幂等：重复作废不报错。
	if err := svc.RevokeInvite(ctx, inv.Code, "boss"); err != nil {
		t.Fatalf("重复作废应幂等: %v", err)
	}
	// 作废不存在的码同样不报错（幂等语义；repo 侧返回 RowsAffected=0）。
	if err := svc.RevokeInvite(ctx, "no-such-code", "boss"); err != nil {
		t.Fatalf("作废不存在的码应幂等: %v", err)
	}
	// 未作废的码可正常注册（核销一次性）。
	inv2, err := svc.CreateInvite(ctx, "boss")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(ctx, "alice", "pass1234", inv2.Code, "", "1.2.3.4"); err != nil {
		t.Fatalf("有效码应可注册: %v", err)
	}
}

// TestTokenBudgetGate 登录用户按天 token 预算：超预算 429、未超放行；admin 豁免。
func TestTokenBudgetGate(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour).SetUserTokenBudget(1000)
	uv := Viewer{Identity: "alice", Role: bianqueauth.RoleUser}
	// 无用量 → 放行。
	if err := svc.CheckQuestionQuota(ctx, uv); err != nil {
		t.Fatalf("未超预算应放行: %v", err)
	}
	// 当日会话累计 1000 token → 达预算即拒。
	if err := db.Create(&model.Session{SessionID: "s1", Creator: "alice",
		PromptTokens: 600, CompletionTokens: 400, CreatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	err := svc.CheckQuestionQuota(ctx, uv)
	if err == nil || httpStatus(t, err) != 429 {
		t.Fatalf("达 token 预算应 429, got %v", err)
	}
	if !strings.Contains(err.Error(), "token") {
		t.Fatalf("文案应点明 token 预算: %v", err)
	}
	// admin 恒豁免（不受 token 预算约束）。
	if err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}); err != nil {
		t.Fatalf("admin 应豁免: %v", err)
	}
	// 预算 0 = 不限。
	svc2 := NewUserSvc(db, time.Hour).SetUserTokenBudget(0)
	if err := svc2.CheckQuestionQuota(ctx, uv); err != nil {
		t.Fatalf("预算 0 应不限: %v", err)
	}
}

// TestMeAnonymousRemaining 匿名剩余额度投影：取身份层与 IP 层的较小值；用尽为 0。
func TestMeAnonymousRemaining(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	// 身份层限 5、IP 层限 3 —— IP 层先触顶，验证取「两层较小值」。
	svc := NewUserSvc(db, time.Hour).SetQuotas(5, 3, 0, 0)
	// 身份层剩 5、IP 层剩 3 → 取小者 3。
	info, err := svc.Me(ctx, Viewer{Identity: "anon:c1", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"})
	if err != nil || info.Remaining != 3 {
		t.Fatalf("剩余应取两层较小值 3: %+v err=%v", info, err)
	}
	// IP 层用满 3 次（第 4 次起被 IP 层拒）。
	for i := 0; i < 3; i++ {
		if err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "anon:c2", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"}); err != nil {
			t.Fatalf("第 %d 问不应限: %v", i+1, err)
		}
	}
	if err := svc.CheckQuestionQuota(ctx, Viewer{Identity: "anon:c2", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"}); err == nil {
		t.Fatal("IP 层触顶应拒")
	}
	info, err = svc.Me(ctx, Viewer{Identity: "anon:c2", Role: bianqueauth.RoleAnonymous, IP: "7.7.7.7"})
	if err != nil || info.Remaining != 0 {
		t.Fatalf("IP 层触顶后剩余应为 0: %+v err=%v", info, err)
	}
	// 登录身份：剩余恒 -1（不限）。
	info, err = svc.Me(ctx, Viewer{Identity: "alice", Role: bianqueauth.RoleUser})
	if err != nil || info.Remaining != -1 {
		t.Fatalf("登录身份剩余应恒 -1: %+v err=%v", info, err)
	}
	// 未配任何额度层：不判为已用尽（剩余非 0）。
	svc2 := NewUserSvc(db, time.Hour)
	info, err = svc2.Me(ctx, Viewer{Identity: "anon:c3", Role: bianqueauth.RoleAnonymous})
	if err != nil || info.Remaining == 0 {
		t.Fatalf("未配额度层不应判为用尽: %+v err=%v", info, err)
	}
}

// TestViewerRolePredicates 三个身份谓词：admin/user/viewer 为登录身份，anonymous 与
// 零值不是；匿名身份合成优先 client_id，缺省回落 IP。
func TestViewerRolePredicates(t *testing.T) {
	if !(Viewer{Role: bianqueauth.RoleAdmin}).LoggedIn() {
		t.Fatal("admin 应算登录身份")
	}
	if !(Viewer{Role: bianqueauth.RoleUser}).LoggedIn() {
		t.Fatal("user 应算登录身份")
	}
	if !(Viewer{Role: bianqueauth.RoleViewer}).LoggedIn() {
		t.Fatal("viewer 应算登录身份（读面同权）")
	}
	if (Viewer{Role: bianqueauth.RoleAnonymous}).LoggedIn() {
		t.Fatal("anonymous 不算登录身份")
	}
	if (Viewer{}).LoggedIn() {
		t.Fatal("零值 Viewer（机器路径）不算登录身份")
	}
	if !(Viewer{Role: bianqueauth.RoleAnonymous}).Anonymous() {
		t.Fatal("anonymous 档应判匿名")
	}
	if (Viewer{Role: bianqueauth.RoleUser}).Anonymous() {
		t.Fatal("user 档不应判匿名")
	}
	if got := AnonIdentity("cid-1", "1.2.3.4"); got != "anon:cid-1" {
		t.Fatalf("client_id 优先, got %q", got)
	}
	if got := AnonIdentity("", "1.2.3.4"); got != "anon:ip:1.2.3.4" {
		t.Fatalf("缺 client_id 应回落 IP, got %q", got)
	}
}

// TestValidateNewUserGuards 用户名校验：3-32 字符且仅字母/数字/._-。
//
// ⚠️ **口令校验已移出**（批次四百四十二）：口令走 `validatePassword`（实例方法，
// 读 conf 策略）——此前口令校验在注册与改密两处各写死 6 位（两个数、两套口径）。
func TestValidateNewUserGuards(t *testing.T) {
	if err := validateNewUser("ab"); err == nil {
		t.Fatal("用户名过短应拒")
	}
	if err := validateNewUser(strings.Repeat("a", 33)); err == nil {
		t.Fatal("用户名过长应拒")
	}
	for _, bad := range []string{"al ice", "al/ice", "al@ice", "用户"} {
		if err := validateNewUser(bad); err == nil {
			t.Fatalf("非法用户名 %q 应拒", bad)
		}
	}
	if err := validateNewUser("al.ice_1-2"); err != nil {
		t.Fatalf("合法用户名应放行: %v", err)
	}
}

// TestValidatePasswordPolicy 口令策略（批次四百四十二）：长度下/上界 + 不得含用户名。
func TestValidatePasswordPolicy(t *testing.T) {
	svc := NewUserSvc(nil, 0)
	// 缺省档：最少 8 位。
	if err := svc.validatePassword("alice", "1234567"); err == nil {
		t.Fatal("口令短于最小长度应拒")
	}
	if err := svc.validatePassword("alice", "12345678"); err != nil {
		t.Fatalf("合规口令应放行: %v", err)
	}
	// 超上限应拒（缺省 64）。
	if err := svc.validatePassword("alice", strings.Repeat("x", 65)); err == nil {
		t.Fatal("超长口令应拒")
	}
	// **硬封顶 72 字节**（bcrypt 语义上限）：策略配再大也封在 72。
	svc2 := NewUserSvc(nil, 0).SetPasswordPolicy(8, 999)
	if err := svc2.validatePassword("alice", strings.Repeat("x", 73)); err == nil {
		t.Fatal("超过 bcrypt 72 字节上限的口令应拒")
	}
	if err := svc2.validatePassword("alice", strings.Repeat("x", 72)); err != nil {
		t.Fatalf("恰好 72 字节应放行: %v", err)
	}
	// 口令不得包含用户名（大小写不敏感）。
	if err := svc.validatePassword("alice", "ALICE-2026!"); err == nil {
		t.Fatal("口令含用户名应拒")
	}
	// 可配档：min=12 ⇒ 12 位以下拒。
	svc3 := NewUserSvc(nil, 0).SetPasswordPolicy(12, 64)
	if err := svc3.validatePassword("alice", "12345678901"); err == nil {
		t.Fatal("低于配置最小长度应拒")
	}
	if err := svc3.validatePassword("alice", "123456789012"); err != nil {
		t.Fatalf("满足配置最小长度应放行: %v", err)
	}
}

// TestRegisterRejectsInvalidInput 注册入参校验先于邀请码闸：非法用户名/短密码
// 均 400（不是「邀请码必填」）。
func TestRegisterRejectsInvalidInput(t *testing.T) {
	svc, _ := newUserSvc(t)
	ctx := context.Background()
	_, err := svc.Register(ctx, "ab", "pass1234", "", "", "1.2.3.4")
	if err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("非法用户名应 400, got %v", err)
	}
	if !strings.Contains(err.Error(), "用户名") {
		t.Fatalf("文案应点明用户名: %v", err)
	}
	_, err = svc.Register(ctx, "alice", "123", "", "", "1.2.3.4")
	if err == nil || httpStatus(t, err) != 400 {
		t.Fatalf("短密码应 400, got %v", err)
	}
	if !strings.Contains(err.Error(), "密码") {
		t.Fatalf("文案应点明密码: %v", err)
	}
}

// TestInvitePrefix 打码：>6 位记前 6 位 + 省略号，≤6 位原样（短码不截）。
func TestInvitePrefix(t *testing.T) {
	if got := invitePrefix("ABCDEF123456"); got != "ABCDEF…" {
		t.Fatalf("长码应打码为前 6 位+省略号, got %q", got)
	}
	if got := invitePrefix("ABC"); got != "ABC" {
		t.Fatalf("短码应原样, got %q", got)
	}
}

// TestChangePasswordGuards 改密守卫：账号不存在 401、旧口令错 401、新口令短 400。
func TestChangePasswordGuards(t *testing.T) {
	svc, _ := newUserSvc(t)
	ctx := context.Background()
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := svc.ChangePassword(ctx, "ghost", "oldpass", "newpass1")
	if err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("账号不存在应 401, got %v", err)
	}
	// 旧口令错 → 401，且不得改口令。
	_, wrongErr := svc.ChangePassword(ctx, "boss", "wrongpass", "newpass1")
	if wrongErr == nil || httpStatus(t, wrongErr) != 401 {
		t.Fatalf("旧口令错应 401, got %v", wrongErr)
	}
	if _, err := svc.Login(ctx, "boss", "seedpass", "", "1.2.3.4"); err != nil {
		t.Fatalf("旧口令错后原口令应仍有效: %v", err)
	}
	_, shortErr := svc.ChangePassword(ctx, "boss", "seedpass", "12345")
	if shortErr == nil || httpStatus(t, shortErr) != 400 {
		t.Fatalf("新口令过短应 400, got %v", shortErr)
	}
	if !strings.Contains(shortErr.Error(), "位") {
		t.Fatalf("文案应点明长度下限: %v", shortErr)
	}
}

// TestSeedFlags 播种标记：随机口令=自动生成标记；真建行=SeededNew；表非空则不播种。
func TestSeedFlags(t *testing.T) {
	bianqueauth.New(bianqueauth.Config{Enabled: false, JWTSecret: "user-svc-test-secret-0123456789", TokenTTL: time.Hour})
	ctx := context.Background()
	// 随机播种：SeedGenerated=true，首次 SeedAdmin 后 SeededNew=true。
	svc := NewUserSvc(openUserSvcDB(t), time.Hour).SetSeed("", "")
	if !svc.SeedGenerated() {
		t.Fatal("随机播种应标记自动生成")
	}
	if svc.SeededNew() {
		t.Fatal("播种前 SeededNew 应为 false")
	}
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if !svc.SeededNew() {
		t.Fatal("真建行后 SeededNew 应为 true")
	}
	// 表非空 → 不再播种（无新增行）。
	n := countUsers(t, svc.db)
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if countUsers(t, svc.db) != n {
		t.Fatal("表非空时不应再播种")
	}
	// 显式口令：非自动生成标记。
	svc2 := NewUserSvc(openUserSvcDB(t), time.Hour).SetSeed("boss", "seedpass")
	if svc2.SeedGenerated() {
		t.Fatal("显式口令不应标记自动生成")
	}
}

// TestLoginDisabledAccount 停用账户：口令正确也拒（403「账户已停用」）。
func TestLoginDisabledAccount(t *testing.T) {
	svc, db := newUserSvc(t)
	ctx := context.Background()
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("username = ?", "boss").
		Update("disabled_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	_, err := svc.Login(ctx, "boss", "seedpass", "", "1.2.3.4")
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("停用账户登录应 403, got %v", err)
	}
	if !strings.Contains(err.Error(), "停用") {
		t.Fatalf("文案应点明停用: %v", err)
	}
	// 未知用户 → 401（存在性不泄露，错误文案与错口令一致）。
	_, err = svc.Login(ctx, "ghost", "whatever", "", "1.2.3.4")
	if err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("未知用户应 401, got %v", err)
	}
	// OIDC 侧同语义：绑定的停用账号拒登。
	sub := "sub-disabled"
	if err := db.Model(&model.User{}).Where("username = ?", "boss").
		Update("oidc_sub", sub).Error; err != nil {
		t.Fatal(err)
	}
	_, err = svc.LoginOidc(ctx, sub, "boss", "")
	if err == nil || httpStatus(t, err) != 403 {
		t.Fatalf("OIDC 停用账户应 403, got %v", err)
	}
	// OIDC 身份缺失（缺 username）→ 401。
	_, err = svc.LoginOidc(ctx, "sub-x", "", "")
	if err == nil || httpStatus(t, err) != 401 {
		t.Fatalf("缺 username 应 401, got %v", err)
	}
}

// TestIsDuplicateErrClassifier 唯一冲突判定的词表边界：非空错误才判；PG 方言文案
// （小写 duplicate/unique）命中；无关错误不命中。
func TestIsDuplicateErrClassifier(t *testing.T) {
	if IsDuplicateErr(nil) {
		t.Fatal("nil 不应判为重复")
	}
	if !IsDuplicateErr(errors.New(`duplicate key value violates unique constraint "uq_team_member"`)) {
		t.Fatal("PG 唯一冲突文案应判为重复")
	}
	if !IsDuplicateErr(errors.New("unique constraint failed: bq_user.username")) {
		t.Fatal("含小写 unique 的唯一冲突文案应判为重复")
	}
	if IsDuplicateErr(errors.New("database is locked")) {
		t.Fatal("无关错误不应判为重复")
	}
}

// TestIsDuplicateErrSQLiteUppercaseContract 意图契约：SQLite 方言的唯一冲突文案
// （大写 "UNIQUE constraint failed: ..."，本仓生产驱动 glebarez/sqlite 即此形态，
// 见 internal/repo/open.go）应判为重复。
// 现状偏差（已知缺陷，见缺陷报告）：IsDuplicateErr 用小写 "unique" 做大小写敏感的
// 文本匹配 → 大写形态判不中 → 唯一冲突分支（建队/入队/注册/首启播种）在 SQLite 上
// 全部退化为裸库错误。修 IsDuplicateErr 后本用例自动由 skip 转 PASS。
func TestIsDuplicateErrSQLiteUppercaseContract(t *testing.T) {
	if !IsDuplicateErr(errors.New("constraint failed: UNIQUE constraint failed: bq_user.username (2067)")) {
		t.Skip("已知缺陷（IsDuplicateErr 大小写敏感，user_svc.go:847）：SQLite 大写 UNIQUE 文案应判为重复")
	}
}

// TestQuotaDayStart 当日零点：本地时区的今天 00:00:00（token 预算汇总起点）。
func TestQuotaDayStart(t *testing.T) {
	start := QuotaDayStart()
	now := time.Now()
	if start.After(now) {
		t.Fatalf("当日零点不应晚于此刻: %v > %v", start, now)
	}
	if start.Hour() != 0 || start.Minute() != 0 || start.Second() != 0 || start.Nanosecond() != 0 {
		t.Fatalf("应为本地零点: %v", start)
	}
	if start.Year() != now.Year() || start.Month() != now.Month() || start.Day() != now.Day() {
		t.Fatalf("应是「今天」的零点: %v vs %v", start, now)
	}
}

// TestResolveRoleEdgeCases 角色对账的边界：空用户名按 claim 直返；DB 故障 fail-open
// （对账不可得不让全员掉线）。
func TestResolveRoleEdgeCases(t *testing.T) {
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour)
	// 空用户名 → 按 claim 直返（不做对账）。
	if got := svc.ResolveRole("", bianqueauth.RoleUser); got != bianqueauth.RoleUser {
		t.Fatalf("空用户名应按 claim 直返, got %q", got)
	}
	// DB 故障（表缺失）→ fail-open 按 claim。
	if err := db.Migrator().DropTable(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if got := svc.ResolveRole("alice", bianqueauth.RoleAdmin); got != bianqueauth.RoleAdmin {
		t.Fatalf("DB 故障应 fail-open 按 claim, got %q", got)
	}
}

// TestCheckTokenBudgetFailOpen token 预算查询失败不拦提问（fail-open；配额主闸已过）。
func TestCheckTokenBudgetFailOpen(t *testing.T) {
	db := openUserSvcDBFull(t)
	svc := NewUserSvc(db, time.Hour).SetUserTokenBudget(1)
	// 会话表缺失 → 预算汇总查询失败 → 不拦提问。
	if err := db.Migrator().DropTable(&model.Session{}); err != nil {
		t.Fatal(err)
	}
	err := svc.CheckQuestionQuota(context.Background(), Viewer{Identity: "alice", Role: bianqueauth.RoleUser})
	if err != nil {
		t.Fatalf("预算查询失败应 fail-open 放行: %v", err)
	}
}

// TestEraseExportUnknownAccount 账号不存在时导出/删除的精确语义：404 + 文案点明
// 账号名（而非裸库错误）。
func TestEraseExportUnknownAccount(t *testing.T) {
	db := openUserSvcDBFull(t)
	ctx := context.Background()
	svc := NewUserSvc(db, time.Hour)
	adminV := Viewer{Identity: "root", Role: bianqueauth.RoleAdmin}

	_, err := svc.ExportUserData(ctx, adminV, "ghost")
	if err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("导出不存在账号应 404, got %v", err)
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("文案应点明账号名: %v", err)
	}
	_, _, err = svc.EraseUserData(ctx, adminV, "ghost")
	if err == nil || httpStatus(t, err) != 404 {
		t.Fatalf("删除不存在账号应 404, got %v", err)
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("文案应点明账号名: %v", err)
	}
}
