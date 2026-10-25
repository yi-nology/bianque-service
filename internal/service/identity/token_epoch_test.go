// 令牌代次（epoch）全量吊销面判据（批次四百四十三）。
//
// 缺陷形态：改密 / 停用 / 恢复启用此前**只作废「未来」**——存量 JWT 在 TTL（12h）
// 内仍然可用 ⇒ 改密后其它设备仍能继续操作（企业标准：改密 ⇒ 全部存量登录态作废，
// 其它设备须重新登录）。
// 修法：用户行带**令牌代次**；签发写进 claim，鉴权与 DB 对账 ⇒ 不匹配即作废。
package identity

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// bcryptHash 散列助手（夹具用）。
func bcryptHash(p string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	return string(b), err
}

// TestChangePasswordRevokesAllTokens 改密 ⇒ 该账号所有存量 token 一次性作废。
func TestChangePasswordRevokesAllTokens(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	// 签发前置：ekit JWT 全局态初始化（与生产装配同款）。
	bianqueauth.New(bianqueauth.Config{Enabled: false, JWTSecret: "epoch-test-secret-0123456789", TokenTTL: time.Hour})
	svc := NewUserSvc(db, 0)
	// 播种一个已知口令（服务层的口令策略不拦播种）。
	hash, err := bcryptHash("seedpass123")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("username = ?", "alice").Update("pwd_hash", hash).Error; err != nil {
		t.Fatal(err)
	}

	// 签发一个 token（代次=0），模拟「改密前签发」。
	tok, err := svc.mint("alice", bianqueauth.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	if svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("刚签发的 token 不应作废")
	}

	// 改密 ⇒ 代次递增 ⇒ 旧 token 作废。
	if _, err := svc.ChangePassword(ctx, "alice", "seedpass123", "newpass1234"); err != nil {
		t.Fatalf("改密应成功: %v", err)
	}
	if !svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("改密后存量 token 应作废（企业标准：改密后其它设备须重新登录）")
	}
	// 新签发的 token（代次=1）有效。
	if svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 1) {
		t.Fatal("改密后新签发的 token 不应作废")
	}
	// 改密后的口令可登录（代次不影响登录面）。
	if _, err := svc.Login(ctx, "alice", "newpass1234", "", "1.2.3.4"); err != nil {
		t.Fatalf("新口令应可登录: %v", err)
	}
	_ = tok
}

// TestIsTokenRevokedBoundaries 三档边界：匿名 claim / 查无此人 / DB 故障。
func TestIsTokenRevokedBoundaries(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	svc := NewUserSvc(db, 0)

	// ① 匿名 claim（分享 token / CLI mint）⇒ 不作废（不是身份凭据）。
	if svc.IsTokenRevoked("alice", bianqueauth.RoleAnonymous, 0) {
		t.Fatal("匿名 claim 不应参与代次对账")
	}
	// ② 查无此人（从未落行）⇒ 不作废（fail-open：运维 CLI token 从未有行身份）。
	if svc.IsTokenRevoked("ghost", bianqueauth.RoleAdmin, 0) {
		t.Fatal("查无此人应 fail-open（不改 fail-closed 会误杀运维面）")
	}
	// ③ 代次相等 ⇒ 不作废。
	if svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("代次相等不应作废")
	}
	// ④ 代次不匹配 ⇒ 作废。
	// ⚠️ 走**服务层路径**（改密）而不是直接改库：代次缓存（30s TTL）在服务层路径上
	// 会被同步清空 ⇒ 本副本**即刻**吊销；直接改库则要等 TTL 到期
	// （**跨副本收敛窗口 ≤30s**，与角色对账缓存同款口径）。
	hash, herr := bcryptHash("seedpass123")
	if herr != nil {
		t.Fatal(herr)
	}
	if err := db.Model(&model.User{}).Where("username = ?", "alice").Update("pwd_hash", hash).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangePassword(ctx, "alice", "seedpass123", "newpass1234"); err != nil {
		t.Fatalf("改密应成功: %v", err)
	}
	if !svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("代次不匹配应作废")
	}
}

