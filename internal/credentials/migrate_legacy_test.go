package credentials

import (
	"context"
	"strings"
	"testing"

	model "git.enjoye.top/enjoydream/bianque/internal/model"
)

// 旧无前缀密文启动期一次性迁移（批次 593）：迁移后行必须是 v1 信封，且可正常解密；
// 重跑幂等（已是 v1 的行不再计数）。
func TestMigrateLegacyCiphertexts(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	row, err := s.Create(ctx, "ssh", "legacy-host", map[string]string{
		"address": "10.0.0.1", "username": "ops", "private_key": testPEM,
	}, nil, "global", "", "tester")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !strings.HasPrefix(row.PayloadEnc, "v1:") {
		t.Fatalf("新写入应带 v1 前缀: %q", row.PayloadEnc)
	}
	// 模拟旧版本写入：剥掉版本前缀（载荷同构）。
	legacy := strings.TrimPrefix(row.PayloadEnc, "v1:")
	if err := s.db.Model(&model.Credential{}).Where("id = ?", row.ID).
		Update("payload_enc", legacy).Error; err != nil {
		t.Fatal(err)
	}
	// 迁移前运行期 Open 已拒绝旧格式。
	if _, err := s.key.Open(row.Name, row.Type, legacy); err == nil {
		t.Fatal("迁移前 Open 不应接受旧格式")
	}
	n, err := s.MigrateLegacyCiphertexts(ctx)
	if err != nil || n != 1 {
		t.Fatalf("迁移应处理 1 条: n=%d err=%v", n, err)
	}
	got, err := s.Get(ctx, row.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.PayloadEnc, "v1:") {
		t.Fatalf("迁移后应带 v1 前缀: %q", got.PayloadEnc)
	}
	fields, err := s.DecryptFields(ctx, got)
	if err != nil || fields["address"] != "10.0.0.1" {
		t.Fatalf("迁移后应可解密: err=%v fields=%v", err, fields)
	}
	// 幂等：再跑不再计数。
	if n, err = s.MigrateLegacyCiphertexts(ctx); err != nil || n != 0 {
		t.Fatalf("重跑应幂等: n=%d err=%v", n, err)
	}
}
