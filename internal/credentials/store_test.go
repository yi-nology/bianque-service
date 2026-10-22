package credentials

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	key, err := LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(db, key, loadBuiltin(t))
}

const testPEM = "-----BEGIN TEST KEY-----\nMIIEpA\n-----END TEST KEY-----\n"

func TestStoreCRUDAndMask(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	row, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{
		"address": "10.1.1.39", "username": "ops", "private_key": testPEM,
	}, []string{"lab"}, "global", "", "tester")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 掩码：私钥是指纹，明文不出现在 masked 与 payload_enc
	mask := s.MaskOf(row)
	if mask["private_key"] == testPEM || !strings.HasPrefix(mask["private_key"], "SHA256:") {
		t.Fatalf("私钥掩码异常: %q", mask["private_key"])
	}
	if strings.Contains(row.PayloadEnc, "10.1.1.39") {
		t.Fatal("密文列泄露明文")
	}
	// 重名 409 语义
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "x", "username": "y"}, nil, "global", "", "tester"); err != ErrDuplicate {
		t.Fatalf("重名应 ErrDuplicate: %v", err)
	}
	// 未知类型 / 缺必填 / 非法实例名
	if _, err := s.Create(ctx, "mysql", "m1", map[string]string{}, nil, "global", "", "tester"); err == nil {
		t.Fatal("未知类型应报错")
	}
	if _, err := s.Create(ctx, "ssh", "bad name!", map[string]string{"address": "x", "username": "y"}, nil, "global", "", "tester"); err == nil {
		t.Fatal("非法实例名应报错")
	}
	if _, err := s.Create(ctx, "ssh", "noaddr", map[string]string{"username": "y"}, nil, "global", "", "tester"); err == nil {
		t.Fatal("缺必填字段应报错")
	}
	// 更新：secret 留空保留
	up, err := s.Update(ctx, "kylin-39", map[string]string{"username": "ops2", "private_key": ""}, nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	fields, err := s.DecryptFields(ctx, up)
	if err != nil {
		t.Fatal(err)
	}
	if fields["username"] != "ops2" || fields["private_key"] != testPEM {
		t.Fatalf("secret 留空应保留: %v", fields)
	}
	// 启停/查询/删除
	if _, err := s.SetEnabled(ctx, "kylin-39", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	got, err := s.Get(ctx, "kylin-39")
	if err != nil || got.Enabled {
		t.Fatalf("应已禁用: %v %v", got, err)
	}
	if err := s.Delete(ctx, "kylin-39"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get(ctx, "kylin-39"); err != ErrNotFound {
		t.Fatalf("删除后应 ErrNotFound: %v", err)
	}
	if _, err := s.Update(ctx, "ghost", map[string]string{}, nil); err != ErrNotFound {
		t.Fatalf("更新不存在应 ErrNotFound: %v", err)
	}
}

func TestStoreRefFieldValidation(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, "ssh", "jump", map[string]string{"address": "10.0.0.2", "username": "u"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	// via 指向不存在的实例 → 拒绝
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "u", "via": "ghost"}, nil, "global", "", "tester"); err == nil {
		t.Fatal("via 指向不存在实例应报错")
	}
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "u", "via": "jump"}, nil, "global", "", "tester"); err != nil {
		t.Fatalf("合法 via 应通过: %v", err)
	}
}