// TestSetEnabledRevokesOldTokens 停用 ⇒ 旧 token 作废；**恢复启用后旧 token 不复活**。
func TestSetEnabledRevokesOldTokens(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	svc := NewUserSvc(db, 0)
	if _, err := svc.SetEnabled(ctx, "root", "alice", false); err != nil {
		t.Fatalf("停用应成功: %v", err)
	}
	if !svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("停用后存量 token 应作废")
	}
	// 恢复启用 ⇒ 代次再次递增 ⇒ **停用前签发的 token 仍作废**（否则停用等于没发生过）。
	if _, err := svc.SetEnabled(ctx, "root", "alice", true); err != nil {
		t.Fatalf("恢复启用应成功: %v", err)
	}
	if !svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("恢复启用后停用前的 token 不应复活")
	}
	// 恢复启用后新签发的 token 有效。
	row, err := repo.GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if svc.IsTokenRevoked("alice", bianqueauth.RoleUser, row.TokenEpoch) {
		t.Fatal("恢复启用后新签发的 token 不应作废")
	}
}

// TestMustChangePasswordFlag 初始口令治理的标志生命周期（批次四百四十三）。
//
// ① 开启强制改密时，播种账号带标志 ⇒ 除改密面外一律 403；
// ② 改密后标志清除；
// ③ **缺省关**：开发形态（admin/admin）不被这个闸挡住（显式开关，非默认行为）。
func TestMustChangePasswordFlag(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// ① 缺省关 ⇒ 播种不带标志。
	svc := NewUserSvc(db, 0).SetSeed("admin", "admin")
	if err := svc.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if svc.MustChangePassword("admin") {
		t.Fatal("缺省关时不应强制改密（开发形态 admin/admin 会被整个挡住）")
	}
	// ② 开启强制改密 ⇒ 播种带标志。
	db2 := servicetest.OpenIsoDB(t)
	if err := db2.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	svc2 := NewUserSvc(db2, 0).SetSeed("admin", "admin").SetForcePasswordChange(true)
	if err := svc2.SeedAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	if !svc2.MustChangePassword("admin") {
		t.Fatal("开启强制改密时播种账号应带标志")
	}
	// ③ 改密后标志清除。
	row, err := repo.GetUserByUsername(ctx, db2, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := db2.Model(&model.User{}).Where("id = ?", row.ID).Update("pwd_hash", mustHash(t, "admin")).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.ChangePassword(ctx, "admin", "admin", "Str0ng-Passw0rd!"); err != nil {
		t.Fatalf("改密应成功: %v", err)
	}
	row, err = repo.GetUserByUsername(ctx, db2, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if row.MustChangePassword {
		t.Fatal("改密后应清除强制改密标志")
	}
}

// mustHash 散列助手（夹具）。
func mustHash(t *testing.T, p string) string {
	t.Helper()
	h, err := bcryptHash(p)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestChangePasswordReissuesToken 改密**续发** token（批次四百四十四）。
//
// ⭐ 为什么必须有：改密递增令牌代次 ⇒ 调用方自己那枚也作废 ⇒ 不续发就是「改完密码
// 当场被登出」（**引入代次机制时的行为回归**，不是设计意图）。
// ⇒ 续发一枚带**新代次**的 token：调用方原地续用，其它设备的存量 token 仍作废。
func TestChangePasswordReissuesToken(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.AuditLog{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	bianqueauth.New(bianqueauth.Config{Enabled: false, JWTSecret: "reissue-test-secret-0123456789", TokenTTL: time.Hour})
	if err := servicetest.CreateLocalUser(ctx, db, "alice"); err != nil {
		t.Fatal(err)
	}
	svc := NewUserSvc(db, 0)
	hash, err := bcryptHash("seedpass123")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.User{}).Where("username = ?", "alice").Update("pwd_hash", hash).Error; err != nil {
		t.Fatal(err)
	}
	tok, err := svc.ChangePassword(ctx, "alice", "seedpass123", "newpass1234")
	if err != nil {
		t.Fatalf("改密应成功: %v", err)
	}
	if tok == "" {
		t.Fatal("改密必须续发 token（否则调用方被登出 = 行为回归）")
	}
	row, err := repo.GetUserByUsername(ctx, db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	// 旧代次作废、新代次有效。
	if !svc.IsTokenRevoked("alice", bianqueauth.RoleUser, 0) {
		t.Fatal("改密前的代次应作废")
	}
	if svc.IsTokenRevoked("alice", bianqueauth.RoleUser, row.TokenEpoch) {
		t.Fatal("续发 token 的代次应有效")
	}
}
