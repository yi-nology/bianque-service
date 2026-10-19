package askops

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// withProbeAuth 注入真认证探活结果（测试不碰真实网络）。
func withProbeAuth(t *testing.T, fn func(host string, timeout int) sshx.ProbeAuthResult) {
	t.Helper()
	orig := probeAuthFn
	probeAuthFn = fn
	t.Cleanup(func() { probeAuthFn = orig })
}

// TestProbeCredentialPayload probe_credential 的分支：空 host / 非法 host /
// staging 未命中 / 认证失败 / 认证通过。
func TestProbeCredentialPayload(t *testing.T) {
	t.Run("空 host → 失败且无 host 键", func(t *testing.T) {
		p := probeCredentialPayloadOf("   ")
		if p.Reason == "" {
			t.Fatal("空 host 应给失败原因")
		}
		if p.Staged || p.Authenticated {
			t.Fatalf("p = %+v, want staged/authenticated 均 false", p)
		}
	})
	t.Run("路径穿越形态的别名 → 拒绝（别名会拼进 staging 路径）", func(t *testing.T) {
		for _, bad := range []string{"../etc/passwd", "a/b", `a\b`} {
			p := probeCredentialPayloadOf(bad)
			if p.Reason == "" {
				t.Fatalf("别名 %q 应被拒", bad)
			}
			if p.Staged || p.Authenticated {
				t.Fatalf("别名 %q: p = %+v, want staged/authenticated 均 false", bad, p)
			}
		}
	})
	t.Run("staging 未命中 → staged=false（凭证没注入，不是凭证坏）", func(t *testing.T) {
		withProbeAuth(t, func(string, int) sshx.ProbeAuthResult {
			return sshx.ProbeAuthResult{Reason: "staging 无该主机条目"}
		})
		p := probeCredentialPayloadOf("web")
		if p.Staged {
			t.Fatal("staged 应为 false")
		}
		if p.Authenticated {
			t.Fatal("authenticated 应为 false")
		}
		if !strings.Contains(p.Reason, "staging") {
			t.Fatalf("reason = %q, 应透出 staging 未命中", p.Reason)
		}
	})
	t.Run("认证失败 → staged=true, authenticated=false", func(t *testing.T) {
		withProbeAuth(t, func(string, int) sshx.ProbeAuthResult {
			return sshx.ProbeAuthResult{Staged: true, Reason: "SSH 认证失败: ssh: unable to authenticate"}
		})
		p := probeCredentialPayloadOf("web")
		if !p.Staged {
			t.Fatal("staged 应为 true（凭证已注入，只是认证没过）")
		}
		if p.Authenticated {
			t.Fatal("authenticated 应为 false")
		}
		if !strings.Contains(p.Reason, "SSH 认证失败") {
			t.Fatalf("reason = %q, 应透出认证失败", p.Reason)
		}
	})
	t.Run("认证通过 → authenticated=true", func(t *testing.T) {
		withProbeAuth(t, func(string, int) sshx.ProbeAuthResult {
			return sshx.ProbeAuthResult{Staged: true, Authed: true}
		})
		p := probeCredentialPayloadOf("web")
		if !p.Staged || !p.Authenticated || p.Reason != "" {
			t.Fatalf("p = %+v, want staged/authenticated 均 true 且无 reason", p)
		}
	})
}

// TestProbeCredentialSchemaConformance probe_credential 出参契约对拍：
// 正例=各分支真实序列化产物；反例=缺恒在键/类型漂移/多余键必须被拒。
func TestProbeCredentialSchemaConformance(t *testing.T) {
	validateSchema(t, "SchemaProbeCredential", serverkit.SchemaProbeCredential,
		[]string{
			result.Marshal(probeCredentialPayload{Host: "web", Staged: true, Authenticated: true}),
			result.Marshal(probeCredentialPayload{Staged: true, Authenticated: false, Reason: "SSH 认证失败: x"}),
			result.Marshal(probeCredentialPayload{Staged: false, Authenticated: false, Reason: "staging 无该主机条目"}),
			result.Marshal(probeCredentialPayload{Host: "web", Staged: false, Authenticated: false}),
		},
		[]string{
			`{"staged":true}`,                            // 缺 authenticated（恒在键）
			`{"authenticated":true}`,                     // 缺 staged（恒在键）
			`{"staged":"true","authenticated":true}`,     // staged 类型漂移
			`{"staged":true,"authenticated":true,"x":1}`, // 多余键
		})
}
