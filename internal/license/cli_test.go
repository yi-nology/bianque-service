package license

// license CLI 全链路（批次五百一十一）：keygen → sign → verify 的运维实路，
// 以及私钥落盘权限这条**安全不变式**。
//
// 为什么此前这些路径 0 覆盖率也算「没问题」：它们是运营方动作（签发授权），
// 不在服务启动路径上，没人跑就没人红。但它们的失效形态是**静默给错结果**——
// 签出来的 license 少一个 feature、expires_at 算差一天、私钥落成 0644，
// 都不会报错，只会在客户那边表现为「买了却没生效」。

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestCLIKeygenSignVerify keygen → sign → show / verify 的完整运维路。
func TestCLIKeygenSignVerify(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "keys", "signing.pem")
	licPath := filepath.Join(dir, "license.json")

	if code := Main([]string{"keygen", "-out", keyPath}); code != 0 {
		t.Fatalf("keygen 退出码 = %d, want 0", code)
	}

	// 安全不变式：私钥必须是 0600（落成 0644 = 同机任何用户都能签发授权）。
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("私钥未落盘: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("私钥权限 = %04o, want 0600（%s）", perm, DefaultKeyPath)
	}

	priv, err := parsePrivateKey(keyPath)
	if err != nil {
		t.Fatalf("parsePrivateKey: %v", err)
	}

	if code := Main([]string{
		"sign", "-key", keyPath, "-out", licPath,
		"-customer", "acme", "-days", "30",
		"-features", " sso , siem ,,", // 空白与空段都要被吃掉
		"-max-instances", "3",
	}); code != 0 {
		t.Fatalf("sign 退出码 = %d, want 0", code)
	}

	raw, err := os.ReadFile(licPath)
	if err != nil {
		t.Fatalf("license 未落盘: %v", err)
	}
	var l License
	if err := json.Unmarshal(raw, &l); err != nil {
		t.Fatalf("license 不是合法 JSON: %v", err)
	}
	if l.Edition != EditionEnterprise || l.Customer != "acme" || l.MaxInstances != 3 {
		t.Fatalf("license 字段不对: %+v", l)
	}
	if want := []string{"sso", "siem"}; len(l.Features) != 2 || l.Features[0] != want[0] || l.Features[1] != want[1] {
		t.Errorf("features = %v, want %v（逗号拆分要 trim 且丢空段）", l.Features, want)
	}
	if l.ExpiresAt == nil {
		t.Fatal("-days 30 应算出 expires_at")
	}
	// 到期时间 = 签发时间 + 30 天（按天算，不按 720 小时）。
	if got := l.ExpiresAt.Sub(l.IssuedAt); got < 29*24*time.Hour || got > 31*24*time.Hour {
		t.Errorf("expires_at - issued_at = %v, 应约 30 天", got)
	}
	if err := l.Verify(priv.Public().(ed25519.PublicKey)); err != nil {
		t.Fatalf("签出来的 license 用签发方公钥验不过: %v", err)
	}

	// show 恒返回 0（人类可读 + JSON 自证），不因 license 无效而失败。
	if code := Main([]string{"show", "-file", licPath}); code != 0 {
		t.Errorf("show 退出码 = %d, want 0", code)
	}

	// verify 是 CI/部署门禁的退出码契约：本 license 是**临时密钥**签的，与编进
	// 二进制的生产公钥不匹配 ⇒ 必须判 1（这正是「自签伪造拿不到企业能力」）。
	if code := Main([]string{"verify", "-file", licPath}); code != 1 {
		t.Errorf("verify 退出码 = %d, want 1（临时密钥签的 license 不得在生产公钥下通过）", code)
	}
}

// TestCLISignExpiresAtExplicit -expires-at 优先于 -days（演练「已过期」形态用）。
func TestCLISignExpiresAtExplicit(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "k.pem")
	licPath := filepath.Join(dir, "l.json")
	if code := Main([]string{"keygen", "-out", keyPath}); code != 0 {
		t.Fatalf("keygen = %d", code)
	}
	exp := "2020-01-02T03:04:05Z"
	if code := Main([]string{"sign", "-key", keyPath, "-out", licPath,
		"-days", "30", "-expires-at", exp}); code != 0 {
		t.Fatalf("sign = %d", code)
	}
	raw, err := os.ReadFile(licPath)
	if err != nil {
		t.Fatal(err)
	}
	var l License
	if err := json.Unmarshal(raw, &l); err != nil {
		t.Fatal(err)
	}
	if l.ExpiresAt == nil || l.ExpiresAt.UTC().Format(time.RFC3339) != exp {
		t.Errorf("expires_at = %v, want %s（显式值优先于 -days）", l.ExpiresAt, exp)
	}
}

