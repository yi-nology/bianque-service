package logredact

import (
	"strings"
	"testing"
)

// DONE_CHECKLIST §3.7：凭据类信息不出现在应用日志。
func TestRedact(t *testing.T) {
	cases := []struct{ in, want, mustNotContain string }{
		{
			in:             "NATS 已连接: nats://ops:s3cret@10.0.0.5:4222",
			want:           "nats://ops:****@10.0.0.5:4222",
			mustNotContain: "s3cret",
		},
		{
			in:             "dsn=postgres://bianque:bianque@127.0.0.1:54329/bianque?sslmode=disable",
			want:           "postgres://bianque:****@127.0.0.1:54329/bianque?sslmode=disable",
			mustNotContain: ":bianque@",
		},
		{
			in:             "webhook https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=ABC123-xyz sent",
			want:           "key=****",
			mustNotContain: "ABC123",
		},
		{
			in:             "auth=Bearer eyJhbGciOiJIUzI1NiJ9.e30.sig",
			want:           "Bearer ****",
			mustNotContain: "eyJhbGciOiJIUzI1NiJ9",
		},
		{
			in:             "password=hunter2 user=bob",
			want:           "password=**** user=bob",
			mustNotContain: "hunter2",
		},
	}
	for _, c := range cases {
		got := Redact(c.in)
		if !strings.Contains(got, c.want) {
			t.Errorf("Redact(%q) = %q, 期望含 %q", c.in, got, c.want)
		}
		if c.mustNotContain != "" && strings.Contains(got, c.mustNotContain) {
			t.Errorf("Redact(%q) = %q, 泄漏 %q", c.in, got, c.mustNotContain)
		}
	}

	// 无命中原样返回（不打码正常信息）。
	for _, plain := range []string{
		"会话 sess-0908-abc succeeded",
		"知识库已索引: dir=knowledge",
		"地址 http://127.0.0.1:8900",
	} {
		if got := Redact(plain); got != plain {
			t.Errorf("无凭据文本不应改动: %q → %q", plain, got)
		}
	}
}

// TestRedactPrivateKeyPEM 凭证平面：PEM 私钥整段打码。
func TestRedactPrivateKeyPEM(t *testing.T) {
	in := "报错上下文 -----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNz\nc2VjcmV0\n-----END OPENSSH PRIVATE KEY-----\n尾部"
	out := Redact(in)
	if strings.Contains(out, "b3BlbnNz") || !strings.Contains(out, "****") {
		t.Fatalf("PEM 未打码: %s", out)
	}
}

// TestRedactCredentialKeyValues 凭证平面：新增键值交替词。
func TestRedactCredentialKeyValues(t *testing.T) {
	cases := map[string]string{
		"private_key: MIIEpA":  "MIIEpA",
		"secret_key=abc123":    "abc123",
		"passphrase: p@ssword": "p@ssword",
		"client-key: xxxxx":    "xxxxx",
	}
	for in, leak := range cases {
		if out := Redact(in); strings.Contains(out, leak) {
			t.Errorf("Redact(%q) 泄漏 %q → %s", in, leak, out)
		}
	}
}