func TestStoreListOrdered(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, n := range []string{"c", "a", "b"} {
		if _, err := s.Create(ctx, "ssh", n, map[string]string{"address": "h", "username": "u"}, nil, "global", "", "tester"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Name != "a" || rows[2].Name != "c" {
		t.Fatalf("列表应按名升序: %v", rows)
	}
}

// TestRotateMasterKey 换钥：旧钥解密、新钥重封；换后旧钥不可解（spec §16 P2）。
func TestRotateMasterKey(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		if _, err := s.Create(ctx, "ssh", n, map[string]string{"address": "h", "username": "u", "private_key": "K" + n}, nil, "global", "", "tester"); err != nil {
			t.Fatal(err)
		}
	}
	newKey, err := LoadMasterKey(strings.Repeat("cd", 32), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rotated, failed, err := s.RotateMasterKey(ctx, newKey)
	if err != nil || rotated != 2 || failed != 0 {
		t.Fatalf("rotate: %d/%d %v", rotated, failed, err)
	}
	// 新钥可解
	row, _ := s.Get(ctx, "a")
	fields, err := (&Store{db: s.db, key: newKey, reg: s.reg}).DecryptFields(ctx, row)
	if err != nil || fields["private_key"] != "Ka" {
		t.Fatalf("新钥应可解: %v %v", fields, err)
	}
	// 旧钥不可解（AAD/密文均变）
	if _, err := s.DecryptFields(ctx, row); err == nil {
		t.Fatal("换钥后旧钥不应解开")
	}
}

// TestMaskFieldsPlaintextForNonSecrets 自挖修复回归：掩码只作用于密文类字段，
// address/username 等配置型字段明文展示（否则凭证页看不到自己存的目标）。
func TestMaskFieldsPlaintextForNonSecrets(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	row, err := s.Create(ctx, "ssh", "mask-t", map[string]string{
		"address": "10.1.1.39", "username": "ops", "private_key": testPEM,
	}, nil, "global", "", "tester")
	if err != nil {
		t.Fatal(err)
	}
	mask := s.MaskOf(row)
	if mask["address"] != "10.1.1.39" || mask["username"] != "ops" {
		t.Fatalf("非密文字段应明文: %v", mask)
	}
	if !strings.HasPrefix(mask["private_key"], "SHA256:") {
		t.Fatalf("私钥仍应指纹: %v", mask)
	}
}

// TestMaskFieldsSensitiveNameFallback 字段名敏感词元兜底（2026-10-23 安全评测 P0）。
//
// 缺陷形态：wecom 类型把回调验签 token 声明成 kind: string ⇒ maskFields 按 kind 判定
// ⇒ **明文**进 masked 存列 ⇒ 经 GET /api/v1/credentials 回显给任意登录用户
// （global 档对全体可见）。
//
// 判据：① 声明改对（wecom.token → secret）只修住**新**行；② 存量行 masked 仍是
// 旧形态 ⇒ 需要自愈重算；③ **下一个**再声明错的类型仍会漏 ⇒ 需要字段名兜底。
func TestMaskFieldsSensitiveNameFallback(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// wecom 的回调 token：声明已是 secret ⇒ 必须打码
	row, err := s.Create(ctx, "wecom", "wecom-t", map[string]string{
		"token": "回调验签TOKEN值", "encoding_aes_key": "aes-key-value",
		"corp_id": "ww_x", "corp_secret": "corp-secret-value", "agent_id": "1000002",
	}, nil, "global", "", "tester")
	if err != nil {
		t.Fatal(err)
	}
	mask := s.MaskOf(row)
	if mask["token"] == "回调验签TOKEN值" {
		t.Fatalf("回调 token 明文进了掩码视图: %v", mask)
	}
	if mask["token"] != "******" {
		t.Fatalf("回调 token 应整体打码: %v", mask)
	}
	// 非密文字段仍明文（兜底不能误伤：凭证页要给人看目标与用户名）
	if mask["corp_id"] != "ww_x" || mask["agent_id"] != "1000002" {
		t.Fatalf("非密文字段应明文: %v", mask)
	}
	// 字段名兜底：即使类型声明把它写成非密文，命中敏感词元也照样打码
	tp := &CredentialType{Kind: "CredentialType", Spec: TypeSpec{Fields: []FieldDef{
		{Name: "token", Kind: "string"},
		{Name: "auth_type", Kind: "string"},
	}}}
	got := maskFields(tp, map[string]string{"token": "plain-leak", "auth_type": "bearer"})
	if got["token"] == "plain-leak" {
		t.Fatalf("敏感词元字段名不得明文: %v", got)
	}
	if got["auth_type"] != "bearer" {
		t.Fatalf("非敏感词元字段名应明文: %v", got)
	}
}