// TestCLIArgErrors 退出码契约：2=用法/参数错，1=运行失败。
func TestCLIArgErrors(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "k.pem")
	if code := Main([]string{"keygen", "-out", keyPath}); code != 0 {
		t.Fatalf("keygen = %d", code)
	}
	out := filepath.Join(dir, "l.json")

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"无子命令 → 用法", nil, 2},
		{"未知子命令", []string{"frobnicate"}, 2},
		{"sign 缺 -key/-out", []string{"sign"}, 2},
		{"sign -issued-at 非法", []string{"sign", "-key", keyPath, "-out", out,
			"-issued-at", "not-rfc3339"}, 2},
		{"sign -expires-at 非法", []string{"sign", "-key", keyPath, "-out", out,
			"-expires-at", "2026/01/01"}, 2},
		{"sign 私钥不存在", []string{"sign", "-key", filepath.Join(dir, "nope.pem"),
			"-out", out}, 1},
		{"show 未知 flag", []string{"show", "-nope"}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if code := Main(c.args); code != c.want {
				t.Errorf("Main(%v) = %d, want %d", c.args, code, c.want)
			}
		})
	}
}

// TestParsePrivateKey 三种失败形态各自给**可判读**的错误（运维拿到的是「哪一
// 步坏了」，不是笼统的解析失败）。
func TestParsePrivateKey(t *testing.T) {
	dir := t.TempDir()

	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("不是 PEM", func(t *testing.T) {
		if _, err := parsePrivateKey(write("plain.pem", []byte("hello"))); err == nil {
			t.Fatal("非 PEM 应报错")
		}
	})
	t.Run("是 PEM 但不是 Ed25519", func(t *testing.T) {
		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(rsaKey)
		if err != nil {
			t.Fatal(err)
		}
		p := write("rsa.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
		_, err = parsePrivateKey(p)
		if err == nil || !strings.Contains(err.Error(), "Ed25519") {
			t.Fatalf("err = %v, 应指明不是 Ed25519（运维要知道是 key 类型错，不是格式错）", err)
		}
	})
	t.Run("PEM 私有字节非法", func(t *testing.T) {
		p := write("garbage.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("junk")}))
		if _, err := parsePrivateKey(p); err == nil {
			t.Fatal("垃圾 DER 应报错")
		}
	})
	t.Run("文件不存在", func(t *testing.T) {
		if _, err := parsePrivateKey(filepath.Join(dir, "absent.pem")); err == nil {
			t.Fatal("缺失文件应报错")
		}
	})
}

// TestExpandHome ~ 展开（keygen 默认路径是 ~/.bianque/...）。
func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("取不到 HOME: %v", err)
	}
	cases := map[string]string{
		"~":                  home,
		"~/.bianque/key.pem": filepath.Join(home, ".bianque/key.pem"),
		"/abs/path/key.pem":  "/abs/path/key.pem",
		"rel/key.pem":        "rel/key.pem",
		"~weird/key.pem":     "~weird/key.pem", // 只认 ~ 或 ~/ 前缀
	}
	for in, want := range cases {
		if got := expandHome(in); got != want {
			t.Errorf("expandHome(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLoadBuiltinKeyPath 无/缺文件两条降级路径（生产缺省形态：community）。
func TestLoadBuiltinKeyPath(t *testing.T) {
	st := Load("")
	if st.Edition != EditionCommunity || st.Valid || st.Loaded || st.Reason == "" {
		t.Fatalf("Load(\"\") = %+v, want community/无效/未加载/有原因", st)
	}
	st = Load(filepath.Join(t.TempDir(), "absent.json"))
	if st.Edition != EditionCommunity || st.Valid || st.Loaded || st.Reason == "" {
		t.Fatalf("Load(缺失文件) = %+v, want community/无效/未加载/有原因", st)
	}
	if st.HasFeature("sso") {
		t.Fatal("community 档不得有企业能力")
	}
	if !st.AllowsInstances(1) || !st.AllowsInstances(1000) {
		t.Fatal("MaxInstances=0 应表示不限")
	}
}

// TestSignVerifyKeyShapeErrors 密钥形状守卫（签名/验签各自的入参长度校验）。
func TestSignVerifyKeyShapeErrors(t *testing.T) {
	l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: time.Now()}
	if err := Sign(l, ed25519.PrivateKey([]byte("short"))); err == nil {
		t.Error("私钥长度非法应报错")
	}
	if err := l.Verify(ed25519.PublicKey([]byte("short"))); err == nil {
		t.Error("公钥长度非法应报错")
	} else if !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("err = %v, 应挂 ErrSignatureInvalid 哨兵", err)
	}
}
