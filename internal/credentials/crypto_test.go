package credentials

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealOpenRoundtrip(t *testing.T) {
	dir := t.TempDir()
	k, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	enc, err := k.Seal("host-01", "ssh", []byte(`{"address":"10.0.0.1"}`))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if strings.Contains(enc, "10.0.0.1") {
		t.Fatal("密文泄露明文")
	}
	pt, err := k.Open("host-01", "ssh", enc)
	if err != nil || string(pt) != `{"address":"10.0.0.1"}` {
		t.Fatalf("Open: %v %s", err, pt)
	}
}

// TestLegacyCiphertextRequiresMigration 旧无前缀密文不再走运行期 Open（批次 593）：
// 迁移由 Store.MigrateLegacyCiphertexts 一次性完成；openLegacy 仅供迁移路径。
func TestLegacyCiphertextRequiresMigration(t *testing.T) {
	k, err := LoadMasterKey("", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	enc, err := k.Seal("host-01", "ssh", []byte("legacy-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "v1:") {
		t.Fatalf("新密文应带版本前缀（主密钥轮换识别位）: %q", enc)
	}
	legacy := strings.TrimPrefix(enc, "v1:")
	// 运行期读路径只认 v1：旧格式必须由启动期迁移收敛，不能在 Open 里静默兼容。
	if _, err := k.Open("host-01", "ssh", legacy); err == nil {
		t.Fatal("运行期 Open 不应再接受旧无前缀密文（须启动期迁移）")
	}
	// 迁移路径仍能解旧格式（载荷同构），且 AAD 绑定同样生效。
	pt, err := k.openLegacy("host-01", "ssh", legacy)
	if err != nil || string(pt) != "legacy-secret" {
		t.Fatalf("迁移路径应可解旧密文: %v %q", err, pt)
	}
	if _, err := k.openLegacy("other", "ssh", legacy); err == nil {
		t.Fatal("旧密文换名后不应解开")
	}
}

func TestAADBinding(t *testing.T) { // 换名/换类型必须解不开（AAD 绑定实例身份）
	k, _ := LoadMasterKey("", t.TempDir())
	enc, _ := k.Seal("a", "ssh", []byte("x"))
	if _, err := k.Open("b", "ssh", enc); err == nil {
		t.Fatal("换名后不应解开")
	}
	if _, err := k.Open("a", "kubeconfig", enc); err == nil {
		t.Fatal("换类型后不应解开")
	}
}

func TestKeySources(t *testing.T) {
	dir := t.TempDir()
	hex32 := strings.Repeat("ab", 32)
	if _, err := LoadMasterKey(hex32, dir); err != nil {
		t.Fatalf("hex env: %v", err)
	}
	if _, err := LoadMasterKey("abc", dir); err == nil {
		t.Fatal("非法 env key 应报错")
	}
	// 无 env：自动生成 0600 文件，且第二次读取同一把
	k1, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("生成: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "credentials.key"))
	if err != nil {
		t.Fatalf("密钥文件未生成: %v", err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("密钥文件权限 = %v，应为 0600", fi.Mode().Perm())
	}
	k2, _ := LoadMasterKey("", dir)
	enc, _ := k1.Seal("n", "t", []byte("v"))
	if _, err := k2.Open("n", "t", enc); err != nil {
		t.Fatal("两次加载应得同一密钥")
	}
}

// TestLoadMasterKeyCreatesDataDir data 目录不存在时自动创建（fresh clone / PG 存储首启不踩坑），
// 且二次加载回读同一把钥匙。
func TestLoadMasterKeyCreatesDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data") // 父目录也不存在，验证 MkdirAll 递归创建
	k1, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("data 目录缺失时加载失败: %v", err)
	}
	k2, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("回读失败: %v", err)
	}
	enc, _ := k1.Seal("n", "t", []byte("v"))
	if _, err := k2.Open("n", "t", enc); err != nil {
		t.Fatal("两次加载应得同一密钥")
	}
}

func TestFingerprint(t *testing.T) {
	f := Fingerprint([]byte("secret"))
	if !strings.HasPrefix(f, "SHA256:") || len(f) != len("SHA256:")+12 {
		t.Fatalf("指纹形态异常: %q", f)
	}
	if f != Fingerprint([]byte("secret")) || f == Fingerprint([]byte("other")) {
		t.Fatal("指纹应稳定且可区分")
	}
}
