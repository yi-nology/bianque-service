package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testKeyPair 测试专用密钥对。**仅测试用**——生产私钥在运营方手里，永不入仓；
// 生产公钥编译进 PublicKeyB64。
func testKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// TestSignVerify 签名覆盖除 signature 外的**全部**字段：改任何一项都验签失败。
func TestSignVerify(t *testing.T) {
	pub, priv := testKeyPair(t)
	l := &License{
		Edition:      EditionEnterprise,
		Customer:     "acme",
		IssuedAt:     time.Now().UTC().Truncate(time.Second),
		Features:     []string{"sso", "siem"},
		MaxInstances: 5,
	}
	if err := Sign(l, priv); err != nil {
		t.Fatal(err)
	}
	if l.Signature == "" {
		t.Fatal("签名未写回")
	}
	if err := l.Verify(pub); err != nil {
		t.Fatalf("验签应通过: %v", err)
	}

	// 篡改各字段逐一验签失败（防篡改是本机制的核心，不是一个字段）。
	mutations := map[string]func(*License){
		"customer":   func(x *License) { x.Customer = "evil" },
		"edition":    func(x *License) { x.Edition = EditionCommunity },
		"max_inst":   func(x *License) { x.MaxInstances = 999 },
		"features":   func(x *License) { x.Features = []string{"all"} },
		"issued_at":  func(x *License) { x.IssuedAt = x.IssuedAt.Add(time.Hour) },
		"expires_at": func(x *License) { exp := time.Now().Add(time.Hour); x.ExpiresAt = &exp },
	}
	for name, mut := range mutations {
		t.Run("篡改 "+name+" → 验签失败", func(t *testing.T) {
			cp := *l
			cp.Features = append([]string(nil), l.Features...)
			mut(&cp)
			err := cp.Verify(pub)
			if err == nil {
				t.Fatal("篡改后应验签失败")
			}
			// 判定面是哨兵（errors.Is），不是错误文本。
			if !errors.Is(err, ErrSignatureInvalid) {
				t.Fatalf("应挂 ErrSignatureInvalid 哨兵，得: %v", err)
			}
		})
	}

	t.Run("错误公钥 → 验签失败", func(t *testing.T) {
		otherPub, _ := testKeyPair(t)
		if err := l.Verify(otherPub); err == nil {
			t.Fatal("非签发方公钥应验签失败")
		}
	})
	t.Run("签名格式非法 → 验签失败", func(t *testing.T) {
		cp := *l
		cp.Signature = "not-base64!!!"
		if err := cp.Verify(pub); err == nil {
			t.Fatal("非法签名应验签失败")
		}
		cp2 := *l
		cp2.Signature = ""
		if err := cp2.Verify(pub); err == nil {
			t.Fatal("空签名应验签失败")
		}
	})
}

// TestLegacyV1FileStillVerifies 存量客户 v1 平铺文件（旧签名面）在收编 licensx
// 之后必须继续验得通——客户侧持久化是**外置契约**，升级不能让它静默失效。
func TestLegacyV1FileStillVerifies(t *testing.T) {
	pub, priv := testKeyPair(t)
	issued := time.Now().UTC().Truncate(time.Second)
	exp := issued.Add(24 * time.Hour)
	claims := payload{
		Edition: EditionEnterprise, Customer: "legacy-acme", IssuedAt: issued,
		ExpiresAt: &exp, MaxInstances: 2, Features: []string{"sso"},
	}
	signed, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	// v1 平铺形态（旧版 License 的线上字节；签名只覆盖 payload struct）。
	v1 := struct {
		Edition      Edition    `json:"edition"`
		Customer     string     `json:"customer"`
		IssuedAt     time.Time  `json:"issued_at"`
		ExpiresAt    *time.Time `json:"expires_at,omitempty"`
		MaxInstances int        `json:"max_instances,omitempty"`
		Features     []string   `json:"features,omitempty"`
		Signature    string     `json:"signature"`
	}{
		Edition: claims.Edition, Customer: claims.Customer, IssuedAt: claims.IssuedAt,
		ExpiresAt: claims.ExpiresAt, MaxInstances: claims.MaxInstances, Features: claims.Features,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signed)),
	}
	raw, err := json.Marshal(v1)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st := LoadWith(p, pub)
	if !st.Valid || st.Edition != EditionEnterprise || st.Customer != "legacy-acme" {
		t.Fatalf("v1 存量文件应继续有效: %+v", st)
	}
	if !st.HasFeature("sso") || !st.AllowsInstances(2) {
		t.Fatalf("v1 字段未透出: %+v", st)
	}

	// v1 篡改同样必须验签失败（兼容不等于放宽）。
	l := &License{}
	if err := json.Unmarshal(raw, l); err != nil {
		t.Fatal(err)
	}
	if !l.legacy {
		t.Fatal("v1 平铺文件应被识别为 legacy")
	}
	l.Customer = "tampered"
	tampered, err := json.Marshal(l) // legacy 实例重写仍保持 v1 形态
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Verify(pub); err == nil || !errors.Is(err, ErrSignatureInvalid) {
		t.Fatalf("v1 篡改应挂 ErrSignatureInvalid: %v", err)
	}
	if err := os.WriteFile(p, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if st := LoadWith(p, pub); st.Valid {
		t.Fatalf("v1 篡改后不得有效: %+v", st)
	}
}

// TestNewFormatIsEnvelope 新签发一律 v2 信封（payload 承载产品 claims）。
func TestNewFormatIsEnvelope(t *testing.T) {
	_, priv := testKeyPair(t)
	l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: time.Now().UTC()}
	if err := Sign(l, priv); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	if _, ok := top["payload"]; !ok {
		t.Fatalf("v2 信封应含 payload 字段: %s", raw)
	}
	if _, ok := top["edition"]; ok {
		t.Fatalf("v2 信封不应在顶层平铺产品字段: %s", raw)
	}
	if _, ok := top["signature"]; !ok {
		t.Fatalf("v2 信封应含 signature 字段: %s", raw)
	}
}

