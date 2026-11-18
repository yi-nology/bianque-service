package credentials

import (
	"context"
	"strings"
	"testing"


	model "git.enjoye.top/enjoydream/bianque/internal/model"
)

// 批600：593 迁移器覆盖缺口——bq_setting 的 llm.profile_key.* 档案密钥行同用主密钥
// 密封，MigrateLegacyCiphertexts 只扫 bq_credential ⇒ 无前缀密文在模型链装配
// fail-closed（215 发版实弹崩点）。boot 迁移第二腿：重封+幂等+失败聚合+前缀隔离。
func TestMigrateLegacySettings(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	// bq_setting 表进测试库（夹具只迁 Credential）。
	if err := s.db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	// 三行：legacy 档案密钥 / v1 档案密钥 / legacy 非档案行（词面相似不扫）。
	sealed, serr := s.key.Seal("llm", "api_key", []byte("sk-legacy-key-123"))
	if serr != nil {
		t.Fatal(serr)
	}
	legacy := strings.TrimPrefix(sealed, "v1:")
	rows := []model.Setting{
		{Key: "llm.profile_key.default", Value: legacy},
		{Key: "llm.profile_key.v1row", Value: sealed}, // 已是 v1：跳过
		{Key: "llm.other.legacylike", Value: legacy},  // 前缀外：不扫
	}
	if err := s.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	// 迁移前：运行期 Open 拒绝旧格式（593 移除 fallback 的实弹形态）。
	if _, err := s.key.Open("llm", "api_key", legacy); err == nil {
		t.Fatal("迁移前 Open 不应接受旧格式")
	}
	n, err := s.MigrateLegacySettings(ctx)
	if err != nil || n != 1 {
		t.Fatalf("迁移应处理恰好 1 条: n=%d err=%v", n, err)
	}
	var got model.Setting
	if err := s.db.Where("key = ?", "llm.profile_key.default").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Value, "v1:") {
		t.Fatalf("迁移后应带 v1 前缀: %q", got.Value)
	}
	pt, oerr := s.key.Open("llm", "api_key", got.Value)
	if oerr != nil || string(pt) != "sk-legacy-key-123" {
		t.Fatalf("迁移后应可解密回原值: err=%v pt=%q", oerr, pt)
	}
	// v1 行与非前缀行原样（隔离面）。
	var keep model.Setting
	if err := s.db.Where("key = ?", "llm.profile_key.v1row").First(&keep).Error; err != nil {
		t.Fatal(err)
	}
	if keep.Value != sealed {
		t.Fatal("已是 v1 的行不应被改写")
	}
	if n, err = s.MigrateLegacySettings(ctx); err != nil || n != 0 {
		t.Fatalf("重跑应幂等: n=%d err=%v", n, err)
	}
}

// 失败聚合：解不开的 legacy 行报错拒绝（与 MigrateLegacyCiphertexts 同判据），
// 不静默带病。
func TestMigrateLegacySettingsFailAggregate(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&model.Setting{Key: "llm.profile_key.bad",
		Value: "garbage-not-ciphertext"}).Error; err != nil {
		t.Fatal(err)
	}
	n, err := s.MigrateLegacySettings(ctx)
	if err == nil {
		t.Fatal("解不开的行应聚合报错")
	}
	if !strings.Contains(err.Error(), "llm.profile_key.bad") {
		t.Fatalf("错误应点名行: %v", err)
	}
	_ = n
}