// TestLoadWith 分支：无文件 / 解析失败 / 验签失败 / 过期 / 有效。
func TestLoadWith(t *testing.T) {
	pub, priv := testKeyPair(t)
	dir := t.TempDir()

	write := func(name string, l *License) string {
		p := filepath.Join(dir, name)
		b, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("无路径 → community + 明确原因", func(t *testing.T) {
		st := LoadWith("", pub)
		if st.Edition != EditionCommunity || st.Valid {
			t.Fatalf("st = %+v, want community 且无效", st)
		}
		if st.Reason == "" {
			t.Fatal("必须给出原因（不静默）")
		}
	})
	t.Run("文件不存在 → community + 明确原因", func(t *testing.T) {
		st := LoadWith(filepath.Join(dir, "nope.json"), pub)
		if st.Edition != EditionCommunity || st.Loaded {
			t.Fatalf("st = %+v, want community 且未加载", st)
		}
		if st.Reason == "" {
			t.Fatal("必须给出原因")
		}
	})
	t.Run("解析失败 → community + 原因", func(t *testing.T) {
		p := filepath.Join(dir, "bad.json")
		if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		st := LoadWith(p, pub)
		if st.Edition != EditionCommunity || st.Valid {
			t.Fatalf("st = %+v, want community 且无效", st)
		}
		if st.Reason == "" {
			t.Fatal("必须给出原因")
		}
	})
	t.Run("验签失败 → community + 原因（防篡改：拿不到企业能力）", func(t *testing.T) {
		l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: time.Now()}
		if err := Sign(l, priv); err != nil {
			t.Fatal(err)
		}
		l.Customer = "tampered"
		p := write("tampered.json", l)
		st := LoadWith(p, pub)
		if st.Edition != EditionCommunity || st.Valid {
			t.Fatalf("st = %+v, want community 且无效（篡改不得生效）", st)
		}
		if st.Reason == "" {
			t.Fatal("必须给出原因")
		}
	})
	t.Run("已过期 → community + 明确原因", func(t *testing.T) {
		exp := time.Now().Add(-time.Hour)
		l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: exp.Add(-time.Hour), ExpiresAt: &exp}
		if err := Sign(l, priv); err != nil {
			t.Fatal(err)
		}
		p := write("expired.json", l)
		st := LoadWith(p, pub)
		if st.Edition != EditionCommunity || st.Valid {
			t.Fatalf("st = %+v, want community 且无效（过期不得生效）", st)
		}
		if !contains(st.Reason, "过期") {
			t.Fatalf("reason = %q, 应指明过期", st.Reason)
		}
	})
	t.Run("有效 → enterprise", func(t *testing.T) {
		exp := time.Now().Add(24 * time.Hour)
		l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: time.Now(), ExpiresAt: &exp,
			Features: []string{"sso"}, MaxInstances: 3}
		if err := Sign(l, priv); err != nil {
			t.Fatal(err)
		}
		p := write("good.json", l)
		st := LoadWith(p, pub)
		if !st.Valid || st.Edition != EditionEnterprise {
			t.Fatalf("st = %+v, want 有效 enterprise", st)
		}
		if st.Customer != "acme" || st.MaxInstances != 3 {
			t.Fatalf("st = %+v, 字段未透出", st)
		}
		if !st.HasFeature("sso") {
			t.Fatal("sso 应在能力清单内")
		}
		if st.HasFeature("nonexistent") {
			t.Fatal("未列出的能力应为 false")
		}
		if !st.AllowsInstances(3) || st.AllowsInstances(4) {
			t.Fatal("实例数上限判定不对")
		}
	})
	t.Run("永久授权（无 expires_at）→ 有效", func(t *testing.T) {
		l := &License{Edition: EditionEnterprise, Customer: "acme", IssuedAt: time.Now()}
		if err := Sign(l, priv); err != nil {
			t.Fatal(err)
		}
		p := write("forever.json", l)
		st := LoadWith(p, pub)
		if !st.Valid || st.Edition != EditionEnterprise {
			t.Fatalf("st = %+v, want 有效 enterprise", st)
		}
	})
	t.Run("community 档位的 license → 非 enterprise", func(t *testing.T) {
		l := &License{Edition: EditionCommunity, Customer: "acme", IssuedAt: time.Now()}
		if err := Sign(l, priv); err != nil {
			t.Fatal(err)
		}
		p := write("community.json", l)
		st := LoadWith(p, pub)
		if st.Edition != EditionCommunity {
			t.Fatalf("st = %+v, want community", st)
		}
		if st.HasFeature("sso") {
			t.Fatal("community 档不得有企业能力")
		}
	})
}

// TestPublicKeyNotConfigured 公钥未替换时必须**明确报错**（不静默当成
// community——那会让「编译时忘了填公钥」表现为「license 全部无效」且看不出
// 根因）。
func TestPublicKeyNotConfigured(t *testing.T) {
	if PublicKeyB64 == "REPLACE_WITH_REAL_PUBKEY_BASE64" {
		// 当前仓库状态：公钥占位 → 期望报错。
		if _, err := PublicKey(); err == nil {
			t.Fatal("公钥占位时 PublicKey 应报错")
		}
		return
	}
	if _, err := PublicKey(); err != nil {
		t.Fatalf("公钥已配置，应可解析: %v", err)
	}
}

// contains 简易子串判定（避免为一个断言引入依赖）。
func contains(s, sub string) bool { return strings.Contains(s, sub) }
